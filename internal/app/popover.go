package app

import (
	"context"
	"time"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/flow"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/popover"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

const (
	messageTime = 2200 * time.Millisecond
	// An untouched auto-check popup moves to the menu-bar list after this long.
	popupIdle = 8 * time.Second
)

// keys a popover takes from every app while it is up.
type keys struct{ accept, dismiss bool }

func always(*popover.Session) bool { return true }

// notLoading keeps "Checking…" up when the hotkey is pressed again: that run goes on.
func notLoading(s *popover.Session) bool {
	p := s.Showing()
	return p == nil || p.Kind != ipc.Loading
}

// openPopover shows p over whatever was up, if allow still says so once it is its turn.
func (a *App) openPopover(p ipc.PopoverPayload, at place.Anchor, k keys, allow func(*popover.Session) bool) (popover.Ticket, <-chan popover.Answer, bool) {
	p.Lang = a.settings().Lang()
	if !at.Known() {
		at = place.BelowMouse(a.Shell.Cursor())
	}
	screens := a.Shell.Screens()

	a.popoverMu.Lock()
	defer a.popoverMu.Unlock()
	a.mu.Lock()
	if !allow(&a.session) {
		a.mu.Unlock()
		return 0, nil, false
	}
	ticket, answer, closed := a.session.Open(p, at)
	r := a.session.Place(screens)
	a.mu.Unlock()

	closed.Answer(ipc.Later)
	a.Shell.GrabKeys(k.accept, k.dismiss)
	a.Shell.Emit(Popover, ipc.EventPopoverShow, p)
	a.Shell.Place(Popover, r)
	a.Shell.Show(Popover)
	return ticket, answer, true
}

// closePopoverIf closes it, unless something else took its place first.
func (a *App) closePopoverIf(choice ipc.Choice, still func(*popover.Session) bool) {
	a.popoverMu.Lock()
	defer a.popoverMu.Unlock()
	a.mu.Lock()
	if !still(&a.session) {
		a.mu.Unlock()
		return
	}
	closed := a.session.Close()
	a.mu.Unlock()

	a.Shell.GrabKeys(false, false)
	a.Shell.Hide(Popover)
	closed.Answer(choice)
}

// ClosePopover is the user's answer, by button or key.
func (a *App) ClosePopover(choice ipc.Choice) { a.closePopoverIf(choice, always) }

func (a *App) resizePopover(h, w float64) {
	screens := a.Shell.Screens()
	a.popoverMu.Lock()
	defer a.popoverMu.Unlock()
	a.mu.Lock()
	ok := a.session.Resize(h, w) && a.session.Showing() != nil
	var r place.Rect
	if ok {
		r = a.session.Place(screens)
	}
	a.mu.Unlock()
	if ok {
		a.Shell.Place(Popover, r)
	}
}

func (a *App) showMessage(message string, at place.Anchor) { a.showMessageIf(message, at, always) }

func (a *App) showMessageIf(message string, at place.Anchor, allow func(*popover.Session) bool) {
	ticket, _, shown := a.openPopover(ipc.PopoverPayload{Kind: ipc.Message, Message: message}, at, keys{}, allow)
	if !shown {
		return
	}
	go func() {
		a.sleep(messageTime)
		a.closePopoverIf(ipc.Dismiss, func(s *popover.Session) bool { return s.IsCurrent(ticket) })
	}()
}

// expirePopup closes an untouched popup; the wait starts over while the mouse is on it.
func (a *App) expirePopup(t popover.Ticket) {
	for current := true; current; {
		a.sleep(popupIdle)
		if a.ctx.Err() != nil {
			return
		}
		mouse := a.Shell.Cursor()
		hovered := false
		a.closePopoverIf(ipc.Later, func(s *popover.Session) bool {
			hovered = s.IsCurrent(t) && s.Hovered(mouse)
			return s.IsCurrent(t) && !hovered
		})
		current = hovered
	}
}

// ---------- Hotkey runs ----------

func (a *App) helperEvent(e helper.Event) {
	switch {
	case e.Restarted:
		a.registerHotkeys()
	case e.TrustChanged:
		if trusted, err := a.helper.Trusted(); err == nil {
			a.noticeTrust(trusted)
		}
	case e.Hotkey == helper.Fix:
		a.run("hotkey", settings.NoTone)
	case e.Hotkey == helper.ToneMenu:
		a.toneMenu()
	}
}

// toneMenu lets the user pick how to rewrite, over the app they are writing in.
func (a *App) toneMenu() {
	if !a.toneMu.TryLock() {
		return // the menu is open already
	}
	a.closePopoverIf(ipc.Later, notLoading)
	t := a.settings().Strings()
	items := []MenuItem{{ID: "title", Label: t.RewriteAs, Disabled: true}}
	labels := map[settings.Tone]string{
		settings.Natural: t.Natural, settings.Formal: t.Formal, settings.Friendly: t.Friendly,
		settings.Short: t.Short, settings.Translate: t.Translate,
	}
	for _, tone := range settings.Tones {
		items = append(items, MenuItem{ID: string(tone), Label: labels[tone]})
	}
	const react = "react"
	items = append(items, MenuItem{}, MenuItem{ID: react, Label: t.HowItReads})
	id := a.Shell.PopupMenu(items)
	a.toneMu.Unlock()
	switch id {
	case react:
		r := a.newRun()
		a.Log("react outcome=" + string(a.flow.React(a.ctx, r)))
	default:
		if tone, ok := settings.ParseTone(id); ok {
			a.run("menu", tone)
		}
	}
}

// run fixes the selection, or rewrites it in a tone.
func (a *App) run(trigger string, tone settings.Tone) {
	a.closePopoverIf(ipc.Later, notLoading) // a fix still showing waits in the menu-bar list
	r := a.newRun()
	o := a.flow.Run(a.ctx, r, tone)
	kind, message := a.currentStatus()
	a.Log(trigger + " tone=" + string(tone) + " outcome=" + string(o) + " status=" + string(kind) + " " + message)
}

// newRun notes where the selection is: under it, else under its field, else at the mouse.
func (a *App) newRun() run {
	rect, precise, ok := a.helper.Caret(a.settings().ExcludedApps)
	if !ok {
		a.Log("anchor mouse")
		return run{App: a}
	}
	a.Log("anchor " + map[bool]string{true: "selection", false: "field"}[precise])
	return run{a, place.BelowRect(rect)}
}

// run is the app as one hotkey run sees it: its popovers sit by the text it started from.
type run struct {
	*App
	at place.Anchor
}

var _ flow.Deps = run{}

func (r run) Settings() settings.Settings { return r.settings() }

func (r run) ReadSelection(excluded []string) (helper.Selection, error) {
	s, err := r.helper.Read(excluded)
	r.Log("read app=" + s.BundleID + " " + helper.Outcome(s.Method, err))
	if err == nil {
		r.setTrusted(true)
	}
	return s, err
}

func (r run) WriteSelection(text string, s helper.Selection) error {
	method, err := r.helper.Write(text, s)
	r.Log("write " + helper.Outcome(method, err))
	return err
}

func (r run) CopyText(text string) error {
	err := r.helper.Copy(text)
	r.Log("copy " + helper.Outcome("", err))
	return err
}

func (r run) Check(ctx context.Context, text string, tone settings.Tone, app string) (engine.Result, error) {
	return r.check(ctx, text, tone, app, engine.Hotkey)
}

func (r run) React(ctx context.Context, text string) (string, error) {
	s := r.settings()
	return r.engineFor(s, engine.Hotkey, "").React(ctx, text, s.ExplainLang)
}

func (r run) SetStatus(kind ipc.StatusKind, message string) { r.setStatus(kind, message) }
func (r run) Rest()                                         { r.rest() }
func (r run) Notify(message string)                         { r.notify(message) }

func (r run) ShowLoading() {
	p := ipc.PopoverPayload{Kind: ipc.Loading, Message: r.settings().Strings().Checking}
	r.openPopover(p, r.at, keys{}, always)
}

func (r run) HideLoading()               { r.ClosePopover(ipc.Later) }
func (r run) ShowMessage(message string) { r.showMessage(message, r.at) }

func (r run) ShowDiff(p ipc.PopoverPayload) popover.Answer {
	p.Esc = true
	_, answer, _ := r.openPopover(p, r.at, keys{true, true}, always)
	return <-answer
}

func (r run) ShowReaction(reaction string) {
	p := ipc.PopoverPayload{Kind: ipc.Note, Message: reaction, Esc: true}
	r.openPopover(p, r.at, keys{true, true}, always)
}

func (r run) Applied(original, corrected string, notes []string) {
	r.applied(original, corrected, notes)
}

// AccessibilityLost shows the way to fix it: the user just asked for something that needs the permission.
func (r run) AccessibilityLost() {
	r.setTrusted(false)
	r.openPanel(true)
}
