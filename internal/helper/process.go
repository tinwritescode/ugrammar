// Package helper talks to grammar-helper, the Swift program that does the Accessibility, clipboard, hotkey
// and Keychain work. This file runs it; client.go has its commands.
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"sync"
	"time"
)

// Event is something the helper reports by itself.
type Event struct {
	// Slot of the hotkey that was pressed; 0 with the others.
	Hotkey Slot
	// Restarted: a new helper process is up, with no hotkeys registered.
	Restarted bool
	// TrustChanged: some app gained or lost the Accessibility permission; ask Trusted whether it was this one.
	TrustChanged bool
}

const (
	respawnAfter = time.Second
	// A snapshot carries a whole text field, and app_info carries icons.
	maxLine = 64 << 20
)

// Process keeps a helper running, starting a new one when it dies, and sends it JSON lines.
type Process struct {
	path   string
	events func(Event)

	mu      sync.Mutex
	stdin   io.Writer     // nil while no helper is up
	up      chan struct{} // closed while one is
	pending map[uint64]chan []byte
	nextID  uint64

	writing sync.Mutex // one line at a time
}

// Start runs the helper at path until ctx ends. events may send commands; hotkeys reach it one at a time.
func Start(ctx context.Context, path string, events func(Event)) *Process {
	p := &Process{path: path, events: events, up: make(chan struct{}), pending: map[uint64]chan []byte{}}
	go func() {
		for first := true; ctx.Err() == nil; first = false {
			p.runOnce(ctx, first)
			select {
			case <-ctx.Done():
			case <-time.After(respawnAfter):
			}
		}
	}()
	return p
}

func (p *Process) runOnce(ctx context.Context, first bool) {
	cmd := exec.CommandContext(ctx, p.path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if cmd.Start() != nil {
		return
	}
	p.mu.Lock()
	p.stdin = stdin
	close(p.up)
	p.mu.Unlock()
	if !first {
		// Not in this goroutine: the handler sends commands, whose replies are read below.
		go p.events(Event{Restarted: true})
	}

	hotkeys := make(chan Slot, 16)
	defer close(hotkeys)
	go func() {
		for s := range hotkeys {
			p.events(Event{Hotkey: s})
		}
	}()
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		p.onLine(lines.Bytes(), hotkeys)
	}

	p.mu.Lock()
	p.stdin = nil
	p.up = make(chan struct{})
	waiting := p.pending
	p.pending = map[uint64]chan []byte{}
	p.mu.Unlock()
	for _, reply := range waiting {
		reply <- failure(NotRunning)
	}
	_ = stdin.Close() // it exits when stdin closes
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

func (p *Process) onLine(line []byte, hotkeys chan<- Slot) {
	var m struct {
		ID    *uint64 `json:"id"`
		Event string  `json:"event"`
		Slot  Slot    `json:"slot"`
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch {
	case m.Event == "trust":
		go p.events(Event{TrustChanged: true})
		return
	case m.Event == "hotkey" && (m.Slot == Fix || m.Slot == ToneMenu):
		select {
		case hotkeys <- m.Slot:
		default: // a backlog of presses is not worth replaying
		}
		return
	case m.Event != "":
		return
	}
	if m.ID == nil {
		return
	}
	p.mu.Lock()
	reply := p.pending[*m.ID]
	delete(p.pending, *m.ID)
	p.mu.Unlock()
	if reply != nil {
		reply <- append([]byte(nil), line...)
	}
}

func failure(e Error) []byte {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": string(e)})
	return b
}

// Request sends one command and returns its reply object. It never fails: trouble on the way comes back as
// {"ok":false,"error":…}, like the helper's own errors. It waits, within timeout, for a helper still starting.
func (p *Process) Request(cmd string, args map[string]any, timeout time.Duration) []byte {
	expires := time.Now().Add(timeout).UnixMilli()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	p.mu.Lock()
	up := p.up
	p.mu.Unlock()
	select {
	case <-up:
	case <-deadline.C:
		return failure(NotRunning)
	}

	reply := make(chan []byte, 1)
	p.mu.Lock()
	stdin := p.stdin
	if stdin == nil {
		p.mu.Unlock()
		return failure(NotRunning)
	}
	p.nextID++
	id := p.nextID
	p.pending[id] = reply
	p.mu.Unlock()

	// A stuck helper reads this late: it must not write over text long after the user was told it failed.
	msg := map[string]any{"id": id, "cmd": cmd, "expires": expires}
	for k, v := range args {
		msg[k] = v
	}
	line, err := json.Marshal(msg)
	if err == nil {
		p.writing.Lock()
		_, err = stdin.Write(append(line, '\n'))
		p.writing.Unlock()
	}
	if err != nil {
		p.forget(id)
		return failure(NotRunning)
	}
	select {
	case r := <-reply:
		return r
	case <-deadline.C:
		p.forget(id)
		return failure(TimedOut)
	}
}

func (p *Process) forget(id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pending, id)
}
