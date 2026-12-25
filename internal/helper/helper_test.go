package helper

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tinwritescode/ugrammar/internal/settings"
)

// fake answers every command with one reply and records what was sent, as JSON.
type fake struct {
	reply string
	sent  []string
}

func (f *fake) Request(cmd string, args map[string]any, _ time.Duration) []byte {
	b, _ := json.Marshal(args)
	f.sent = append(f.sent, cmd+" "+string(b))
	return []byte(f.reply)
}

func (f *fake) want(t *testing.T, sent ...string) {
	t.Helper()
	if got := strings.Join(f.sent, "\n"); got != strings.Join(sent, "\n") {
		t.Errorf("sent:\n%s\nwant:\n%s", got, strings.Join(sent, "\n"))
	}
	f.sent = nil
}

func TestRead(t *testing.T) {
	f := &fake{reply: `{"id":1,"ok":true,"text":"I has","method":"ax","pid":7,"appName":"Notes","bundleId":"com.apple.Notes"}`}
	c := NewClient(f)
	s, err := c.Read([]string{"com.x"})
	if want := (Selection{"I has", "ax", "com.apple.Notes", "Notes", 7}); err != nil || s != want {
		t.Errorf("%+v, %v", s, err)
	}
	f.want(t, `read {"excluded":["com.x"]}`)

	for reply, want := range map[string]Error{
		`{"ok":false,"error":"secure_field"}`: SecureField,
		`{"ok":false,"error":"weird"}`:        Error("weird"),
		`{"ok":true,"text":""}`:               NoSelection,
		`{"ok":true}`:                         BadReply,
		`{"ok":true,"text":5}`:                BadReply,
		`{"ok":false}`:                        BadReply,
		`nope`:                                BadReply,
	} {
		if _, err := NewClient(&fake{reply: reply}).Read(nil); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", reply, err, want)
		}
	}
}

func TestWrites(t *testing.T) {
	f := &fake{reply: `{"ok":true,"method":"ax"}`}
	c := NewClient(f)
	if m, err := c.Write("I have", Selection{PID: 7, Method: "clipboard"}); m != "ax" || err != nil {
		t.Error(m, err)
	}
	c.Write("x", Selection{})
	if m, err := c.ReplaceRange(Edit{Range{4, 5}, "have", "has", 3}); m != "ax" || err != nil {
		t.Error(m, err)
	}
	c.Copy("I have")
	c.Activate(9)
	f.want(t,
		`write {"method":"clipboard","pid":7,"text":"I have"}`,
		`write {"text":"x"}`,
		`replace_range {"expect":"has","len":5,"loc":4,"pid":3,"text":"have"}`,
		`copy {"text":"I have"}`,
		`activate {"pid":9}`)
}

func TestAPIKey(t *testing.T) {
	f := &fake{reply: `{"ok":true,"value":null}`}
	c := NewClient(f)
	if k, err := c.APIKey(); k != "" || err != nil {
		t.Error(k, err)
	}
	c.SetAPIKey("k")
	c.SetAPIKey("")
	f.want(t,
		`keychain_get {"account":"api-key","service":"Proofy"}`,
		`keychain_set {"account":"api-key","service":"Proofy","value":"k"}`,
		`keychain_delete {"account":"api-key","service":"Proofy"}`)
	// A Keychain that cannot be read is not the same as no key.
	f.reply = `{"ok":false,"error":"keychain_status_-25308"}`
	if _, err := c.APIKey(); err == nil || err.Error() != "keychain_status_-25308" {
		t.Error(err)
	}
}

func TestSetHotkey(t *testing.T) {
	f := &fake{reply: `{"ok":true}`}
	NewClient(f).SetHotkey(ToneMenu, settings.Hotkey{Key: "T", Mods: []settings.Mod{settings.Alt, settings.Cmd}})
	f.want(t, `set_hotkey {"key":"T","mods":["alt","cmd"],"slot":2}`)
}

func TestCaretNeedsAVisibleRect(t *testing.T) {
	r, precise, ok := NewClient(&fake{reply: `{"ok":true,"visible":true,"precise":true,"x":1,"y":2,"w":3,"h":4}`}).Caret(nil)
	if !ok || !precise || r.X != 1 || r.H != 4 {
		t.Error(r, precise, ok)
	}
	for _, reply := range []string{`{"ok":true,"visible":false}`, `{"ok":true,"visible":true,"x":1}`} {
		if _, _, ok := NewClient(&fake{reply: reply}).Caret(nil); ok {
			t.Error(reply)
		}
	}
}

func TestSnapshot(t *testing.T) {
	f := &fake{reply: `{"ok":true,"visible":true,"text":"hi","caret":2,"selLen":1,"pid":4,"bundleId":"b","bounds":[{"x":1,"y":2,"w":3,"h":4},null]}`}
	c := NewClient(f)
	s, err := c.Snapshot([]string{}, Range{3, 1}, Range{9, 1})
	if err != nil || !s.Visible || s.Text == nil || *s.Text != "hi" || s.Caret != 2 || s.SelLen != 1 || s.PID != 4 || s.BundleID != "b" || len(s.Bounds) != 2 || s.Bounds[0].W != 3 || s.Bounds[1] != nil {
		t.Errorf("%+v, %v", s, err)
	}
	c.Snapshot([]string{})
	f.want(t, `snapshot {"excluded":[],"ranges":[{"loc":3,"len":1},{"loc":9,"len":1}]}`, `snapshot {"excluded":[],"ranges":[]}`)
}

// script is a helper made of a shell script.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func status(p *Process, timeout time.Duration) (ok bool, code string) {
	var r struct {
		OK    bool
		Error string
	}
	json.Unmarshal(p.Request("status", nil, timeout), &r)
	return r.OK, r.Error
}

func TestProcessRestartsAndFailsWhatWasWaiting(t *testing.T) {
	var mu sync.Mutex
	var seen []Event
	restarted := make(chan struct{}, 8)
	// Dies on its first request, once; later ones answer each line.
	path := script(t, `dir=$(dirname "$0")
if [ ! -f "$dir/ran" ]; then touch "$dir/ran"; read line; exit 1; fi
echo '{"event":"hotkey","slot":2}'; echo '{"event":"hotkey","slot":7}'; echo '{"event":"ready"}'; echo garbage
while read line; do id=$(echo "$line" | sed 's/.*"id":\([0-9]*\).*/\1/'); echo "{\"id\":$id,\"ok\":true}"; done`)
	p := Start(t.Context(), path, func(e Event) {
		mu.Lock()
		seen = append(seen, e)
		mu.Unlock()
		if e.Restarted {
			restarted <- struct{}{}
		}
	})
	if ok, code := status(p, 5*time.Second); ok || code != string(NotRunning) {
		t.Errorf("a helper that died answered %v %q", ok, code)
	}
	// Sent while no helper is up: waits for the next one.
	if ok, code := status(p, 5*time.Second); !ok {
		t.Error(code)
	}
	<-restarted
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	hotkeys := 0
	for _, e := range seen {
		if e.Hotkey == ToneMenu {
			hotkeys++
		} else if !e.Restarted {
			t.Errorf("unexpected event %+v", e)
		}
	}
	if hotkeys != 1 {
		t.Errorf("events %+v", seen)
	}
}

func TestProcessTimeouts(t *testing.T) {
	silent := Start(t.Context(), script(t, "cat >/dev/null"), func(Event) {})
	if ok, code := status(silent, 300*time.Millisecond); ok || code != string(TimedOut) {
		t.Error(ok, code)
	}
	silent.mu.Lock()
	if len(silent.pending) != 0 {
		t.Error("a timed-out request is still pending")
	}
	silent.mu.Unlock()
	missing := Start(t.Context(), "/nonexistent/helper", func(Event) {})
	if ok, code := status(missing, 200*time.Millisecond); ok || code != string(NotRunning) {
		t.Error(ok, code)
	}
}

// Needs the Swift helper: bun run helper.
func TestRealHelper(t *testing.T) {
	path, _ := filepath.Abs("../../helper/.build/release/grammar-helper")
	if _, err := os.Stat(path); err != nil {
		t.Skip("the Swift helper is not built")
	}
	p := Start(t.Context(), path, func(Event) {})
	if ok, code := status(p, 5*time.Second); !ok {
		t.Error(code)
	}
	if err := NewClient(p).call("no_such_cmd", nil, 2*time.Second, nil); err == nil || err.Error() != "unknown_command" {
		t.Error(err)
	}
	if err := NewClient(p).call("status", map[string]any{"expires": 1}, 2*time.Second, nil); err == nil || err.Error() != "expired" {
		t.Error("a command read too late ran:", err)
	}
}
