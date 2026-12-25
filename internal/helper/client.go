package helper

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
	"github.com/tinwritescode/ugrammar/internal/settings"
)

// Transport sends one command and returns its reply object; see Process.Request.
type Transport interface {
	Request(cmd string, args map[string]any, timeout time.Duration) []byte
}

// Client is the helper's protocol, typed: one method per command. Command names, argument and reply shapes,
// timeouts, error codes, hotkey slots and the Keychain item live here and in main.swift's dispatch, nowhere else.
type Client struct{ t Transport }

func NewClient(t Transport) *Client { return &Client{t} }

// Error is a code from the helper or its transport. Codes without a constant are passed on as they are.
type Error string

const (
	NotTrusted       Error = "accessibility_not_trusted"
	ExcludedApp      Error = "excluded_app"
	SecureField      Error = "secure_field"
	NoSelection      Error = "no_selection"
	FocusChanged     Error = "focus_changed"
	ClipboardChanged Error = "clipboard_changed"  // something else was copied just before the paste
	NotRunning       Error = "helper_not_running" // not up (yet), or it died while asked
	TimedOut         Error = "helper_timeout"
	BadReply         Error = "bad_reply" // does not match the protocol
)

func (e Error) Error() string { return string(e) }

// Slot is one of the two global hotkeys the helper registers.
type Slot int

const (
	Fix      Slot = 1 // check the selection; set by the user, ⌥⌘G by default
	ToneMenu Slot = 2 // fixed ⌥⌘T
)

// The app's first name; changing it would lose saved keys.
func keychainItem() map[string]any {
	return map[string]any{"service": "Proofy", "account": "api-key"}
}

// call sends cmd and decodes a successful reply into out, which may be nil.
func (c *Client) call(cmd string, args map[string]any, timeout time.Duration, out any) error {
	b := c.t.Request(cmd, args, timeout)
	var head struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	switch {
	case json.Unmarshal(b, &head) != nil:
		return BadReply
	case !head.OK && head.Error == "":
		return BadReply
	case !head.OK:
		return Error(head.Error)
	case out != nil && json.Unmarshal(b, out) != nil:
		return BadReply
	}
	return nil
}

// Trusted is whether the app has Accessibility permission. An error means the helper could not say.
func (c *Client) Trusted() (bool, error) {
	var r struct{ Trusted bool }
	err := c.call("status", nil, 10*time.Second, &r)
	return r.Trusted, err
}

// PromptAccessibility shows the macOS prompt.
func (c *Client) PromptAccessibility() { _ = c.call("prompt_ax", nil, 10*time.Second, nil) }

func (c *Client) SetHotkey(s Slot, h settings.Hotkey) error {
	return c.call("set_hotkey", map[string]any{"key": h.Key, "mods": h.Mods, "slot": s}, 10*time.Second, nil)
}

// Selection is the selected text and the app it is in.
type Selection struct {
	Text string
	// Method is how it was read, and so how to write it back: "ax" or "clipboard".
	Method   string
	BundleID string
	AppName  string
	PID      int // 0 when unknown
}

func (c *Client) Read(excluded []string) (Selection, error) {
	var r struct {
		Selection
		Text *string
	}
	if err := c.call("read", map[string]any{"excluded": excluded}, 8*time.Second, &r); err != nil {
		return Selection{}, err
	}
	if r.Text == nil {
		return Selection{}, BadReply
	}
	if *r.Text == "" {
		return Selection{}, NoSelection
	}
	r.Selection.Text = *r.Text
	return r.Selection, nil
}

func withPID(args map[string]any, pid int) map[string]any {
	if pid != 0 {
		args["pid"] = pid
	}
	return args
}

type written struct{ Method string }

// Write replaces the selection s was read from, and returns the method used.
func (c *Client) Write(text string, s Selection) (method string, err error) {
	args := withPID(map[string]any{"text": text}, s.PID)
	if s.Method != "" {
		args["method"] = s.Method
	}
	var r written
	err = c.call("write", args, 8*time.Second, &r)
	return r.Method, err
}

// Copy puts text on the clipboard; no paste, and the old contents are not restored.
func (c *Client) Copy(text string) error {
	return c.call("copy", map[string]any{"text": text}, 3*time.Second, nil)
}

// Caret is where the selection is on screen; precise when the app reported its own bounds, else it is the
// focused field. false when there is nothing visible to point at.
func (c *Client) Caret(excluded []string) (r place.Rect, precise, ok bool) {
	var out struct {
		Visible, Precise bool
		X, Y, W, H       *float64
	}
	err := c.call("caret", map[string]any{"excluded": excluded, "deep": true}, 1500*time.Millisecond, &out)
	if err != nil || !out.Visible || out.X == nil || out.Y == nil || out.W == nil || out.H == nil {
		return place.Rect{}, false, false
	}
	return place.Rect{X: *out.X, Y: *out.Y, W: *out.W, H: *out.H}, out.Precise, true
}

// Snapshot is the focused field's text and caret. Offsets are UTF-16.
type Snapshot struct {
	Visible  bool
	Text     *string // nil when the field cannot be read
	Caret    int
	SelLen   int
	PID      int
	BundleID string
	AppName  string
	// Why there is no text, for the log.
	Reason any
	// Screen bounds per requested range, nil where unknown. These three come only when ranges were asked for.
	Bounds []*place.Rect
	Field  *place.Rect
	Window *place.Rect
}

// Range is a stretch of text in UTF-16 units.
type Range struct {
	Loc int `json:"loc"`
	Len int `json:"len"`
}

func (c *Client) Snapshot(excluded []string, ranges ...Range) (Snapshot, error) {
	if ranges == nil {
		ranges = []Range{}
	}
	var s Snapshot
	if err := c.call("snapshot", map[string]any{"excluded": excluded, "ranges": ranges}, 3*time.Second, &s); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// Edit replaces a range with Text, only if it still reads Expect.
type Edit struct {
	Range
	Text, Expect string
	PID          int
}

func (c *Client) ReplaceRange(e Edit) (method string, err error) {
	var r written
	err = c.call("replace_range", withPID(map[string]any{"loc": e.Loc, "len": e.Len, "text": e.Text, "expect": e.Expect}, e.PID), 5*time.Second, &r)
	return r.Method, err
}

// Activate brings the app with this pid forward.
func (c *Client) Activate(pid int) {
	_ = c.call("activate", withPID(map[string]any{}, pid), 3*time.Second, nil)
}

func (c *Client) AppInfo(ids []string) []ipc.AppInfo {
	r := struct{ Apps []ipc.AppInfo }{}
	if c.call("app_info", map[string]any{"ids": ids}, 10*time.Second, &r) != nil || r.Apps == nil {
		return []ipc.AppInfo{}
	}
	return r.Apps
}

// APIKey is the saved key, "" when there is none.
func (c *Client) APIKey() (string, error) {
	var r struct{ Value string }
	err := c.call("keychain_get", keychainItem(), 10*time.Second, &r)
	return r.Value, err
}

// SetAPIKey saves the key; an empty one deletes it.
func (c *Client) SetAPIKey(key string) error {
	item := keychainItem()
	if key == "" {
		return c.call("keychain_delete", item, 10*time.Second, nil)
	}
	item["value"] = key
	return c.call("keychain_set", item, 10*time.Second, nil)
}

// Outcome is an action's result for the debug log: how it went, never the text.
func Outcome(method string, err error) string {
	var e Error
	switch {
	case errors.As(err, &e):
		return "err=" + string(e)
	case err != nil:
		return "err=" + err.Error()
	case method == "":
		method = "-"
	}
	return "ok method=" + method
}
