package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/settings"
	"github.com/tinwritescode/ugrammar/internal/update"
)

// desk is a fake Mac: the desktop, the system, the helper and one text field.
type desk struct {
	mu sync.Mutex

	// The field in front: the whole text is selected for the hotkey, and the caret is at its end.
	text      string
	untrusted bool
	key       string
	keyFails  bool

	shown    map[Window]bool
	popover  ipc.PopoverPayload
	panel    ipc.TrayState
	events   []string
	keys     keys
	bar      menuBar
	notified []string
	muted    bool // macOS refuses notifications
	asked    []Dialog
	answer   bool
	pick     string // from the next popup menu
	quit     bool
	log      []string
	calls    []string // helper commands other than polling

	release *update.Release
	fails   error

	opened     []string
	resetFails error
	helperDown bool
}

func (d *desk) with(f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f()
}

func (d *desk) Request(cmd string, args map[string]any, _ time.Duration) []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	reply := map[string]any{"ok": true}
	fail := func(e helper.Error) []byte { return fmt.Appendf(nil, `{"ok":false,"error":%q}`, string(e)) }
	switch cmd {
	case "snapshot":
		if d.untrusted {
			return fail(helper.NotTrusted)
		}
		n := len(d.text)
		reply = map[string]any{"ok": true, "visible": true, "text": d.text, "caret": n, "selLen": 0, "pid": 7, "bundleId": "com.x", "appName": "X"}
	case "status":
		if d.helperDown {
			return fail(helper.TimedOut)
		}
		reply["trusted"] = !d.untrusted
	case "caret":
		reply = map[string]any{"ok": true, "visible": true, "precise": true, "x": 100, "y": 100, "w": 50, "h": 20}
	case "read":
		if d.untrusted {
			return fail(helper.NotTrusted)
		}
		reply = map[string]any{"ok": true, "text": d.text, "method": "ax", "pid": 7, "bundleId": "com.x", "appName": "X"}
	case "write":
		d.text = args["text"].(string)
	case "replace_range":
		loc, expect := args["loc"].(int), args["expect"].(string)
		if !strings.HasPrefix(d.text[loc:], expect) {
			return fail(helper.FocusChanged)
		}
		d.text = d.text[:loc] + args["text"].(string) + d.text[loc+len(expect):]
	case "keychain_get":
		reply["value"] = d.key
	case "keychain_set":
		if d.keyFails {
			return fail("keychain_status_-25308")
		}
		d.key = args["value"].(string)
	}
	if cmd != "snapshot" {
		d.calls = append(d.calls, cmd)
	}
	b, err := json.Marshal(reply)
	if err != nil {
		panic(err)
	}
	return b
}

func (d *desk) Emit(_ Window, event string, data any) {
	d.with(func() {
		d.events = append(d.events, event)
		switch v := data.(type) {
		case ipc.PopoverPayload:
			d.popover = v
		case ipc.TrayState:
			d.panel = v
		}
	})
}
func (d *desk) Place(Window, place.Rect) {}
func (d *desk) Show(w Window)            { d.with(func() { d.shown[w] = true }) }
func (d *desk) Hide(w Window)            { d.with(func() { d.shown[w] = false }) }
func (d *desk) Visible(w Window) bool    { d.mu.Lock(); defer d.mu.Unlock(); return d.shown[w] }
func (d *desk) Screens() []place.Screen {
	return []place.Screen{{Bounds: place.Rect{W: 1440, H: 900}, Work: place.Rect{Y: 25, W: 1440, H: 875}}}
}
func (d *desk) Cursor() place.Point             { return place.Point{X: 1000, Y: 800} }
func (d *desk) MenuBarIcon() (place.Rect, bool) { return place.Rect{X: 1200, W: 30, H: 25}, true }
func (d *desk) GrabKeys(accept, dismiss bool)   { d.with(func() { d.keys = keys{accept, dismiss} }) }
func (d *desk) SetMenuBar(title, tip string, m []MenuItem) {
	d.with(func() { d.bar = menuBar{title, tip, m} })
}
func (d *desk) PopupMenu([]MenuItem) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pick
}
func (d *desk) Notify(body string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notified = append(d.notified, body)
	return !d.muted
}
func (d *desk) Ask(q Dialog) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, q)
	return d.answer
}
func (d *desk) PickApp() string { return "/Applications/Y.app" }
func (d *desk) DragApp(string)  {}
func (d *desk) HideApp()        {}
func (d *desk) Quit()           { d.with(func() { d.quit = true }) }
func (d *desk) Open(url string) error {
	d.with(func() { d.opened = append(d.opened, url) })
	return nil
}
func (d *desk) Reveal(string) error          { return nil }
func (d *desk) ResetAccessibility() error    { return d.resetFails }
func (d *desk) AppID(string) (string, error) { return "com.y", nil }
func (d *desk) AppPath() string              { return "/Applications/ugrammar.app" }
func (d *desk) LaunchAtLogin() bool          { return true }
func (d *desk) SetLaunchAtLogin(bool) error  { return nil }
func (d *desk) Relaunch() error              { return nil }
func (d *desk) Check(context.Context) (*update.Release, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.release, d.fails
}
func (d *desk) Install(context.Context, update.Release) error { return nil }

const (
	fixes     = `echo '{"type":"result","is_error":false,"result":"<corrected>I have an apple.</corrected>"}'`
	signedOut = `echo '{"type":"result","is_error":true,"api_error_status":null,"result":"Not logged in · Please run /login"}'; exit 1`
)

// inApp runs f in a started app whose engine is a claude CLI made of the given shell script, on a fake clock.
func inApp(t *testing.T, script string, patch settings.Patch, f func(t *testing.T, a *App, d *desk)) {
	t.Helper()
	dir := t.TempDir()
	claude := filepath.Join(dir, "claude")
	setClaude(t, claude, script)
	base := settings.Patch{
		"provider": "claudeCli", "claudePath": claude, "language": "en", "firstRunAcknowledged": true, "autoCheck": false, "explain": false,
	}
	for k, v := range patch {
		base[k] = v
	}
	if _, _, err := settings.Open(dir).Update(base); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		d := &desk{text: "I has a apple.", shown: map[Window]bool{}}
		a := New(ctx, Config{
			Version: "1.0.0", Dir: dir, Shell: d, System: d, Updater: d,
			Log:    func(s string) { d.with(func() { d.log = append(d.log, s) }) },
			Helper: func(func(helper.Event)) helper.Transport { return d },
		})
		a.Start()
		synctest.Wait()
		defer func() {
			a.ClosePopover(ipc.Dismiss)
			cancel()
			synctest.Wait()
		}()
		f(t, a, d)
	})
}

func setClaude(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncat >/dev/null\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// until waits, on the fake clock, for something to become true.
func until(t *testing.T, what string, d *desk, ok func() bool) {
	t.Helper()
	for range 400 {
		synctest.Wait()
		d.mu.Lock()
		done := ok()
		d.mu.Unlock()
		if done {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("never happened: %s\nlog:\n%s", what, strings.Join(d.log, "\n"))
}

func (d *desk) diffUp() bool { return d.shown[Popover] && d.popover.Kind == ipc.Diff }

func press(a *App) { go a.helperEvent(helper.Event{Hotkey: helper.Fix}) }

func TestHotkeyFixesTheSelection(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		press(a)
		until(t, "the diff", d, d.diffUp)
		if d.keys != (keys{true, true}) || !d.popover.Esc || d.bar.title != "ug" {
			t.Errorf("keys %+v, esc %v, title %q", d.keys, d.popover.Esc, d.bar.title)
		}
		a.ClosePopover(ipc.Accept)
		until(t, "the fix", d, func() bool { return d.text == "I have an apple." })
		if d.shown[Popover] || d.keys != (keys{}) {
			t.Error("the popover or its keys stayed")
		}
		if slices.Contains(d.calls, "keychain_get") {
			t.Error("read the Keychain for an engine without a key")
		}
		week := a.panelState().Week.This
		if week.Words != 4 || week.Fixes == 0 {
			t.Errorf("statistics: %+v", week)
		}
	})
}

func TestDismissedFixIsNotWritten(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		press(a)
		until(t, "the diff", d, d.diffUp)
		a.ClosePopover(ipc.Dismiss)
		time.Sleep(time.Second)
		if d.text != "I has a apple." {
			t.Error("wrote", d.text)
		}
	})
}

func TestSignedOutClaudeSaysWhatToDo(t *testing.T) {
	inApp(t, signedOut, nil, func(t *testing.T, a *App, d *desk) {
		press(a)
		until(t, "the error", d, func() bool { return d.bar.title == "ug!" })
		until(t, "the notification", d, func() bool { return len(d.notified) == 1 })
		if want := i18n.For(i18n.EN).ClaudeLogin; !strings.Contains(d.notified[0], want) {
			t.Error(d.notified)
		}
		// Signed in again.
		setClaude(t, a.settings().ClaudePath, fixes)
		if r := a.API().TestConnection(ipc.EngineDraft{}); !r.OK {
			t.Error(r)
		}
		if kind, _ := a.currentStatus(); kind != ipc.Idle {
			t.Error("still", kind)
		}
	})
}

func TestAutoCheckShowsAndAppliesAFix(t *testing.T) {
	inApp(t, fixes, settings.Patch{"autoCheck": true}, func(t *testing.T, a *App, d *desk) {
		until(t, "the popup", d, d.diffUp)
		if d.keys != (keys{accept: true}) || d.popover.Esc {
			t.Error("the popup took Esc from the app being typed in")
		}
		a.ClosePopover(ipc.Accept)
		until(t, "the fix", d, func() bool { return d.text == "I have an apple." })
	})
}

func TestUntouchedPopupWaitsInTheList(t *testing.T) {
	inApp(t, fixes, settings.Patch{"autoCheck": true}, func(t *testing.T, a *App, d *desk) {
		until(t, "the popup", d, d.diffUp)
		until(t, "the list", d, func() bool { return !d.shown[Popover] && d.bar.title == "ug 1" })
		pending := a.panelState().Pending
		if len(pending) != 1 {
			t.Fatal(pending)
		}
		go a.API().PendingAction(pending[0].ID, ipc.Accept)
		until(t, "the fix", d, func() bool { return d.text == "I have an apple." && d.bar.title == "ug" })
	})
}

// The failure the Rust app kept to itself: check-as-you-type with a signed-out Claude just looked idle.
func TestAutoCheckFailureIsShownOnceAndClears(t *testing.T) {
	inApp(t, signedOut, settings.Patch{"autoCheck": true}, func(t *testing.T, a *App, d *desk) {
		until(t, "the error", d, func() bool { return d.bar.title == "ug!" && len(d.notified) == 1 })
		d.with(func() { d.text = "She go home." })
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if len(d.notified) != 1 {
			t.Error("told again:", d.notified)
		}
		setClaude(t, a.settings().ClaudePath, fixes)
		d.with(func() { d.text = "He have a apple." })
		until(t, "recovery", d, func() bool { return d.bar.title != "ug!" })
	})
}

func TestLostAccessibilityIsShown(t *testing.T) {
	inApp(t, fixes, settings.Patch{"autoCheck": true}, func(t *testing.T, a *App, d *desk) {
		a.setStatus(ipc.Failed, "an old error")
		d.with(func() { d.untrusted = true })
		until(t, "the warning", d, func() bool { return d.bar.title == "ug?" && len(d.notified) == 1 })
		if p := a.permissions()[0]; p.Granted || !p.Stale {
			t.Errorf("%+v", p)
		}
		d.with(func() { d.untrusted = false })
		until(t, "recovery", d, func() bool { return d.bar.title != "ug?" })
	})
}

// With check-as-you-type off nothing else would notice.
func TestTrustEventIsNoticed(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		d.with(func() { d.untrusted = true })
		a.helperEvent(helper.Event{TrustChanged: true})
		if d.bar.title != "ug?" || len(d.notified) != 1 {
			t.Error("loss", d.bar.title, d.notified)
		}
		a.helperEvent(helper.Event{TrustChanged: true}) // another app's grant
		if len(d.notified) != 1 {
			t.Error("told again", d.notified)
		}
		d.with(func() { d.untrusted = false })
		a.helperEvent(helper.Event{TrustChanged: true})
		if d.bar.title != "ug" {
			t.Error("grant", d.bar.title)
		}
		d.with(func() { d.helperDown = true })
		if p := a.CheckPermissions()[0]; !p.Granted {
			t.Error("a helper that does not answer was taken for a missing permission")
		}
	})
}

func TestHotkeyWithoutPermissionOpensTheSteps(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		d.with(func() { d.untrusted = true })
		a.helperEvent(helper.Event{Hotkey: helper.Fix})
		until(t, "the steps", d, func() bool { return d.shown[Panel] && slices.Contains(d.events, ipc.EventOpenPermissions) })
		if len(d.notified) != 0 {
			t.Error("also notified", d.notified)
		}
	})
}

func TestAskingForAccessibility(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		prompts := func() (n int) {
			for _, c := range d.calls {
				if c == "prompt_ax" {
					n++
				}
			}
			return n
		}
		want := func(step string, asked, stale bool, prompted, opened int) {
			t.Helper()
			if p := a.CheckPermissions()[0]; p.Granted || p.Asked != asked || p.Stale != stale || prompts() != prompted || len(d.opened) != opened {
				t.Errorf("%s: %+v, %d prompts, opened %v", step, p, prompts(), d.opened)
			}
		}
		d.with(func() { d.untrusted = true })
		want("lost", false, true, 0, 0)
		d.with(func() { d.resetFails = errors.New("tccutil") })
		a.panelAction("reset_ax")
		want("reset failed", false, true, 0, 1)
		d.with(func() { d.resetFails = nil })
		a.panelAction("reset_ax")
		want("reset", true, false, 1, 1)
		a.panelAction("ax")
		want("again", true, false, 1, 2)
	})
}

func TestPausingStopsAutoCheck(t *testing.T) {
	inApp(t, fixes, settings.Patch{"autoCheck": true, "paused": true}, func(t *testing.T, a *App, d *desk) {
		time.Sleep(5 * time.Second)
		if d.shown[Popover] || d.bar.title != "ug⏸" {
			t.Error("checked while paused", d.bar.title)
		}
		a.Menu(menuPause)
		until(t, "the popup", d, d.diffUp)
		a.setStatus(ipc.Failed, "signed out")
		a.Menu(menuPause)
		if d.bar.title != "ug⏸" {
			t.Error("an old error hides the pause:", d.bar.title)
		}
	})
}

func TestMessageClosesByItselfButNotItsSuccessor(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		a.showMessage("one", place.Anchor{})
		time.Sleep(2 * time.Second)
		a.showMessage("two", place.Anchor{})
		time.Sleep(time.Second)
		synctest.Wait()
		if !d.shown[Popover] || d.popover.Message != "two" {
			t.Error("the first message's timer closed the second")
		}
		until(t, "the end", d, func() bool { return !d.shown[Popover] })
	})
}

func TestNotificationFallsBackToThePopover(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		d.with(func() { d.muted = true })
		a.notify("hello")
		if !d.shown[Popover] || d.popover.Message != "hello" {
			t.Error("not shown")
		}
	})
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		d.with(func() { d.muted = true })
		press(a)
		until(t, "the fix", d, d.diffUp)
		a.notify("hello")
		if !d.diffUp() {
			t.Error("a fix still being looked at was replaced")
		}
	})
}

// The grant is seen again on every poll; a settings file that cannot be written must not mean a notification each time.
func TestGrantIsSavedOnce(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		a.updateSettings(settings.Patch{"accessibilityEverGranted": false})
		if err := os.Chmod(a.Dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(a.Dir, 0o700)
		a.setTrusted(false)
		for range 5 {
			a.setTrusted(true)
		}
		if len(d.notified) != 1 {
			t.Error(d.notified)
		}
	})
}

func TestToneMenuRewrites(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		d.with(func() { d.pick = "formal" })
		go a.helperEvent(helper.Event{Hotkey: helper.ToneMenu})
		until(t, "the diff", d, d.diffUp)
	})
}

func TestPanel(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		a.IconClicked()
		if !d.shown[Panel] || d.panel.Status != ipc.Idle {
			t.Fatal("not open")
		}
		a.pinPanel(true)
		a.PanelBlurred()
		if !d.shown[Panel] {
			t.Error("a pinned panel closed")
		}
		a.pinPanel(false)
		a.PanelBlurred()
		a.IconClicked() // the click that blurred it
		if d.shown[Panel] {
			t.Error("opened again")
		}
		time.Sleep(time.Second)
		a.IconClicked()
		if !d.shown[Panel] {
			t.Error("did not open")
		}
		if id := a.API().PickApp(); id != "com.y" || !d.shown[Panel] {
			t.Error(id)
		}
		a.API().TrayAction("quit")
		if !d.quit || d.shown[Panel] {
			t.Error("did not quit")
		}
	})
}

func TestUpdates(t *testing.T) {
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		note := func() ipc.UpdateNote { return a.panelState().UpdateNote }
		a.API().CheckUpdate()
		if note() != ipc.UpToDate {
			t.Error(note())
		}
		d.with(func() { d.fails = errors.New("offline") })
		a.API().CheckUpdate()
		if note() != ipc.UpdateFailed {
			t.Error(note())
		}
		d.with(func() { d.fails, d.release = nil, &update.Release{Version: "2.0.0"} })
		time.Sleep(updateEvery)
		synctest.Wait()
		if st := a.panelState(); st.Update != "2.0.0" || len(d.notified) != 1 {
			t.Error(st.Update, d.notified)
		}
		a.API().CheckUpdate()
		if len(d.notified) != 1 {
			t.Error("installed twice")
		}
	})
}

func TestFirstRun(t *testing.T) {
	first := settings.Patch{"language": nil, "firstRunAcknowledged": false}
	inApp(t, fixes, first, func(t *testing.T, a *App, d *desk) {
		s := a.settings()
		if len(d.asked) != 2 || s.Lang() != i18n.VI || s.ExplainLang != "Vietnamese" || !s.FirstRunAcknowledged {
			t.Errorf("%d dialogs, %+v", len(d.asked), s)
		}
	})
}

func TestConnectLink(t *testing.T) {
	key := "ug_" + strings.Repeat("a1", 32)
	link := "ugrammar://connect?key=" + key
	for _, bad := range []string{"ugrammar://other?key=" + key, "https://connect?key=" + key, "ugrammar://connect?key=ug_short", "ugrammar://connect", "%"} {
		if got := licenseFrom(bad); got != "" {
			t.Errorf("%s gave %s", bad, got)
		}
	}
	inApp(t, fixes, nil, func(t *testing.T, a *App, d *desk) {
		a.OpenLink(link)
		if d.key != "" || a.settings().Provider != settings.ClaudeCLI || !d.asked[0].Warning {
			t.Error("connected without consent")
		}
		d.answer, d.keyFails = true, true
		a.OpenLink(link)
		if a.settings().Provider != settings.ClaudeCLI || len(d.notified) != 1 {
			t.Error("switched the endpoint though the key was not saved")
		}
		d.keyFails = false
		a.OpenLink(link)
		if s := a.settings(); d.key != key || s.Endpoint != licenseEndpoint || s.Provider != settings.OpenAI || !a.panelState().HasAPIKey {
			t.Errorf("%+v", s)
		}
		a.setStatus(ipc.Failed, "key revoked")
		a.OpenLink(link)
		if kind, _ := a.currentStatus(); kind != ipc.Idle {
			t.Error("a new key left the old failure showing:", kind)
		}
	})
}

func TestDataDirCarriesOverProofy(t *testing.T) {
	support := t.TempDir()
	if err := os.Mkdir(filepath.Join(support, "Proofy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(support, "Proofy", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(DataDir(support), "settings.json")); err != nil {
		t.Error(err)
	}
}

// The log is for bug reports, so it must never hold what the user wrote.
func TestLogHoldsNoText(t *testing.T) {
	inApp(t, fixes, settings.Patch{"autoCheck": true}, func(t *testing.T, a *App, d *desk) {
		until(t, "the popup", d, d.diffUp)
		press(a)
		until(t, "the diff", d, func() bool { return d.diffUp() && d.popover.Esc })
		a.ClosePopover(ipc.Accept)
		until(t, "the fix", d, func() bool { return d.text == "I have an apple." })
		if log := strings.Join(d.log, "\n"); strings.Contains(log, "apple") {
			t.Error(log)
		}
	})
}
