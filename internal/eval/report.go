package eval

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Run is one model's answers to all the cases, as saved to disk.
type Run struct {
	Label   string   `json:"label"`
	Model   string   `json:"model"` // what really answered
	Judge   string   `json:"judge,omitempty"`
	When    string   `json:"when"`
	Commit  string   `json:"commit"`
	Priced  bool     `json:"priced"` // USD is known
	Answers []Answer `json:"answers"`
}

type tally struct{ n, of int }

func count(as []Answer, among, yes func(Answer) bool) tally {
	var t tally
	for _, a := range as {
		if among(a) {
			t.of++
			if yes(a) {
				t.n++
			}
		}
	}
	return t
}

// String is "81% (52/64, 70–89)": the share, the count, and the 95% Wilson interval, since a few dozen cases
// leave room for luck.
func (t tally) String() string {
	if t.of == 0 {
		return "–"
	}
	const z = 1.96
	n, p := float64(t.of), float64(t.n)/float64(t.of)
	mid := (p + z*z/(2*n)) / (1 + z*z/n)
	half := z / (1 + z*z/n) * math.Sqrt(p*(1-p)/n+z*z/(4*n*n))
	return fmt.Sprintf("%.0f%% (%d/%d, %.0f–%.0f)", p*100, t.n, t.of, max(0, mid-half)*100, min(1, mid+half)*100)
}

// percentile is the nearest-rank percentile of the answers' times.
func percentile(as []Answer, p float64) string {
	var ms []int64
	for _, a := range as {
		if a.Error == "" {
			ms = append(ms, a.Ms)
		}
	}
	if len(ms) == 0 {
		return "–"
	}
	slices.Sort(ms)
	i := max(0, int(math.Ceil(p*float64(len(ms))))-1)
	return fmt.Sprintf("%.2f s", float64(ms[i])/1000)
}

func hasMistake(a Answer) bool { return len(a.Case.Good) > 0 }
func isRight(a Answer) bool    { return !hasMistake(a) }

var rows = []struct {
	name string
	cell func(Run) string
}{
	{"Mistakes fixed, nothing else touched", func(r Run) string {
		if r.Judge == "" {
			return "–"
		}
		cell := count(r.Answers, func(a Answer) bool { return hasMistake(a) && a.graded() }, Answer.Right).String()
		if left := count(r.Answers, hasMistake, func(a Answer) bool { return !a.graded() }).n; left > 0 {
			cell += fmt.Sprintf(" + %d ungraded", left) // likely wrong: a known right answer needs no judge
		}
		return cell
	}},
	{"– same as a known right answer", func(r Run) string { return count(r.Answers, hasMistake, Answer.exact).String() }},
	{"– reworded a part that was right (lower is better)", func(r Run) string {
		if r.Judge == "" {
			return "–"
		}
		return count(r.Answers, func(a Answer) bool { return hasMistake(a) && (a.exact() || a.Verdict != nil) }, func(a Answer) bool { return !a.exact() && !a.Verdict.Faithful }).String()
	}},
	{"Correct text changed (lower is better)", func(r Run) string {
		return count(r.Answers, func(a Answer) bool { return isRight(a) && a.Error == "" }, func(a Answer) bool { return !a.exact() }).String()
	}},
	{"Names and code kept", func(r Run) string {
		return count(r.Answers, func(a Answer) bool { return len(a.Case.Keep) > 0 && a.Error == "" }, func(a Answer) bool { return len(a.Lost()) == 0 }).String()
	}},
	{"Reasons true", func(r Run) string {
		return count(r.Answers, judgedNotes, func(a Answer) bool { return a.Verdict.NotesTrue }).String()
	}},
	{"Reasons clear", func(r Run) string {
		return count(r.Answers, judgedNotes, func(a Answer) bool { return a.Verdict.NotesClear }).String()
	}},
	{"No usable answer (lower is better)", func(r Run) string {
		return count(r.Answers, func(Answer) bool { return true }, func(a Answer) bool { return a.Error != "" }).String()
	}},
	{"Time, half the answers within", func(r Run) string { return percentile(r.Answers, .5) }},
	{"Time, 95% within", func(r Run) string { return percentile(r.Answers, .95) }},
	{"API price of 1,000 usable answers", func(r Run) string {
		usd, usable := 0.0, 0
		for _, a := range r.Answers {
			usd += a.USD // a failed answer costs too
			if a.Error == "" {
				usable++
			}
		}
		if !r.Priced || usable == 0 {
			return "–"
		}
		return fmt.Sprintf("$%.2f", usd/float64(usable)*1000)
	}},
}

func judgedNotes(a Answer) bool { return a.Verdict != nil && len(a.Notes) > 0 }

// Table puts runs side by side, in Markdown.
func Table(runs []Run) string {
	var b strings.Builder
	b.WriteString("| |")
	for _, r := range runs {
		b.WriteString(" " + r.Label + " |")
	}
	b.WriteString("\n|---|" + strings.Repeat("---|", len(runs)) + "\n")
	for _, row := range rows {
		b.WriteString("| " + row.name + " |")
		for _, r := range runs {
			b.WriteString(" " + row.cell(r) + " |")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Failures lists every answer that was not right, or whose reasons were not, by case.
func Failures(r Run) string {
	var b strings.Builder
	as := slices.SortedFunc(slices.Values(r.Answers), func(x, y Answer) int { return cmp.Compare(x.Case.ID, y.Case.ID) })
	for _, a := range as {
		notesOK := !judgedNotes(a) || a.Verdict.NotesTrue && a.Verdict.NotesClear
		if a.Right() && notesOK {
			continue
		}
		what := "NOT RIGHT"
		if a.Right() {
			what = "reasons"
		} else if !a.graded() {
			what = "NOT GRADED"
		}
		fmt.Fprintf(&b, "%s [%s]\n  text:   %q\n", a.Case.ID, what, a.Case.Text)
		if a.Error != "" {
			fmt.Fprintf(&b, "  error:  %s\n", a.Error)
			continue
		}
		fmt.Fprintf(&b, "  answer: %q\n", a.Output)
		if lost := a.Lost(); len(lost) > 0 {
			fmt.Fprintf(&b, "  lost:   %q\n", lost)
		}
		if !notesOK {
			fmt.Fprintf(&b, "  reasons: %q\n", a.Notes)
		}
		if a.Verdict != nil && a.Verdict.Why != "" {
			fmt.Fprintf(&b, "  judge:  %s\n", a.Verdict.Why)
		}
	}
	return b.String()
}
