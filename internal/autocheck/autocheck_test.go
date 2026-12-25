package autocheck

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/text"
)

const (
	S     = "She dont like it."
	fixed = "She doesn't like it."
)

func TestLocateKeepsShiftsDrops(t *testing.T) {
	for _, c := range []struct {
		text  string
		start int
		want  int
		found bool
	}{
		{"I has a cat", 2, 2, true},
		{"Oh I has a cat", 2, 5, true},
		{"has " + strings.Repeat("x", 6) + "has", 9, 10, true}, // the nearest copy
		{"I have a cat", 2, 0, false},
		{"😀 I has a cat", 4, 5, true}, // UTF-16 offsets
		{strings.Repeat("x", 300) + "has", 2, 0, false},
		{"has", 50, 0, true},
	} {
		if got, ok := Locate(text.ToUTF16(c.text), c.start, "has"); ok != c.found || got != c.want {
			t.Errorf("%q from %d: %d, %v", c.text, c.start, got, ok)
		}
	}
}

type rig struct {
	*Checker
	t    *testing.T
	snap helper.Snapshot
	// The engine answers at once; else jobs wait for finish.
	instant bool
	fail    bool
	clock   time.Time
	calls   []string
	jobs    []Job
	shown   []Found
	hidden  []int
}

func snap(s string) helper.Snapshot {
	return helper.Snapshot{Visible: true, Text: &s, Caret: text.Len16(s), PID: 1, BundleID: "com.slack", AppName: "Slack"}
}

func in(pid int, app, s string) helper.Snapshot {
	n := snap(s)
	n.PID, n.BundleID = pid, app
	return n
}

func newRig(t *testing.T, instant bool) *rig {
	return &rig{Checker: New(), t: t, snap: snap(S), instant: instant, clock: time.Unix(1000, 0)}
}

func (r *rig) step(d time.Duration) {
	r.clock = r.clock.Add(d)
	r.handle(r.Snapshot(r.snap, nil, r.clock))
}

func (r *rig) handle(fx Effects) {
	if fx.Hide != 0 {
		r.hidden = append(r.hidden, fx.Hide)
	}
	if fx.Show != nil {
		r.shown = append(r.shown, *fx.Show)
	}
	if fx.Check != nil {
		r.calls = append(r.calls, fx.Check.Sentence)
		r.jobs = append(r.jobs, *fx.Check)
		if r.instant {
			r.finish()
		}
	}
}

// finish answers the oldest job like the model does, which also ends an unfinished sentence with a period.
func (r *rig) finish() {
	r.t.Helper()
	if len(r.jobs) == 0 {
		r.t.Fatal("no job in flight")
	}
	j := r.jobs[0]
	r.jobs = r.jobs[1:]
	if r.fail {
		r.handle(r.CheckDone(j, engine.Result{}, errors.New("timeout"), r.clock))
		return
	}
	out := strings.ReplaceAll(j.Sentence, "dont", "doesn't")
	if !endsSentence(out) {
		out += "."
	}
	r.handle(r.CheckDone(j, engine.Result{Original: j.Sentence, Corrected: out}, nil, r.clock))
}

func (r *rig) steps(n int) {
	for range n {
		r.step(600 * time.Millisecond)
	}
}

func (r *rig) typed(s string) {
	r.snap = snap(s)
	r.step(100 * time.Millisecond)
}

func (r *rig) resolve(o Outcome) {
	r.t.Helper()
	if len(r.shown) == 0 {
		r.t.Fatal("no popup")
	}
	r.Resolve(r.shown[len(r.shown)-1].ID, o, fixed, r.clock)
}

func (r *rig) wantCalls(want ...string) {
	r.t.Helper()
	if !slices.Equal(r.calls, want) {
		r.t.Errorf("checked %q, want %q", r.calls, want)
	}
}

func (r *rig) wantShown(want ...string) {
	r.t.Helper()
	var got []string
	for _, f := range r.shown {
		got = append(got, f.Sentence)
	}
	if !slices.Equal(got, want) {
		r.t.Errorf("shown %q, want %q", got, want)
	}
}

func TestSentenceEndOpensPopup(t *testing.T) {
	r := newRig(t, true)
	r.steps(3)
	r.wantCalls(S)
	r.wantShown(S)
	if f := r.shown[0]; f.Start != 0 || f.Corrected != fixed || f.AppName != "Slack" || f.PID() != 1 || f.ID == 0 {
		t.Errorf("%+v", f)
	}
}

func TestTypedPeriodIsCheckedWithinOnePoll(t *testing.T) {
	r := newRig(t, true)
	r.step(Poll)
	r.step(Poll)
	r.wantCalls(S)
}

func TestPauseChecksASentenceWithoutItsPeriod(t *testing.T) {
	const open = "She dont like it"
	r := newRig(t, true)
	r.snap = snap(open)
	r.steps(2)
	r.wantCalls()
	r.steps(1)
	r.wantCalls(open)
	r.wantShown(open)
	if got := r.shown[0].Corrected; got != "She doesn't like it" {
		t.Errorf("the model's added period is not a fix: %q", got)
	}
	// Typing the period neither checks again nor hides the popup.
	r.typed(S)
	r.steps(3)
	r.wantCalls(open)
	if len(r.hidden) != 0 {
		t.Error("hidden")
	}
}

func TestSentenceTypedPastBeforeItSettledIsChecked(t *testing.T) {
	r := newRig(t, true)
	r.step(100 * time.Millisecond)
	r.typed(S + " Next")
	r.wantCalls(S)
}

func TestSelectingTextDoesNotCheck(t *testing.T) {
	r := newRig(t, true)
	r.snap.SelLen = 3
	r.steps(4)
	r.wantCalls()
}

func TestQueueKeepsTheThreeNewest(t *testing.T) {
	r := newRig(t, false)
	ss := []string{"She dont like it.", "He dont care much.", "We dont go there.", "They dont swim well.", "You dont run fast."}
	for i := range ss {
		r.typed(strings.Join(ss[:i+1], " "))
		r.steps(1)
	}
	r.wantCalls(ss[0])
	if !r.Busy() {
		t.Error("not busy with a check in flight")
	}
	for len(r.jobs) > 0 {
		r.finish()
	}
	r.wantCalls(ss[0], ss[2], ss[3], ss[4])
	if r.Busy() {
		t.Error("still busy")
	}
}

func TestCache(t *testing.T) {
	t.Run("shared across fields", func(t *testing.T) {
		r := newRig(t, true)
		r.steps(3)
		r.resolve(Later)
		r.snap = in(2, "com.apple.mail", S)
		r.steps(3)
		r.wantCalls(S)
		r.wantShown(S, S)
	})
	t.Run("ignores extra whitespace", func(t *testing.T) {
		r := newRig(t, true)
		r.snap = snap("She dont  like it.")
		r.steps(3)
		r.resolve(Later)
		r.typed("")
		r.typed(S)
		r.steps(3)
		r.wantCalls("She dont  like it.")
	})
	for name, change := range map[string]func(*rig){
		"expires":           func(r *rig) { r.typed(""); r.step(11 * time.Minute) },
		"cleared on demand": func(r *rig) { r.ClearCache(); r.typed("") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, true)
			r.steps(3)
			r.resolve(Applied)
			change(r)
			r.typed(S)
			r.steps(3)
			r.wantCalls(S, S)
		})
	}
}

func TestFailedCheckRetriesAfter30s(t *testing.T) {
	r := newRig(t, true)
	r.fail = true
	r.steps(43) // the check fails at 0.6 s, and this is 25 s
	r.wantCalls(S)
	r.fail = false
	r.steps(15)
	r.wantCalls(S, S)
	r.wantShown(S)
}

func TestDismissedNeverReturns(t *testing.T) {
	r := newRig(t, true)
	r.steps(3)
	r.resolve(Dismissed)
	r.typed("")
	r.step(11 * time.Minute)
	r.typed(S)
	r.steps(3)
	r.wantCalls(S)
	r.wantShown(S)
}

func TestAppliedIsNotCheckedAgain(t *testing.T) {
	r := newRig(t, true)
	r.steps(3)
	r.resolve(Applied)
	r.snap = snap(fixed)
	r.steps(3)
	r.wantCalls(S)
	r.wantShown(S)
}

func TestLateResultOpensOnceTypingPauses(t *testing.T) {
	r := newRig(t, false)
	r.steps(1)
	r.typed(S + " Next")
	r.finish()
	r.step(time.Second)
	r.wantShown()
	r.step(600 * time.Millisecond)
	r.wantShown(S)
}

func TestWaitingFixMovesToInboxWhenTheFieldChanges(t *testing.T) {
	for name, leave := range map[string]func(*rig){
		"another app": func(r *rig) { r.snap = in(2, "com.apple.mail", ""); r.steps(5) },
		"stopped":     func(r *rig) { r.Stop() },
	} {
		r := newRig(t, false)
		r.steps(1)
		r.typed(S + " Next")
		r.finish()
		leave(r)
		r.wantShown()
		if len(r.Inbox()) != 1 {
			t.Errorf("%s: inbox %+v", name, r.Inbox())
		}
	}
}

func TestWaitingFixesOpenOldestFirst(t *testing.T) {
	const a, b = "She dont like it.", "He dont care much."
	r := newRig(t, false)
	r.steps(1)
	r.typed(a + " " + b)
	r.steps(1)
	r.typed(a + " " + b + " Next")
	r.finish()
	r.finish()
	r.steps(3)
	r.wantShown(a)
	r.resolve(Dismissed)
	r.steps(1)
	r.wantShown(a, b)
}

func TestNewSentenceHidesPopupIntoInbox(t *testing.T) {
	r := newRig(t, true)
	r.steps(3)
	id := r.shown[0].ID
	r.typed(S + " ")
	if len(r.hidden) != 0 {
		t.Error("a space is not a new sentence yet")
	}
	r.typed(S + " He")
	if !slices.Equal(r.hidden, []int{id}) || len(r.Inbox()) != 1 || r.Inbox()[0].ID != id {
		t.Errorf("hidden %v, inbox %+v", r.hidden, r.Inbox())
	}
	r.resolve(Later) // the app closing the popup changes nothing now
	if len(r.Inbox()) != 1 {
		t.Error("inbox changed")
	}
}

func TestInboxFollowsTextAndDropsGoneSentences(t *testing.T) {
	r := newRig(t, true)
	r.steps(3)
	r.resolve(Later)
	r.typed("Hi. " + S)
	if got := r.Inbox()[0].Start; got != 4 {
		t.Errorf("start %d", got)
	}
	// A poll that cannot read the field changes nothing.
	r.handle(r.Snapshot(helper.Snapshot{}, helper.TimedOut, r.clock))
	if len(r.Inbox()) != 1 {
		t.Error("dropped on a failed poll")
	}
	r.typed("Hi.")
	if len(r.Inbox()) != 0 {
		t.Error("kept a sentence that is gone")
	}
}

func TestInboxLimits(t *testing.T) {
	r := newRig(t, true)
	for i := range 12 {
		r.snap = in(10+i, "com.slack", S)
		r.steps(3)
		r.resolve(Later)
	}
	if in := r.Inbox(); len(in) != maxInbox || in[0].PID() != 12 {
		t.Errorf("%d items, first from %d", len(in), in[0].PID())
	}
	id := r.Inbox()[3].ID
	if _, ok := r.InboxItem(id); !ok {
		t.Error("cannot find a listed fix")
	}
	r.Resolve(id, Applied, fixed, r.clock)
	if _, ok := r.InboxItem(id); ok || len(r.Inbox()) != maxInbox-1 {
		t.Error("an applied fix stays listed")
	}
	r.snap = in(99, "com.apple.mail", "")
	r.step(9 * time.Minute)
	if len(r.Inbox()) != maxInbox-1 {
		t.Error("expired early")
	}
	r.step(2 * time.Minute)
	if len(r.Inbox()) != 0 {
		t.Error("never expires")
	}
}

func TestCalledOffCheckIsNotAFailure(t *testing.T) {
	c := New()
	c.CheckDone(Job{Sentence: "She dont know."}, engine.Result{}, context.Canceled, time.Now())
	if len(c.failed) != 0 {
		t.Error("the sentence would wait out a failure it never had")
	}
}
