package desktop

/*
#cgo CFLAGS: -fobjc-arc -mmacosx-version-min=13.0
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework UniformTypeIdentifiers -framework UserNotifications -mmacosx-version-min=13.0
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"encoding/json"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/tinwritescode/ugrammar/internal/app"
	"github.com/tinwritescode/ugrammar/internal/place"
)

// onMain runs f on the main thread and waits for it. The main loop keeps turning while f shows a dialog or menu.
func onMain[T any](f func() T) T { return application.InvokeSyncWithResult(f) }

func do(f func()) { application.InvokeSync(f) }

// cstrings converts for one call; free them after it.
func cstrings(ss ...string) (cs []*C.char, free func()) {
	for _, s := range ss {
		cs = append(cs, C.CString(s))
	}
	return cs, func() {
		for _, c := range cs {
			C.free(unsafe.Pointer(c))
		}
	}
}

func rect(r C.ug_rect) place.Rect {
	return place.Rect{X: float64(r.x), Y: float64(r.y), W: float64(r.w), H: float64(r.h)}
}

func menuJSON(items []app.MenuItem) string {
	b, err := json.Marshal(items)
	if err != nil {
		panic(err) // plain strings and bools
	}
	return string(b)
}

// Clicks reach whichever desktop is running; there is one per process.
var (
	current     *Desktop
	popupPicked = make(chan string, 1)
)

//export ugIconClicked
func ugIconClicked() { go current.events.IconClicked() }

//export ugMenuPicked
func ugMenuPicked(id *C.char) {
	picked := C.GoString(id)
	go current.events.Menu(picked)
}

//export ugPopupPicked
func ugPopupPicked(id *C.char) {
	select {
	case popupPicked <- C.GoString(id):
	default:
	}
}

func (d *Desktop) Place(w app.Window, r place.Rect) {
	do(func() {
		C.ug_place(d.native(w), C.ug_rect{C.double(r.X), C.double(r.Y), C.double(r.W), C.double(r.H)})
	})
}

func (d *Desktop) Show(w app.Window) {
	do(func() { C.ug_show(d.native(w), C.bool(w == app.Panel)) })
}

func (d *Desktop) Hide(w app.Window) { do(func() { C.ug_hide(d.native(w)) }) }

func (d *Desktop) Visible(w app.Window) bool {
	return onMain(func() bool { return bool(C.ug_visible(d.native(w))) })
}

func (d *Desktop) Screens() []place.Screen {
	return onMain(func() []place.Screen {
		var found [16]C.ug_screen
		var out []place.Screen
		for _, s := range found[:C.ug_screens(&found[0], C.int(len(found)))] {
			out = append(out, place.Screen{Bounds: rect(s.bounds), Work: rect(s.work)})
		}
		return out
	})
}

func (d *Desktop) Cursor() place.Point {
	r := onMain(func() place.Rect { return rect(C.ug_cursor()) })
	return place.Point{X: r.X, Y: r.Y}
}

func (d *Desktop) MenuBarIcon() (place.Rect, bool) {
	var r C.ug_rect
	ok := onMain(func() bool { return bool(C.ug_status_rect(&r)) })
	return rect(r), ok
}

func (d *Desktop) SetMenuBar(title, tooltip string, menu []app.MenuItem) {
	c, free := cstrings(title, tooltip, menuJSON(menu))
	defer free()
	do(func() { C.ug_status_set(c[0], c[1], c[2]) })
}

func (d *Desktop) PopupMenu(items []app.MenuItem) string {
	c, free := cstrings(menuJSON(items))
	defer free()
	select {
	case <-popupPicked: // late, from an earlier menu
	default:
	}
	if !onMain(func() bool { return bool(C.ug_popup_menu(c[0])) }) {
		return ""
	}
	select {
	case id := <-popupPicked:
		return id
	case <-time.After(time.Second): // AppKit may send the action just after the menu closes
		return ""
	}
}

func (d *Desktop) Notify(body string) bool {
	c, free := cstrings(app.Name, body)
	defer free()
	return bool(C.ug_notify(c[0], c[1])) // safe on any thread, and it waits: never on the main one
}

func (d *Desktop) Ask(q app.Dialog) bool {
	c, free := cstrings(q.Title, q.Body, q.OK, q.Cancel)
	defer free()
	return onMain(func() bool { return bool(C.ug_ask(c[0], c[1], c[2], c[3], C.bool(q.Warning))) })
}

func (d *Desktop) PickApp() string {
	return onMain(func() string {
		p := C.ug_pick_app()
		defer C.free(unsafe.Pointer(p)) // NULL is fine
		return C.GoString(p)
	})
}

func (d *Desktop) DragApp(path string) {
	c, free := cstrings(path)
	defer free()
	do(func() { C.ug_drag_file(d.native(app.Panel), c[0]) })
}

func (d *Desktop) HideApp() { do(func() { C.ug_hide_app() }) }

func setTheme(name string) {
	if name == "dark" || name == "light" {
		do(func() { C.ug_set_dark(C.bool(name == "dark")) })
	}
}

func neverKey(w unsafe.Pointer) { do(func() { C.ug_never_key(w) }) }
