// Command eval runs the golden cases in evals/ through the app's engine and prints how each model did.
//
//	go run ./cmd/eval -model claude:haiku                          one model
//	go run ./cmd/eval -model openai:gemini-x -endpoint https://…   an OpenAI-compatible one; key in UGRAMMAR_API_KEY
//	go run ./cmd/eval -model claude:haiku evals/runs/before.json   next to a saved run
//	go run ./cmd/eval evals/runs/a.json evals/runs/b.json          only saved runs
//	go run ./cmd/eval -check-judge                                 is the judge itself any good?
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tinwritescode/ugrammar/internal/atomicfile"
	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/eval"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

const patience = 60 * time.Second

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

type options struct {
	endpoint, only string
	explain        bool
	parallel       int
	judge          string
	in, out        float64 // USD per million tokens, for an endpoint that does not say
}

func main() {
	var o options
	var models list
	flag.Var(&models, "model", "claude:<model> or openai:<model>; repeat to compare")
	flag.StringVar(&o.endpoint, "endpoint", settings.Default().Endpoint, "server for openai: models")
	flag.StringVar(&o.judge, "judge", "claude:claude-opus-5-6", `model that grades what plain code cannot; "" for none`)
	flag.StringVar(&o.only, "only", "", "only cases whose id has this prefix, such as correct or mistake-0")
	flag.BoolVar(&o.explain, "explain", true, "ask for the Vietnamese reasons, as the app does by default")
	flag.IntVar(&o.parallel, "parallel", 4, "calls at once; use 1 for the truest times")
	flag.Float64Var(&o.in, "price-in", 0, "openai: USD per million tokens read")
	flag.Float64Var(&o.out, "price-out", 0, "openai: USD per million tokens written")
	label := flag.String("label", "", "name for the new run, when there is one model")
	checkJudge := flag.Bool("check-judge", false, "grade the judge on answers with known grades")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := func() error {
		if *checkJudge {
			return gradeJudge(ctx, o)
		}
		return compare(ctx, o, models, *label, flag.Args())
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}

func compare(ctx context.Context, o options, models []string, label string, saved []string) error {
	if len(models)+len(saved) == 0 {
		return errors.New("name a -model, or saved runs to compare")
	}
	var runs []eval.Run
	for _, path := range saved {
		var r eval.Run
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		runs = append(runs, r)
	}
	for _, m := range models {
		r, err := measure(ctx, o, m)
		if err != nil {
			return fmt.Errorf("%s: %w", m, err)
		}
		if label != "" && len(models) == 1 {
			r.Label = label
		}
		path, err := save(r)
		if err != nil {
			return err
		}
		fmt.Printf("## %s: what went wrong\n\n%s\nSaved to %s\n\n", r.Label, eval.Failures(r), path)
		runs = append(runs, r)
	}
	fmt.Print(eval.Table(runs))
	return nil
}

// setup is the app's own engine setup for a "claude:haiku" or "openai:x" model.
func setup(o options, model string) (engine.Setup, *engine.Engine, error) {
	s := settings.Default()
	s.Explain, s.Endpoint = o.explain, o.endpoint
	kind, name, _ := strings.Cut(model, ":")
	switch {
	case name == "":
		return engine.Setup{}, nil, fmt.Errorf("%q is not claude:<model> or openai:<model>", model)
	case kind == "claude":
		s.Provider, s.ClaudeModel = settings.ClaudeCLI, name
	case kind == "openai":
		s.Provider, s.Model = settings.OpenAI, name
	default:
		return engine.Setup{}, nil, fmt.Errorf("unknown kind of model %q", kind)
	}
	u := engine.NewSetup(s)
	return u, u.Engine(patience, engine.Background, os.Getenv("UGRAMMAR_API_KEY")), nil
}

func measure(ctx context.Context, o options, model string) (eval.Run, error) {
	run := eval.Run{Label: model, Judge: o.judge, When: time.Now().Format(time.RFC3339), Commit: commit()}
	b, err := os.ReadFile("evals/cases.jsonl")
	if err != nil {
		return run, err
	}
	cases, err := eval.ParseLines[eval.Case](b)
	if err != nil {
		return run, err
	}
	for _, c := range cases {
		if strings.HasPrefix(c.ID, o.only) {
			run.Answers = append(run.Answers, eval.Answer{Case: c})
		}
	}
	u, e, err := setup(o, model)
	if err != nil {
		return run, err
	}
	var ask eval.Asker
	if o.judge != "" { // before anything is paid for: the name may be wrong
		if ask, err = judge(o); err != nil {
			return run, err
		}
	}
	var mu sync.Mutex
	err = each(ctx, o.parallel, len(run.Answers), model, func(ctx context.Context, i int) error {
		a := &run.Answers[i]
		req := u.Request(a.Case.Text, settings.NoTone, "")
		req.Dictionary = a.Case.Dictionary
		start := time.Now()
		res, usage, err := e.Measure(ctx, req)
		a.Ms = time.Since(start).Milliseconds()
		if fatal(err) {
			return err
		}
		if err != nil {
			a.Error = err.Error()
		}
		a.Output, a.Notes = res.Corrected, res.Notes
		a.Tokens, a.USD = usage.Output, usage.USD
		if a.USD == 0 {
			a.USD = (float64(usage.Input)*o.in + float64(usage.Output)*o.out) / 1e6
		}
		mu.Lock()
		defer mu.Unlock()
		run.Priced = run.Priced || a.USD > 0
		if usage.Model != "" {
			run.Model = usage.Model
		}
		return nil
	})
	if err != nil || o.judge == "" {
		return run, err
	}
	err = each(ctx, o.parallel, len(run.Answers), "judging "+model, func(ctx context.Context, i int) error {
		a := &run.Answers[i]
		if !a.NeedsJudge() {
			return nil
		}
		var err error
		if a.Verdict, err = eval.Judge(ctx, ask, *a); err != nil {
			fmt.Fprintf(os.Stderr, "\n%s is left ungraded: %v\n", a.Case.ID, err)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "judging stopped:", err)
	}
	return run, nil // the answers are paid for: a judge in trouble does not lose them
}

// fatal: the failure says nothing about the model, so the run would only mislead.
func fatal(err error) bool {
	var e *engine.Error
	if err == nil || !errors.As(err, &e) {
		return err != nil
	}
	switch e.Kind {
	case engine.BadResponse, engine.Timeout, engine.ClaudeTimeout:
		return false
	}
	return true
}

func judge(o options) (eval.Asker, error) {
	_, e, err := setup(o, o.judge)
	if err != nil {
		return nil, fmt.Errorf("judge: %w", err)
	}
	return func(ctx context.Context, prompt string) (string, error) {
		reply, _, err := e.Ask(ctx, prompt)
		return reply, err
	}, nil
}

// each runs do for 0…n-1, at most parallel at once, and stops at the first error.
func each(parent context.Context, parallel, n int, what string, do func(context.Context, int) error) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	var next, done atomic.Int64
	var wg sync.WaitGroup
	for range max(1, parallel) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				if err := do(ctx, i); err != nil {
					cancel(err)
					return
				}
				fmt.Fprintf(os.Stderr, "\r%s %d/%d", what, done.Add(1), n)
			}
		})
	}
	wg.Wait()
	fmt.Fprintln(os.Stderr)
	return context.Cause(ctx)
}

var unsafe = regexp.MustCompile(`[^a-zA-Z0-9.-]+`)

func save(r eval.Run) (string, error) {
	b, err := json.MarshalIndent(r, "", "\t")
	if err != nil {
		return "", err
	}
	path := filepath.Join("evals/runs", time.Now().Format("20060102-150405-")+unsafe.ReplaceAllString(r.Label, "-")+".json")
	return path, atomicfile.Write(path, b)
}

func commit() string {
	b, _ := exec.Command("git", "describe", "--always", "--dirty").Output()
	return strings.TrimSpace(string(b))
}

// gradeJudge asks the judge about answers whose grades are known.
func gradeJudge(ctx context.Context, o options) error {
	b, err := os.ReadFile("evals/judge.jsonl")
	if err != nil {
		return err
	}
	type known struct {
		eval.Answer
		Want eval.Verdict `json:"want"`
	}
	cases, err := eval.ParseLines[known](b)
	if err != nil {
		return err
	}
	ask, err := judge(o)
	if err != nil {
		return err
	}
	got := make([]*eval.Verdict, len(cases))
	err = each(ctx, o.parallel, len(cases), "checking "+o.judge, func(ctx context.Context, i int) error {
		v, err := eval.Judge(ctx, ask, cases[i].Answer)
		got[i] = v
		return err
	})
	if err != nil {
		return err
	}
	agreed, asked := 0, 0
	for i, c := range cases {
		g, w := got[i], c.Want
		for _, q := range []struct {
			name      string
			got, want bool
		}{{"fixed", g.Fixed, w.Fixed}, {"faithful", g.Faithful, w.Faithful}, {"notesTrue", g.NotesTrue, w.NotesTrue}, {"notesClear", g.NotesClear, w.NotesClear}} {
			asked++
			if q.got == q.want {
				agreed++
				continue
			}
			fmt.Printf("%s: %s should be %v for %q\n  judge: %s\n", c.Case.ID, q.name, q.want, c.Output, g.Why)
		}
	}
	fmt.Printf("%s agrees with %d of %d known grades\n", o.judge, agreed, asked)
	return nil
}
