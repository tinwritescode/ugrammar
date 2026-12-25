package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/tinwritescode/ugrammar/internal/autocheck"
	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/popover"
	"github.com/tinwritescode/ugrammar/internal/text"
)

// syncAuto starts or stops check-as-you-type to match the settings.
func (a *App) syncAuto() {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	s := a.settings()
	if on := s.AutoCheck && !s.Paused; on == (a.stopAuto != nil) {
		return
	} else if !on {
		a.stopAutoLocked()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.stopAuto = cancel
	a.mu.Lock()
	a.autoCtx = ctx
	a.mu.Unlock()
	go a.watch(ctx)
}

// stopAutoLocked cancels before it takes mu, so whoever finds ctx alive under mu may still use the checker.
func (a *App) stopAutoLocked() {
	if a.stopAuto == nil {
		return
	}
	a.stopAuto()
	a.stopAuto = nil
	a.mu.Lock()
	a.checker.Stop()
	a.mu.Unlock()
}

// engineChanged drops the check that is running and every answer the old engine gave. syncAuto starts again.
func (a *App) engineChanged() {
	a.autoMu.Lock()
	defer a.autoMu.Unlock()
	a.stopAutoLocked()
	a.mu.Lock()
	a.checker.ClearCache()
	a.health = health{}
	a.mu.Unlock()
}

func (a *App) watch(ctx context.Context) {
	poll := time.NewTicker(autocheck.Poll)
	defer poll.Stop()
	for {
		snap, err := a.helper.Snapshot(a.settings().ExcludedApps)
		if ctx.Err() != nil {
			return
		}
		if missing := errors.Is(err, helper.NotTrusted); missing || err == nil {
			a.noticeTrust(!missing)
		}
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		fx := a.checker.Snapshot(snap, err, time.Now())
		a.mu.Unlock()
		a.apply(fx)
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}
	}
}

func (a *App) apply(fx autocheck.Effects) {
	for _, line := range fx.Log {
		a.Log("auto " + line)
	}
	if fx.Hide != 0 {
		a.closePopoverIf(ipc.Later, func(s *popover.Session) bool {
			p := s.Showing() // a hotkey run's popover may have just replaced it
			return s.ReleaseAuto(fx.Hide) && p != nil && p.Kind == ipc.Diff && !p.Esc
		})
	}
	if fx.Show != nil {
		go a.showSentence(*fx.Show)
	}
	if fx.Check != nil {
		// Not the caller's context: a check called off for a new engine hands on a sentence meant for that one.
		a.mu.Lock()
		ctx := a.autoCtx
		a.mu.Unlock()
		go a.checkSentence(ctx, *fx.Check)
	}
	a.checkerChanged()
}

func (a *App) checkSentence(ctx context.Context, j autocheck.Job) {
	r, err := a.check(ctx, j.Sentence, "", j.BundleID(), engine.Background)
	a.noteHealth(ctx, err)
	a.mu.Lock()
	if ctx.Err() != nil {
		err = ctx.Err() // turned off, or meant for an engine no longer in use
	}
	fx := a.checker.CheckDone(j, r, err, time.Now())
	a.mu.Unlock()
	a.apply(fx)
}

// checkerView is the part of the checker that the menu bar and the panel show.
type checkerView struct {
	busy  bool
	inbox []int
}

func (a *App) checkerChanged() {
	a.mu.Lock()
	now := checkerView{busy: a.checker.Busy()}
	for _, f := range a.checker.Inbox() {
		now.inbox = append(now.inbox, f.ID)
	}
	changed := now.busy != a.checkerSeen.busy || !slices.Equal(now.inbox, a.checkerSeen.inbox)
	a.checkerSeen = now
	a.mu.Unlock()
	if changed {
		a.refreshMenuBar()
	}
}

func (a *App) resolve(id int, o autocheck.Outcome, written string) {
	a.mu.Lock()
	a.checker.Resolve(id, o, written, time.Now())
	a.mu.Unlock()
	a.checkerChanged()
}

// ---------- Failures ----------

// health counts background checks that failed in a row. Nobody is waiting for one, so without this a signed
// out engine looks just like text without mistakes.
type health struct {
	failures int
	told     []engine.Kind
}

// noisy failures come and go by themselves; one alone is not worth a word.
const noisyFailures = 2

// noteHealth takes how a check went, unless ctx says it was called off.
func (a *App) noteHealth(ctx context.Context, err error) {
	if err == nil {
		a.mu.Lock()
		if ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		a.health = health{}
		a.mu.Unlock()
		a.clearFailure() // a hotkey run's too: the engine answers again
		return
	}
	var e *engine.Error
	if !errors.As(err, &e) {
		return
	}
	needed := noisyFailures
	switch e.Kind {
	case engine.ClaudeMissing, engine.ClaudeLogin, engine.ClaudeLimit, engine.ClaudeModel:
		needed = 1 // only the user can fix these
	}
	t := a.settings().Strings()
	message := engine.Explain(err, t)
	a.mu.Lock()
	if ctx.Err() != nil {
		a.mu.Unlock()
		return
	}
	a.health.failures++
	// A hotkey run reports for itself, and a missing permission matters more.
	show := a.health.failures >= needed && a.status != ipc.Checking && a.trusted
	tell := show && !slices.Contains(a.health.told, e.Kind)
	if tell {
		a.health.told = append(a.health.told, e.Kind)
	}
	if show {
		a.status, a.statusMessage = ipc.Failed, message
	}
	a.mu.Unlock()
	if !show {
		return
	}
	a.refreshMenuBar()
	if tell {
		a.notify(i18n.Fill(t.AutoCheckFailed, "msg", message))
	}
}

// ---------- Fixes ----------

// showSentence shows a fix by its sentence. ⌘↩ applies it; Esc stays with the app being typed in. Any popover
// that is up keeps it away, and it waits in the menu-bar list.
func (a *App) showSentence(f autocheck.Found) {
	a.mu.Lock()
	mine := a.session.ClaimAuto(f.ID)
	a.mu.Unlock()
	if !mine {
		a.resolve(f.ID, autocheck.Later, "")
		return
	}
	outcome, written := a.askSentence(f)
	a.mu.Lock()
	a.session.ReleaseAuto(f.ID)
	a.mu.Unlock()
	a.resolve(f.ID, outcome, written)
}

func (a *App) askSentence(f autocheck.Found) (autocheck.Outcome, string) {
	p := ipc.DiffPayload(f.Sentence, f.Corrected, f.AppName, f.Notes)
	p.Esc = false
	ticket, answer, ok := a.openPopover(p, a.sentenceAnchor(f), keys{accept: true}, func(s *popover.Session) bool {
		return s.HoldsAuto(f.ID) && s.Showing() == nil // else the user moved on, or pressed the hotkey
	})
	if !ok {
		return autocheck.Later, ""
	}
	go a.expirePopup(ticket)
	switch got := <-answer; got.Choice {
	case ipc.Accept:
		if a.writeFix(f, got.Text) {
			return autocheck.Applied, got.Text
		}
		return autocheck.Later, ""
	case ipc.Dismiss:
		return autocheck.Dismissed, ""
	default:
		return autocheck.Later, ""
	}
}

func (a *App) sentenceAnchor(f autocheck.Found) place.Anchor {
	last := f.Start + max(0, text.Len16(f.Sentence)-1)
	snap, err := a.helper.Snapshot(a.settings().ExcludedApps, helper.Range{Loc: f.Start, Len: 1}, helper.Range{Loc: last, Len: 1})
	var s place.Sentence
	if err == nil && snap.PID == f.PID() {
		s.Field, s.Window = snap.Field, snap.Window
		if len(snap.Bounds) == 2 {
			s.First, s.Last = snap.Bounds[0], snap.Bounds[1]
		}
	}
	at, why := place.BySentence(s, a.Shell.Screens(), a.Shell.Cursor())
	a.Log("auto anchor " + why)
	return at
}

// writeFix puts corrected over the fix's sentence, wherever that is by now. The helper writes only if the
// sentence is still there as it was checked.
func (a *App) writeFix(f autocheck.Found, corrected string) bool {
	s := a.settings()
	if snap, err := a.helper.Snapshot(s.ExcludedApps); err == nil && snap.PID == f.PID() && snap.Text != nil {
		if at, ok := autocheck.Locate(text.ToUTF16(*snap.Text), f.Start, f.Sentence); ok {
			f.Start = at
		}
	}
	method, err := a.helper.ReplaceRange(helper.Edit{
		Range: helper.Range{Loc: f.Start, Len: text.Len16(f.Sentence)}, Text: corrected, Expect: f.Sentence, PID: f.PID(),
	})
	a.Log("auto write " + helper.Outcome(method, err))
	if err != nil {
		a.showMessage(i18n.Fill(s.Strings().AutoWriteFailed, "hotkey", s.Hotkey.Label()), place.Anchor{})
		return false
	}
	a.applied(f.Sentence, corrected, f.Notes)
	return true
}

// pendingAction settles a fix in the menu-bar list. Its own app is brought forward for the write.
func (a *App) pendingAction(id int, choice ipc.Choice) {
	if choice != ipc.Accept {
		a.resolve(id, autocheck.Dismissed, "")
		return
	}
	a.mu.Lock()
	f, ok := a.checker.InboxItem(id)
	a.mu.Unlock()
	if !ok {
		return
	}
	a.hidePanel()
	if f.PID() != 0 {
		a.helper.Activate(f.PID())
	}
	a.sleep(250 * time.Millisecond)
	if a.writeFix(f, f.Corrected) {
		a.resolve(id, autocheck.Applied, f.Corrected)
	}
}
