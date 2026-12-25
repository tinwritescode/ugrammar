// Package flow is one hotkey press: read the selection, ask the engine, show the diff, write. The user's
// text is only touched when they accept, or at once with quick fix.
package flow

import (
	"context"
	"errors"
	"time"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/popover"
	"github.com/tinwritescode/ugrammar/internal/sentence"
	"github.com/tinwritescode/ugrammar/internal/settings"
	"github.com/tinwritescode/ugrammar/internal/text"
)

// Outcome names how a run ended, for the log and tests.
type Outcome string

const (
	Paused          Outcome = "paused"
	Busy            Outcome = "busy"
	Skipped         Outcome = "skipped"
	NoSelection     Outcome = "no_selection"
	NeedsPermission Outcome = "needs_permission"
	Failed          Outcome = "failed"
	Unchanged       Outcome = "unchanged"
	TooShort        Outcome = "too_short"
	Dismissed       Outcome = "dismissed"
	Applied         Outcome = "applied"
	WriteFailed     Outcome = "write_failed"
	Reacted         Outcome = "reacted"
)

// Deps is the app as a run sees it.
type Deps interface {
	Settings() settings.Settings
	ReadSelection(excluded []string) (helper.Selection, error)
	WriteSelection(text string, s helper.Selection) error
	// CopyText puts text on the clipboard, for the user to paste themselves.
	CopyText(text string) error
	// Check asks the engine; app is the bundle id the text came from, which picks that app's style.
	Check(ctx context.Context, text string, tone settings.Tone, app string) (engine.Result, error)
	React(ctx context.Context, text string) (string, error)
	SetStatus(kind ipc.StatusKind, message string)
	// Rest shows the status for when nothing is going on.
	Rest()
	Notify(message string)
	ShowLoading()
	HideLoading()
	ShowMessage(message string)
	// ShowDiff waits for the user's choice.
	ShowDiff(p ipc.PopoverPayload) popover.Answer
	// ShowReaction shows it until the user closes it, without waiting.
	ShowReaction(reaction string)
	// Applied records text that was replaced.
	Applied(original, corrected string, notes []string)
	// AccessibilityLost: a real action just found the permission missing. It tells the user.
	AccessibilityLost()
}

// Flow lets one run go at a time.
type Flow struct{ slot chan struct{} }

func New() *Flow { return &Flow{make(chan struct{}, 1)} }

// handover is how long a press waits for the run it interrupts, whose popover was just closed, to finish.
const handover = 150 * time.Millisecond

// start is what every run begins with: not paused, no other run, "Checking…" shown, and enough text
// selected. With an empty outcome the caller must call done.
func (f *Flow) start(d Deps) (sel helper.Selection, done func(), o Outcome) {
	s := d.Settings()
	t := s.Strings()
	if s.Paused {
		return sel, nil, Paused
	}
	select {
	case f.slot <- struct{}{}:
	case <-time.After(handover):
		return sel, nil, Busy
	}
	done = func() { <-f.slot }
	defer func() {
		if o != "" {
			done()
		}
	}()
	d.SetStatus(ipc.Checking, "")
	d.ShowLoading()
	sel, err := d.ReadSelection(s.ExcludedApps)
	switch {
	case errors.Is(err, helper.NotTrusted):
		d.HideLoading()
		d.SetStatus(ipc.NeedsPermission, t.GrantAX)
		d.AccessibilityLost()
		return sel, done, NeedsPermission
	case err != nil:
		d.ShowMessage(readError(t, err))
		d.Rest()
		if errors.Is(err, helper.NoSelection) {
			return sel, done, NoSelection
		}
		return sel, done, Skipped
	case len(text.Fields(sel.Text)) < sentence.MinWords:
		d.ShowMessage(t.TooShort)
		d.Rest()
		return sel, done, TooShort
	}
	return sel, done, ""
}

// Run fixes the selection, or rewrites it in a tone.
func (f *Flow) Run(ctx context.Context, d Deps, tone settings.Tone) Outcome {
	sel, done, o := f.start(d)
	if o != "" {
		return o
	}
	defer done()
	s := d.Settings()
	t := s.Strings()
	r, err := d.Check(ctx, sel.Text, tone, sel.BundleID)
	if err != nil {
		return engineFailed(d, err)
	}
	d.Rest()
	if r.Corrected == sel.Text {
		d.ShowMessage(t.NoErrors)
		return Unchanged
	}

	if s.QuickFix && tone == settings.NoTone {
		if err := d.WriteSelection(r.Corrected, sel); err != nil {
			d.HideLoading()
			return writeFailed(d, t, err, r.Corrected)
		}
		d.Applied(sel.Text, r.Corrected, r.Notes)
		d.ShowMessage(t.Applied)
		return Applied
	}
	a := d.ShowDiff(ipc.DiffPayload(sel.Text, r.Corrected, sel.AppName, r.Notes))
	if a.Choice != ipc.Accept {
		return Dismissed
	}
	if err := d.WriteSelection(a.Text, sel); err != nil {
		return writeFailed(d, t, err, a.Text)
	}
	// Insights count repeated mistakes; a translation is not one.
	if tone != settings.Translate {
		d.Applied(sel.Text, a.Text, r.Notes)
	}
	return Applied
}

// React answers "How does it read?" about the selection: shown, never written.
func (f *Flow) React(ctx context.Context, d Deps) Outcome {
	sel, done, o := f.start(d)
	if o != "" {
		return o
	}
	defer done()
	r, err := d.React(ctx, sel.Text)
	if err != nil {
		return engineFailed(d, err)
	}
	d.Rest()
	d.ShowReaction(r)
	return Reacted
}

func engineFailed(d Deps, err error) Outcome {
	t := d.Settings().Strings()
	msg := engine.Explain(err, t)
	if msg == "" {
		msg = t.EngineError
	}
	d.HideLoading()
	d.SetStatus(ipc.Failed, msg)
	d.Notify(i18n.Fill(t.CheckFailed, "msg", msg))
	return Failed
}

func readError(t *i18n.Strings, err error) string {
	switch {
	case errors.Is(err, helper.ExcludedApp):
		return t.SkipExcluded
	case errors.Is(err, helper.SecureField):
		return t.SkipSecure
	case errors.Is(err, helper.NoSelection):
		return t.SelectFirst
	}
	return i18n.Fill(t.ReadFailed, "code", err.Error())
}

// writeFailed keeps the fix on the clipboard so the wait is not lost, and says so only if that worked. What the
// user has just copied stays there instead.
func writeFailed(d Deps, t *i18n.Strings, err error, corrected string) Outcome {
	msg := i18n.Fill(t.WriteFailed, "code", err.Error())
	if errors.Is(err, helper.FocusChanged) {
		msg = t.FocusChanged
	}
	if !errors.Is(err, helper.ClipboardChanged) && d.CopyText(corrected) == nil {
		msg += " " + t.FixOnClipboard
	}
	d.Notify(msg)
	return WriteFailed
}
