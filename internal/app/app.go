// Package app is ugrammar itself: it ties the helper, the engine, auto-check, the popover and the menu-bar
// panel together. Windows, menus and dialogs are behind Shell, and macOS tools behind System, so all of it
// runs in tests.
//
// Its methods block on both, so call them from their own goroutine, never from the main thread.
package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/tinwritescode/ugrammar/internal/autocheck"
	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/flow"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/history"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/popover"
	"github.com/tinwritescode/ugrammar/internal/settings"
	"github.com/tinwritescode/ugrammar/internal/text"
	"github.com/tinwritescode/ugrammar/internal/update"
)

const (
	Name    = "ugrammar"
	repoURL = "https://github.com/tinwritescode/ugrammar"
	siteURL = "https://tinwritescode.xyz"
	axURL   = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
)

// Window is one of the two web views.
type Window string

const (
	// Popover never takes focus: the app being typed in keeps it.
	Popover Window = "popover"
	// Panel opens under the menu-bar icon and takes focus.
	Panel Window = "tray"
)

type MenuItem struct {
	ID, Label string // no label is a separator
	Disabled  bool
	Checked   *bool // set for an item that is switched on and off
}

// Dialog is a question with one or two buttons.
type Dialog struct {
	Title, Body string
	OK          string
	Cancel      string // "" for no second button
	Warning     bool
}

// Shell is the desktop: windows, the menu-bar icon, menus, dialogs, notifications.
type Shell interface {
	Emit(w Window, event string, data any)
	Place(w Window, r place.Rect)
	Show(w Window)
	Hide(w Window)
	Visible(w Window) bool

	Screens() []place.Screen
	Cursor() place.Point
	// MenuBarIcon is false when its place is not known.
	MenuBarIcon() (place.Rect, bool)

	// GrabKeys takes ⌘↩ and Esc from every app while a popover needs them.
	GrabKeys(accept, dismiss bool)
	SetMenuBar(title, tooltip string, menu []MenuItem)
	// PopupMenu opens a menu at the mouse and returns the picked id, "" for none.
	PopupMenu(items []MenuItem) string
	// Notify is false when macOS will not show it.
	Notify(body string) bool
	// Ask is true for OK.
	Ask(d Dialog) bool
	// PickApp returns the path of the app the user picks, "" for none.
	PickApp() string
	// DragApp starts dragging the app at path out of the panel.
	DragApp(path string)
	// HideApp gives focus back to the app the user was in.
	HideApp()
	Quit()
}

// System is what the app asks of macOS outside its own windows.
type System interface {
	Open(target string) error
	Reveal(path string) error
	ResetAccessibility() error
	// AppID is the bundle id of the app at path.
	AppID(path string) (string, error)
	// AppPath is this app's bundle, or its program when it runs without one.
	AppPath() string
	LaunchAtLogin() bool
	SetLaunchAtLogin(on bool) error
	// Relaunch opens the app again once it has quit.
	Relaunch() error
}

type Updater interface {
	Check(ctx context.Context) (*update.Release, error)
	Install(ctx context.Context, r update.Release) error
}

type Config struct {
	Version string
	// Dir holds settings.json and the history files.
	Dir string
	// Log takes diagnostics. Outcomes only: no text the user wrote ever reaches it.
	Log func(string)

	Shell  Shell
	System System
	// Updater is nil for a build that cannot replace itself.
	Updater Updater
	// Helper starts the helper; events may be called right away.
	Helper func(events func(helper.Event)) helper.Transport
}

type App struct {
	Config
	ctx      context.Context
	store    *settings.Store
	insights *history.Insights
	stats    *history.Stats
	helper   *helper.Client
	flow     *flow.Flow

	// mu guards the state below, and is never held across a call to Shell, System or the helper.
	mu            sync.Mutex
	status        ipc.StatusKind
	statusMessage string
	session       popover.Session
	checker       *autocheck.Checker
	autoCtx       context.Context // of the check-as-you-type that runs now, or ran last
	health        health
	// What the menu bar last showed of the checker.
	checkerSeen checkerView
	trusted     bool // Accessibility, as last seen
	grantNoted  bool // the grant was put in the settings, or that failed
	asked       bool // macOS has shown its own Accessibility prompt since launch
	hasKey      *bool
	panel       panel
	updated     string // version installed, waiting for a restart
	updateNote  ipc.UpdateNote

	// Each of these makes one kind of work happen one at a time, state and window together, so that the
	// screen always ends up showing the latest state. All are taken before mu.
	popoverMu sync.Mutex
	menuBarMu sync.Mutex
	menuBar   menuBar
	emitMu    sync.Mutex
	panelMu   sync.Mutex
	hotkeyMu  sync.Mutex
	toneMu    sync.Mutex
	updateMu  sync.Mutex
	autoMu    sync.Mutex
	stopAuto  context.CancelFunc // nil while auto-check is off
}

// New opens the saved data and starts the helper. Nothing shows until Start.
func New(ctx context.Context, c Config) *App {
	a := &App{
		Config:   c,
		ctx:      ctx,
		store:    settings.Open(c.Dir),
		insights: history.OpenInsights(c.Dir),
		stats:    history.OpenStats(c.Dir),
		flow:     flow.New(),
		status:   ipc.Idle,
		checker:  autocheck.New(),
		trusted:  true, // until Start asks
	}
	ready := make(chan struct{})
	a.helper = helper.NewClient(c.Helper(func(e helper.Event) {
		go func() {
			<-ready
			a.helperEvent(e)
		}()
	}))
	close(ready)
	return a
}

// DataDir is the app's folder in Application Support. The app was once called Proofy; its settings are
// carried over the first time.
func DataDir(support string) string {
	dir, old := filepath.Join(support, Name), filepath.Join(support, "Proofy")
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Stat(old); err == nil {
			_ = os.CopyFS(dir, os.DirFS(old))
		}
	}
	return dir
}

const updateEvery = 6 * time.Hour

// Start brings the app up, and asks what a first run has to ask. It returns once that is answered.
func (a *App) Start() {
	a.CheckPermissions() // first, so that a permission missing from the start is not taken for one just lost
	a.syncAuto()
	if a.Updater != nil {
		go func() {
			for a.sleep(0); a.ctx.Err() == nil; a.sleep(updateEvery) {
				a.pollUpdate()
			}
		}()
	}
	a.rest()
	a.registerHotkeys()

	if a.settings().Language == "" {
		lang := i18n.VI
		if a.Shell.Ask(Dialog{
			Title:  "Language · Ngôn ngữ",
			Body:   "Choose the language for ugrammar. You can change it later in Settings.\n\nChọn ngôn ngữ cho ugrammar. Có thể đổi sau trong Cài đặt.",
			OK:     "English",
			Cancel: "Tiếng Việt",
		}) {
			lang = i18n.EN
		}
		a.editSettings(func(s settings.Settings) settings.Patch {
			p := settings.Patch{"language": string(lang)}
			if !s.FirstRunAcknowledged {
				p["explainLang"] = lang.ExplainLang() // a fresh install also explains fixes in that language
			}
			return p
		})
	}
	if s := a.settings(); !s.FirstRunAcknowledged {
		t := s.Strings()
		a.Shell.Ask(Dialog{
			Title: t.WelcomeTitle,
			Body:  i18n.Fill(t.WelcomeBody, "hotkey", s.Hotkey.Label(), "endpoint", s.Endpoint),
			OK:    t.GetStarted,
		})
		a.updateSettings(settings.Patch{"firstRunAcknowledged": true})
	}
	if !a.isTrusted() {
		// The panel says why and how, rather than macOS's own prompt on every launch. It hangs from the icon,
		// which takes a moment to get its place in the menu bar.
		for range 20 {
			if _, ok := a.Shell.MenuBarIcon(); ok {
				break
			}
			a.sleep(100 * time.Millisecond)
		}
		a.openPanel(true)
	}
}

func (a *App) sleep(d time.Duration) {
	select {
	case <-a.ctx.Done():
	case <-time.After(d):
	}
}

// ---------- Settings ----------

func (a *App) settings() settings.Settings { return a.store.Get() }

func (a *App) updateSettings(p settings.Patch) {
	a.editSettings(func(settings.Settings) settings.Patch { return p })
}

// editSettings is the one way settings change, so that everything that depends on them follows.
func (a *App) editSettings(edit func(settings.Settings) settings.Patch) {
	before, after, err := a.store.Edit(edit)
	if err != nil {
		a.notify(i18n.Fill(before.Strings().SettingsSaveFailed, "error", err.Error()))
	}
	newEngine := !engine.NewSetup(before).Equal(engine.NewSetup(after))
	if newEngine {
		a.engineChanged()
	}
	a.syncAuto()
	if before.Hotkey.Label() != after.Hotkey.Label() {
		go a.registerHotkeys()
	}
	// A running check shows its own status, and an error stays until the engine that made it is replaced, or
	// the user pauses.
	a.restIf(func(now ipc.StatusKind) bool {
		return now != ipc.Checking && (now != ipc.Failed || newEngine || after.Paused)
	})
}

func (a *App) registerHotkeys() {
	a.hotkeyMu.Lock()
	defer a.hotkeyMu.Unlock()
	s := a.settings()
	if err := a.helper.SetHotkey(helper.Fix, s.Hotkey); err != nil {
		a.notify(i18n.Fill(s.Strings().HotkeyFailed, "error", err.Error()))
	}
	// Not worth a word when another app has it.
	tone := settings.Hotkey{Key: "T", Mods: []settings.Mod{settings.Alt, settings.Cmd}}
	a.Log("tone hotkey " + helper.Outcome("", a.helper.SetHotkey(helper.ToneMenu, tone)))
}

// saveAPIKey tells the user when it fails.
func (a *App) saveAPIKey(key string) bool {
	if err := a.helper.SetAPIKey(key); err != nil {
		a.notify(i18n.Fill(a.settings().Strings().KeySaveFailed, "error", err.Error()))
		return false
	}
	has := key != ""
	a.mu.Lock()
	a.hasKey = &has
	a.mu.Unlock()
	// What failed with the old key may work with this one.
	a.engineChanged()
	a.syncAuto()
	a.clearFailure()
	return true
}

// hasAPIKey asks the Keychain once; a failed read (the helper is still starting) is asked again next time.
func (a *App) hasAPIKey() bool {
	a.mu.Lock()
	known := a.hasKey
	a.mu.Unlock()
	if known != nil {
		return *known
	}
	key, err := a.helper.APIKey()
	if err != nil {
		return false
	}
	has := key != ""
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hasKey == nil { // else a key was saved meanwhile
		a.hasKey = &has
	}
	return *a.hasKey
}

// ---------- Engine ----------

// engineFor makes the engine s asks for. key is used instead of the saved one when given; the Keychain is
// only read for an engine that takes a key.
func (a *App) engineFor(s settings.Settings, p engine.Purpose, key string) *engine.Engine {
	if key == "" && s.Provider == settings.OpenAI {
		saved, err := a.helper.APIKey()
		if err != nil {
			a.Log("api key " + helper.Outcome("", err))
		}
		key = saved
	}
	return engine.NewSetup(s).Engine(time.Duration(s.TimeoutMs)*time.Millisecond, p, key)
}

// check asks the engine about text from the app with bundle id app.
func (a *App) check(ctx context.Context, body string, tone settings.Tone, app string, p engine.Purpose) (engine.Result, error) {
	s := a.settings()
	r, err := a.engineFor(s, p, "").Check(ctx, engine.NewSetup(s).Request(body, tone, app))
	if err == nil {
		a.stats.Record(today(), len(text.Fields(r.Original)), 0)
	}
	return r, err
}

// applied records text that was replaced, for the panel's statistics.
func (a *App) applied(original, corrected string, notes []string) {
	a.insights.Record(original, corrected, notes)
	a.stats.Record(today(), 0, len(diff.Spans(original, corrected)))
}

// today is the local date in days since the Unix epoch.
func today() int {
	y, m, d := time.Now().Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// ---------- Status ----------

func (a *App) currentStatus() (ipc.StatusKind, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status, a.statusMessage
}

func (a *App) setStatus(kind ipc.StatusKind, message string) {
	a.mu.Lock()
	a.status, a.statusMessage = kind, message
	a.mu.Unlock()
	a.refreshMenuBar()
}

// rest shows the status for when nothing is going on.
func (a *App) rest() { a.restIf(func(ipc.StatusKind) bool { return true }) }

// restIf is rest for a status that may be replaced. It looks and sets in one step: a hotkey run, a pause or a
// lost permission can come at any time.
func (a *App) restIf(may func(now ipc.StatusKind) bool) {
	a.mu.Lock()
	if may(a.status) {
		switch s := a.settings(); {
		case s.Paused:
			a.status, a.statusMessage = ipc.Paused, ""
		case !a.trusted:
			a.status, a.statusMessage = ipc.NeedsPermission, s.Strings().GrantAX
		default:
			a.status, a.statusMessage = ipc.Idle, ""
		}
	}
	a.mu.Unlock()
	a.refreshMenuBar()
}

func (a *App) clearFailure() {
	a.restIf(func(now ipc.StatusKind) bool { return now == ipc.Failed })
}

// notify tells the user something while another app is in front.
func (a *App) notify(body string) {
	if !a.Shell.Notify(body) {
		// Not over a fix the user is still looking at.
		a.showMessageIf(body, place.Anchor{}, func(s *popover.Session) bool {
			p := s.Showing()
			return p == nil || p.Kind != ipc.Diff
		})
	}
}

// ---------- Accessibility ----------

func (a *App) isTrusted() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trusted
}

// CheckPermissions asks macOS again. The permissions screen polls it.
func (a *App) CheckPermissions() []ipc.PermissionStatus {
	if trusted, err := a.helper.Trusted(); err == nil {
		a.setTrusted(trusted)
	} else {
		a.Log("accessibility unknown: " + err.Error()) // no answer is not a no
	}
	return a.permissions()
}

// noticeTrust is setTrusted for what was learned in the background: the user has to hear that ugrammar
// stopped working, unless the panel is there to show it.
func (a *App) noticeTrust(trusted bool) {
	if a.setTrusted(trusted) && !trusted && !a.Shell.Visible(Panel) {
		a.notify(a.settings().Strings().NeedsAX)
	}
}

// setTrusted takes what was just learned about the Accessibility permission, and reports whether that is
// news. The status follows, so losing it never goes unnoticed.
func (a *App) setTrusted(trusted bool) (changed bool) {
	a.mu.Lock()
	changed = a.trusted != trusted
	a.trusted = trusted
	remember := trusted && (changed || !a.grantNoted) // once: this runs on every poll, and saving can fail
	a.grantNoted = a.grantNoted || trusted
	a.mu.Unlock()
	if remember && !a.settings().AccessibilityEverGranted {
		a.updateSettings(settings.Patch{"accessibilityEverGranted": true})
	}
	if changed {
		a.Log("accessibility " + map[bool]string{true: "granted", false: "missing"}[trusted])
		// A missing permission matters more than an old error.
		a.restIf(func(now ipc.StatusKind) bool { return now != ipc.Checking && (now != ipc.Failed || !trusted) })
	}
	return changed
}

func (a *App) permissions() []ipc.PermissionStatus {
	a.mu.Lock()
	granted, asked := a.trusted, a.asked
	a.mu.Unlock()
	return []ipc.PermissionStatus{{
		ID: ipc.Accessibility, Granted: granted, Asked: asked,
		Stale: !granted && a.settings().AccessibilityEverGranted,
	}}
}

// askAccessibility leads to the switch in System Settings. macOS's own prompt does that the first time, and
// puts the app on the list; it would only be in the way of a System Settings opened along with it.
func (a *App) askAccessibility() {
	a.mu.Lock()
	first := !a.asked
	a.asked = true
	a.mu.Unlock()
	if first {
		a.helper.PromptAccessibility()
	} else {
		a.open(axURL)
	}
	a.refreshMenuBar()
}

// resetAccessibility drops a grant macOS no longer honours, and asks for a new one.
func (a *App) resetAccessibility() {
	if err := a.System.ResetAccessibility(); err != nil {
		a.Log("reset accessibility: " + err.Error())
		a.open(axURL) // the screen says how to do it by hand
		return
	}
	a.mu.Lock()
	a.asked = false
	a.mu.Unlock()
	a.updateSettings(settings.Patch{"accessibilityEverGranted": false})
	a.askAccessibility()
}

// open is for links and System Settings; there is nothing to do when it fails but note it.
func (a *App) open(target string) {
	if err := a.System.Open(target); err != nil {
		a.Log("open: " + err.Error())
	}
}
