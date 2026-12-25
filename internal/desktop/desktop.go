// Package desktop is the app's windows on macOS: two web views from Wails, and the menu-bar icon, menus,
// dialogs and notifications from AppKit.
package desktop

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/tinwritescode/ugrammar/internal/app"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
)

// cornerRadius matches the panel and popover card in the web UI.
const cornerRadius = 18

type Options struct {
	// ID names the running app: a second launch with the same one opens the first's panel instead.
	ID string
	// Pages is the built web UI.
	Pages fs.FS
	// Theme is "dark" or "light" to not follow the system, for screenshots.
	Theme string
}

type Desktop struct {
	wails   *application.App
	windows map[app.Window]*application.WebviewWindow
	theme   string
	events  *app.App
	ready   chan struct{} // closed once the windows are up and events is set

	keysMu sync.Mutex
	keys   map[ipc.Choice]bool // grabbed now
}

var _ app.Shell = (*Desktop)(nil)

// accelerators of the keys a popover takes.
var accelerators = map[ipc.Choice]string{ipc.Accept: "Cmd+Enter", ipc.Dismiss: "Escape"}

// New prepares the windows. It does not return in a second instance, which hands over to the first and exits.
func New(o Options) *Desktop {
	d := &Desktop{theme: o.Theme, windows: map[app.Window]*application.WebviewWindow{}, keys: map[ipc.Choice]bool{}, ready: make(chan struct{})}
	current = d
	d.wails = application.New(application.Options{
		Name:   app.Name,
		Logger: slog.New(slog.DiscardHandler),
		Assets: application.AssetOptions{Handler: http.FileServerFS(o.Pages), DisableLogging: true},
		Mac:    application.MacOptions{ActivationPolicy: application.ActivationPolicyAccessory},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: o.ID,
			OnSecondInstanceLaunch: func(s application.SecondInstanceData) {
				<-d.ready
				for _, arg := range s.Args {
					if strings.HasPrefix(arg, app.Name+"://") {
						d.events.OpenLink(arg)
						return
					}
				}
				d.events.OpenPanel()
			},
		},
	})
	// Never shown for a menu-bar app, but copy, paste and undo in the panel's fields go through it.
	d.wails.Menu.Set(application.DefaultApplicationMenu())

	glass := application.MacWindow{
		Backdrop:            application.MacBackdropTranslucent,
		TranslucentMaterial: application.NSVisualEffectMaterialPopover,
		CornerRadius:        cornerRadius,
		CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
			application.MacWindowCollectionBehaviorFullScreenAuxiliary,
	}
	popover := glass
	popover.WindowClass = application.MacWindowClassPanel
	popover.PanelPreferences = application.MacPanelPreferences{FloatingPanel: true, NonActivating: true}
	popover.WindowLevel = application.MacWindowLevelScreenSaver
	d.window(app.Popover, "/popover.html", place.PopoverW, 200, popover)
	panel := glass
	panel.WindowLevel = application.MacWindowLevelFloating
	d.window(app.Panel, "/tray.html", place.TrayW, 400, panel)
	return d
}

func (d *Desktop) window(name app.Window, page string, w, h int, mac application.MacWindow) {
	d.windows[name] = d.wails.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: string(name), Title: app.Name, URL: page, Width: w, Height: h,
		Hidden: true, Frameless: true, DisableResize: true,
		BackgroundType: application.BackgroundTypeTranslucent, Mac: mac,
		DefaultContextMenuDisabled: true,
	})
}

// Run shows a until the user quits. It must be called on the main thread.
func (d *Desktop) Run(a *app.App) error {
	d.events = a
	d.wails.RegisterService(application.NewService(a.API()))
	d.wails.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		<-d.ready // a link can be what launched the app
		a.OpenLink(e.Context().URL())
	})
	// Opened again from Finder or a notification.
	d.wails.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		<-d.ready
		a.OpenPanel()
	})
	d.windows[app.Panel].OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) { a.PanelBlurred() })
	d.wails.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		for _, w := range d.windows {
			for w.NativeWindow() == nil { // made at about the same time
				time.Sleep(5 * time.Millisecond)
			}
		}
		setTheme(d.theme)
		neverKey(d.native(app.Popover))
		close(d.ready)
		a.Start()
	})
	return d.wails.Run()
}

// Context ends when the app quits.
func (d *Desktop) Context() context.Context { return d.wails.Context() }

func (d *Desktop) native(w app.Window) unsafe.Pointer { return d.windows[w].NativeWindow() }

func (d *Desktop) Emit(w app.Window, event string, data any) {
	d.windows[w].DispatchWailsEvent(&application.CustomEvent{Name: event, Data: data})
}

func (d *Desktop) GrabKeys(accept, dismiss bool) {
	d.keysMu.Lock()
	defer d.keysMu.Unlock()
	for choice, want := range map[ipc.Choice]bool{ipc.Accept: accept, ipc.Dismiss: dismiss} {
		if want == d.keys[choice] {
			continue
		}
		if !want {
			_ = d.wails.GlobalShortcut.Unregister(accelerators[choice])
			d.keys[choice] = false
			continue
		}
		// Another app may own the key; the popover's buttons still work.
		d.keys[choice] = d.wails.GlobalShortcut.Register(accelerators[choice], func() { d.events.ClosePopover(choice) }) == nil
	}
}

func (d *Desktop) Quit() { d.wails.Quit() }
