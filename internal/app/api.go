package app

import (
	"strings"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/i18n"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

// API is what the web UI may call; src/renderer/bridge.ts names the same methods. Every exported method is
// reachable from a page, so nothing else belongs here.
type API struct{ a *App }

func (a *App) API() *API { return &API{a} }

func (p *API) AppVersion() string { return p.a.Version }

// ---------- Popover ----------

func (p *API) PopoverAction(c ipc.Choice) { p.a.ClosePopover(c) }

// PopoverSkip takes the diff's fixes the user turned off; accepting writes only the rest.
func (p *API) PopoverSkip(fixes []int) {
	p.a.mu.Lock()
	defer p.a.mu.Unlock()
	p.a.session.SetSkipped(fixes)
}

func (p *API) PopoverResize(height, width float64) { p.a.resizePopover(height, width) }

// PopoverCurrent is for a page that loaded after the first popover was shown.
func (p *API) PopoverCurrent() *ipc.PopoverPayload {
	p.a.mu.Lock()
	defer p.a.mu.Unlock()
	return p.a.session.Showing()
}

// AddWord is "Always keep": the engine leaves the word alone from now on.
func (p *API) AddWord(word string) {
	p.a.editSettings(func(s settings.Settings) settings.Patch {
		return settings.Patch{"dictionary": append(append([]string{}, s.Dictionary...), word)}
	})
}

// ---------- Panel ----------

func (p *API) GetTray() ipc.TrayState                   { return p.a.panelState() }
func (p *API) TrayAction(name string)                   { p.a.panelAction(name) }
func (p *API) TrayResize(height float64)                { p.a.resizePanel(height) }
func (p *API) PinTray(pinned bool)                      { p.a.pinPanel(pinned) }
func (p *API) PendingAction(id int, c ipc.Choice)       { p.a.pendingAction(id, c) }
func (p *API) CheckUpdate()                             { p.a.checkUpdateNow() }
func (p *API) CheckPermissions() []ipc.PermissionStatus { return p.a.CheckPermissions() }
func (p *API) AppInfo(ids []string) []ipc.AppInfo       { return p.a.helper.AppInfo(ids) }
func (p *API) SaveSettings(patch settings.Patch)        { p.a.updateSettings(patch) }

func (p *API) ClearInsights() {
	p.a.insights.Clear()
	p.a.refreshMenuBar()
}

// SetLaunchAtLogin: after a failure the panel shows the setting as it still is.
func (p *API) SetLaunchAtLogin(on bool) {
	if err := p.a.System.SetLaunchAtLogin(on); err != nil {
		p.a.Log("launch at login: " + err.Error())
	}
	p.a.refreshMenuBar()
}

func (p *API) SetAPIKey(key string) {
	if err := p.a.setAPIKey(key); err != nil {
		p.a.notify(i18n.Fill(p.a.settings().Strings().KeySaveFailed, "error", err.Error()))
	}
	p.a.refreshMenuBar()
}

// TestConnection makes a real call with the engine settings as typed, before they are saved.
func (p *API) TestConnection(d ipc.EngineDraft) ipc.ConnectionStatus {
	typed := settings.Patch{}
	for k, v := range d.Settings {
		if s, ok := v.(string); !ok || strings.TrimSpace(s) != "" {
			typed[k] = v
		}
	}
	s := p.a.settings().With(typed)
	message, err := p.a.engineFor(s, engine.Hotkey, d.APIKey).Test(p.a.ctx)
	if err != nil {
		return ipc.ConnectionStatus{Message: engine.Explain(err, s.Strings())}
	}
	if kind, _ := p.a.currentStatus(); kind == ipc.Failed {
		p.a.rest()
	}
	return ipc.ConnectionStatus{OK: true, Message: message}
}

// PickApp is the bundle id of an app the user picks, "" for none.
func (p *API) PickApp() string {
	p.a.pinPanel(true) // the dialog takes focus from it
	path := p.a.Shell.PickApp()
	p.a.pinPanel(false)
	p.a.Shell.Show(Panel)
	if path == "" {
		return ""
	}
	id, err := p.a.System.AppID(path)
	if err != nil {
		p.a.Log("pick app: " + err.Error())
	}
	return id
}

// DragApp starts a drag of this app, to drop on the Accessibility list in System Settings.
func (p *API) DragApp() { p.a.Shell.DragApp(p.a.System.AppPath()) }
