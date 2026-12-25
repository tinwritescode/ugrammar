package eval

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

var (
	wrong = Case{ID: "m", Text: "Nam go home.", Good: []string{"Nam goes home."}, Keep: []string{"Nam"}}
	right = Case{ID: "c", Text: "Nam goes home."}
	yes   = &Verdict{Fixed: true, Faithful: true, NotesTrue: true, NotesClear: true}
)

func TestGrades(t *testing.T) {
	for name, c := range map[string]struct {
		a             Answer
		right, judged bool
	}{
		"known answer":           {Answer{Case: wrong, Output: "Nam goes home."}, true, false},
		"known, with reasons":    {Answer{Case: wrong, Output: "Nam goes home.", Notes: []string{"x"}}, true, true},
		"other, not judged":      {Answer{Case: wrong, Output: "Nam went home."}, false, true},
		"other, accepted":        {Answer{Case: wrong, Output: "Nam went home.", Verdict: yes}, true, true},
		"other, reworded":        {Answer{Case: wrong, Output: "Nam heads home.", Verdict: &Verdict{Fixed: true}}, false, true},
		"accepted but lost name": {Answer{Case: wrong, Output: "He goes home.", Verdict: yes}, false, true},
		"failed":                 {Answer{Case: wrong, Error: "timeout"}, false, false},
		"left alone":             {Answer{Case: right, Output: "Nam goes home."}, true, false},
		"correct text changed":   {Answer{Case: right, Output: "Nam went home."}, false, false},
	} {
		if c.a.Right() != c.right || c.a.NeedsJudge() != c.judged {
			t.Errorf("%s: right %v, needs judge %v", name, c.a.Right(), c.a.NeedsJudge())
		}
	}
}

func TestJudge(t *testing.T) {
	full := "```json\n" + `{"fixed":true,"faithful":false,"notesTrue":true,"notesClear":true,"why":"reworded"}` + "\n```"
	for name, c := range map[string]struct {
		replies []string
		ok      bool
	}{
		"fenced":        {[]string{full}, true},
		"second try":    {[]string{"Sure!", full}, true},
		"question left": {[]string{`{"fixed":true}`, `{"fixed":true}`}, false},
	} {
		asked := 0
		v, err := Judge(t.Context(), func(context.Context, string) (string, error) { asked++; return c.replies[asked-1], nil }, Answer{Case: wrong})
		if (err == nil) != c.ok || asked != len(c.replies) || c.ok && (*v != Verdict{Fixed: true, NotesTrue: true, NotesClear: true, Why: "reworded"}) {
			t.Errorf("%s: %+v, %v after %d", name, v, err, asked)
		}
	}
}

func TestReport(t *testing.T) {
	r := Run{Label: "x", Judge: "j", Priced: true, Answers: []Answer{
		{Case: wrong, Output: "Nam goes home.", Ms: 1000, USD: 0.002},
		{Case: wrong, Output: "Nam heads home.", Verdict: &Verdict{Fixed: true, Why: "reworded"}, Ms: 3000},
		{Case: wrong, Output: "Nam went home.", Ms: 2000},
		{Case: right, Output: "Nam went home.", Ms: 2000},
		{Case: right, Error: "Timed out", Ms: 60000},
	}}
	table := Table([]Run{r})
	for _, want := range []string{"fixed, nothing else touched | 50% (1/2, 9–91) + 1 ungraded", "was right (lower is better) | 50% (1/2", "Correct text changed (lower is better) | 100% (1/1", "No usable answer (lower is better) | 20% (1/5", "half the answers within | 2.00 s", "95% within | 3.00 s", "$0.50"} {
		if !strings.Contains(table, want) {
			t.Errorf("no %q in\n%s", want, table)
		}
	}
	if f := Failures(r); strings.Count(f, "NOT RIGHT") != 3 || !strings.Contains(f, "NOT GRADED") || !strings.Contains(f, "judge:  reworded") {
		t.Errorf("failures:\n%s", f)
	}
}

// The golden cases themselves: a wrong one would grade every model wrongly.
func TestCases(t *testing.T) {
	b, err := os.ReadFile("../../evals/cases.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := ParseLines[Case](b)
	if err != nil || len(cases) < 100 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	seen := map[string]bool{}
	for _, c := range cases {
		if seen[c.ID] || seen[c.Text] || !slices.Contains([]string{"mistake", "correct", "code", "name", "trap"}, c.Kind) {
			t.Errorf("%s: repeated, or of an unknown kind", c.ID)
		}
		seen[c.ID], seen[c.Text] = true, true
		for _, out := range append([]string{c.Text}, c.Good...) {
			if a := (Answer{Case: c, Output: out}); len(a.Lost()) > 0 || a.Right() != (out != c.Text || len(c.Good) == 0) {
				t.Errorf("%s: %q is graded %v, lost %q", c.ID, out, a.Right(), a.Lost())
			}
		}
	}
}
