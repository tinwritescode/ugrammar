package app

import (
	"fmt"
	"reflect"
	"time"

	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

const (
	panelFirstH = 400
	topInsights = 5
	// A click on the icon first blurs an open panel, which closes it; the same click must not open it again.
	reopenAfter = 250 * time.Millisecond
)

// panel is the menu-bar panel's state.
type panel struct {
	hiddenAt time.Time
	// Stays up when it loses focus: a dialog is over it, or the user is in System Settings.
	pinned bool
	height float64 // as the page last asked
}

// ---------- Menu bar ----------

// menuBar is what the icon shows, and its right-click menu.
type menuBar struct {
	title, tooltip string
	menu           []MenuItem
}

// Ids of the right-click menu.
const (
	menuPause    = "pause"
	menuAX       = "ax"
	menuSettings = "settings"
	menuQuit     = "quit"
)

func titleAndLabel(kind ipc.StatusKind, t *i18n.Strings) (title, label string) {
	switch kind {
	case ipc.Checking:
		return "ug…", t.CheckingStatus
	case ipc.Paused:
		return "ug⏸", t.Paused
	case ipc.Failed:
		return "ug!", t.Error
	case ipc.NeedsPermission:
		return "ug?", t.NeedsPermission
	default:
		return "ug", t.Ready
	}
}

// menuBarNow: a status other than idle wins; then a background check; then how many fixes wait.
func (a *App) menuBarNow() menuBar {
	s := a.settings()
	t := s.Strings()
	a.mu.Lock()
	kind, message := a.status, a.statusMessage
	busy, waiting := a.checker.Busy(), len(a.checker.Inbox())
	a.mu.Unlock()

	title, label := titleAndLabel(kind, t)
	m := menuBar{title: title, tooltip: Name + " — " + label}
	if kind == ipc.Idle && busy {
		m.title, _ = titleAndLabel(ipc.Checking, t)
	} else if kind == ipc.Idle && waiting > 0 {
		m.title = fmt.Sprintf("%s %d", title, waiting)
	}
	if message != "" {
		label += " — " + message
	}
	m.menu = []MenuItem{
		{ID: "status", Label: i18n.Fill(t.MenuStatus, "status", label), Disabled: true},
		{ID: "hotkey", Label: i18n.Fill(t.MenuFix, "hotkey", s.Hotkey.Label()), Disabled: true},
		{},
		{ID: menuPause, Label: t.MenuPause, Checked: &s.Paused},
	}
	if kind == ipc.NeedsPermission {
		m.menu = append(m.menu, MenuItem{ID: menuAX, Label: t.GrantAX + "…"})
	}
	m.menu = append(m.menu, MenuItem{ID: menuSettings, Label: t.MenuSettings}, MenuItem{}, MenuItem{ID: menuQuit, Label: t.MenuQuit})
	return m
}

// refreshMenuBar shows the current state in the menu bar, and in the panel if it is open.
func (a *App) refreshMenuBar() {
	a.menuBarMu.Lock()
	if now := a.menuBarNow(); !reflect.DeepEqual(now, a.menuBar) {
		a.menuBar = now
		a.Shell.SetMenuBar(now.title, now.tooltip, now.menu)
	}
	a.menuBarMu.Unlock()
	if a.Shell.Visible(Panel) {
		go a.emitPanel() // may wait for the Keychain
	}
}

// Menu handles a pick from the right-click menu.
func (a *App) Menu(id string) {
	switch id {
	case menuPause:
		a.editSettings(func(s settings.Settings) settings.Patch { return settings.Patch{"paused": !s.Paused} })
	case menuAX:
		a.openPanel(true)
	case menuSettings:
		a.OpenPanel()
	case menuQuit:
		a.Shell.Quit()
	}
}

// ---------- Panel ----------

func (a *App) panelState() ipc.TrayState {
	s := a.settings()
	st := ipc.TrayState{
		Settings:      s,
		Hotkey:        s.Hotkey.Label(),
		Insights:      a.insights.Top(topInsights),
		Week:          a.stats.Summary(today()),
		HasAPIKey:     a.hasAPIKey(),
		Pending:       []ipc.PendingFix{},
		Permissions:   a.permissions(),
		LaunchAtLogin: a.System.LaunchAtLogin(),
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	st.Status, st.Message = a.status, a.statusMessage
	st.Update, st.UpdateNote = a.updated, a.updateNote
	for _, f := range a.checker.Inbox() {
		notes := f.Notes
		if notes == nil {
			notes = []string{}
		}
		st.Pending = append(st.Pending, ipc.PendingFix{ID: f.ID, AppName: f.AppName, Ops: diff.Words(f.Sentence, f.Corrected), Notes: notes})
	}
	return st
}

func (a *App) emitPanel() {
	a.emitMu.Lock()
	defer a.emitMu.Unlock()
	a.Shell.Emit(Panel, ipc.EventTrayState, a.panelState())
}

// OpenPanel shows the panel under the menu-bar icon.
func (a *App) OpenPanel() { a.openPanel(false) }

func (a *App) openPanel(onPermissions bool) {
	a.emitPanel()
	if onPermissions {
		// Pinned from the start, as the page will ask when it draws the steps: an app opened in the background
		// loses the focus at once, which would close the panel before anyone saw it.
		a.pinPanel(!a.isTrusted())
		a.Shell.Emit(Panel, ipc.EventOpenPermissions, nil)
	}
	a.panelMu.Lock()
	defer a.panelMu.Unlock()
	a.placePanel()
	a.Shell.Show(Panel)
}

// placePanel sizes the panel to its page and puts it under the icon.
func (a *App) placePanel() {
	screens := a.Shell.Screens()
	icon, ok := a.Shell.MenuBarIcon()
	if !ok && len(screens) > 0 { // hidden by a full menu bar: the top right corner
		b := screens[0].Bounds
		icon = place.Rect{X: b.X + b.W - 1, Y: b.Y, W: 1, H: screens[0].Work.Y - b.Y}
	}
	a.mu.Lock()
	h := a.panel.height
	a.mu.Unlock()
	if h <= 0 {
		h = panelFirstH
	}
	p := place.Tray(icon, screens)
	a.Shell.Place(Panel, place.Rect{X: p.X, Y: p.Y, W: place.TrayW, H: place.TrayHeight(h, icon, screens)})
}

func (a *App) resizePanel(h float64) {
	if !(h > 0) {
		return
	}
	a.mu.Lock()
	a.panel.height = h
	a.mu.Unlock()
	a.panelMu.Lock()
	defer a.panelMu.Unlock()
	a.placePanel()
}

func (a *App) hidePanel() {
	a.panelMu.Lock()
	defer a.panelMu.Unlock()
	a.hidePanelLocked()
}

func (a *App) hidePanelLocked() {
	if !a.Shell.Visible(Panel) {
		return
	}
	a.Shell.Hide(Panel)
	a.mu.Lock()
	a.panel.hiddenAt = time.Now()
	a.updateNote = ""
	a.mu.Unlock()
}

func (a *App) pinPanel(pinned bool) {
	a.mu.Lock()
	a.panel.pinned = pinned
	a.mu.Unlock()
}

// PanelBlurred closes the panel when the user clicks elsewhere.
func (a *App) PanelBlurred() {
	a.mu.Lock()
	pinned := a.panel.pinned
	a.mu.Unlock()
	if !pinned {
		a.hidePanel()
	}
}

// IconClicked opens or closes the panel.
func (a *App) IconClicked() {
	a.panelMu.Lock() // the blur of this same click may still be closing it
	visible := a.Shell.Visible(Panel)
	a.mu.Lock()
	justHidden := time.Since(a.panel.hiddenAt) < reopenAfter
	a.mu.Unlock()
	a.panelMu.Unlock()
	switch {
	case visible:
		a.hidePanel()
	case !justHidden:
		a.openPanel(!a.isTrusted())
	}
}

// panelAction runs a button of the panel: one of the names below, or a tone to rewrite the selection in.
func (a *App) panelAction(name string) {
	switch name { // these stay on screen beside System Settings and Finder
	case "ax":
		a.askAccessibility()
		return
	case "reset_ax":
		a.resetAccessibility()
		return
	case "reveal_app":
		if err := a.System.Reveal(a.System.AppPath()); err != nil {
			a.Log("reveal: " + err.Error())
		}
		return
	}
	a.hidePanel()
	switch name {
	case "quit":
		a.Shell.Quit()
	case "github":
		a.open(repoURL)
	case "license":
		a.open(siteURL)
	case "restart":
		if err := a.System.Relaunch(); err != nil {
			a.Log("relaunch: " + err.Error())
			return
		}
		a.Shell.Quit()
	default:
		if tone, ok := settings.ParseTone(name); ok {
			// Back to the app the user was writing in, whose selection is rewritten.
			a.Shell.HideApp()
			a.sleep(200 * time.Millisecond)
			a.run("panel", tone)
		}
	}
}
