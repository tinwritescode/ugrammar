// Package autocheck watches the focused field; when a sentence ends (or the user pauses inside one) and the
// text settles, it asks for a check of only that sentence. Pure state: the app feeds in snapshots and engine
// results, and carries out the effects.
package autocheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tinwritescode/ugrammar/internal/engine"
	"github.com/tinwritescode/ugrammar/internal/helper"
	"github.com/tinwritescode/ugrammar/internal/sentence"
	"github.com/tinwritescode/ugrammar/internal/text"
)

// Poll is how often to take a snapshot.
const Poll = 250 * time.Millisecond

const (
	stable = 500 * time.Millisecond
	// A typed . ? ! is a clear "sentence done": wait only long enough to skip "..." or "?!" mid-burst.
	punctStable = 200 * time.Millisecond
	// No . ? ! or newline yet: a pause this long means the user stopped to read, so check what is there.
	openStable = time.Second
	// A fix that came back after the user typed on opens once typing pauses this long.
	idle = 1500 * time.Millisecond

	maxCache = 200
	// Results are reused across apps and fields for this long; kept in memory only.
	cacheTTL = 10 * time.Minute
	// A sentence whose check failed is sent again only after this long.
	retryAfter = 30 * time.Second
	// Sentences waiting behind the one in flight; the oldest drops first.
	maxQueue = 3
	// Fixes not acted on stay in the menu-bar list this long.
	inboxTTL = 10 * time.Minute
	maxInbox = 10
	// How far a sentence may have moved and still be taken for the same one, in UTF-16 units.
	maxShift = 200
)

type field struct {
	pid      int
	bundleID string
}

// Found is a checked sentence the engine corrected.
type Found struct {
	ID        int
	field     field
	AppName   string
	Start     int // UTF-16, into its field's text as last seen
	Sentence  string
	Corrected string
	Notes     []string
	at        time.Time
}

func (f Found) PID() int { return f.field.pid }

func (f Found) sameAs(g Found) bool { return f.field == g.field && f.Sentence == g.Sentence }

// Job is one engine request; hand it back to CheckDone with the result.
type Job struct {
	Sentence string
	offset   int
	field    field
	appName  string
	// Field text when the sentence was sent, if the caret sat at its end; else nil.
	before []uint16
}

// BundleID picks the app's own writing style.
func (j Job) BundleID() string { return j.field.bundleID }

// Effects is what the app has to do, in this order.
type Effects struct {
	// Log lines say how things went, never text.
	Log []string
	// Hide the popup of this fix, 0 for none: the user started a new sentence, and the fix moved to the inbox.
	Hide  int
	Show  *Found
	Check *Job
}

func (e *Effects) logf(format string, args ...any) {
	e.Log = append(e.Log, fmt.Sprintf(format, args...))
}

// Outcome is how a shown or listed fix was settled.
type Outcome int

const (
	Applied Outcome = iota
	Dismissed
	// Later: closed without a decision; it waits in the inbox.
	Later
)

type cached struct {
	key      string
	sentence string
	// Corrected is "" when the engine found nothing to fix.
	corrected string
	notes     []string
	at        time.Time
}

// Checker is not safe for concurrent use.
type Checker struct {
	lastID  int
	field   field
	appName string

	text      []uint16
	caret     int
	changedAt time.Time
	logged    []uint16 // text already logged as having no sentence

	// Sentence seen ending at the caret; checked even if the user types past it before the text settles.
	candidate *sentence.Range
	inflight  string // key of the sentence being checked, "" for none
	queue     []sentence.Range
	cache     []cached // oldest first
	failed    map[string]time.Time
	// Keys dismissed this session, never shown again.
	dismissed map[string]bool
	showing   *Found
	// Fixes for this field that came back while the user typed; one opens per pause.
	waiting []Found
	// Fixes not acted on, from any app: the menu-bar list.
	inbox []Found
}

func New() *Checker {
	return &Checker{failed: map[string]time.Time{}, dismissed: map[string]bool{}}
}

// key identifies a sentence: inner whitespace collapsed, case kept, end punctuation dropped so one checked
// during a pause is not checked again once its period is typed.
// shortcut: "Do you like it" checked clean also clears "Do you like it." (should be "?"); key on the
// terminator too if missed end-punctuation fixes get reported.
func key(s string) string {
	return strings.TrimRight(strings.Join(strings.Fields(s), " "), sentence.Terminators)
}

// Locate is where s is now: still at start, or the nearest copy not far from it.
func Locate(t []uint16, start int, s string) (int, bool) {
	needle := text.ToUTF16(s)
	at := func(i int) bool {
		return i >= 0 && i+len(needle) <= len(t) && slices.Equal(t[i:i+len(needle)], needle)
	}
	if len(needle) == 0 {
		return 0, false
	}
	for d := range maxShift + 1 {
		if at(start - d) {
			return start - d, true
		}
		if at(start + d) {
			return start + d, true
		}
	}
	return 0, false
}

func (c *Checker) locate(start int, s string) (int, bool) { return Locate(c.text, start, s) }

// Stop forgets the field; the cache and the inbox stay.
func (c *Checker) Stop() { c.enter(field{}, "") }

func (c *Checker) enter(f field, appName string) {
	c.field, c.appName = f, appName
	c.text, c.candidate, c.queue = nil, nil, nil
	for _, w := range c.waiting {
		c.pushInbox(w)
	}
	c.waiting = nil
}

// ClearCache is for changed engine settings: old answers no longer hold.
func (c *Checker) ClearCache() {
	c.cache = nil
	clear(c.failed)
}

func (c *Checker) Busy() bool { return c.inflight != "" }

// Inbox is oldest first; do not modify it.
func (c *Checker) Inbox() []Found { return c.inbox }

func (c *Checker) InboxItem(id int) (Found, bool) {
	if i := c.inboxIndex(id); i >= 0 {
		return c.inbox[i], true
	}
	return Found{}, false
}

func (c *Checker) inboxIndex(id int) int {
	return slices.IndexFunc(c.inbox, func(f Found) bool { return f.ID == id })
}

// Resolve settles the shown popup or an inbox entry. written is the text put over the sentence, with Applied.
func (c *Checker) Resolve(id int, o Outcome, written string, now time.Time) {
	var f Found
	if c.showing != nil && c.showing.ID == id {
		f, c.showing = *c.showing, nil
		if o == Later {
			c.pushInbox(f)
			return
		}
	} else if i := c.inboxIndex(id); i >= 0 {
		if o == Later {
			return
		}
		f = c.inbox[i]
		c.inbox = slices.Delete(c.inbox, i, i+1)
	} else {
		return
	}
	if o == Applied {
		// The accepted text must not be sent back for another pass.
		c.remember(cached{sentence: written, at: now})
	} else {
		c.dismissed[key(f.Sentence)] = true
	}
}

func (c *Checker) pushInbox(f Found) {
	if slices.ContainsFunc(c.inbox, f.sameAs) {
		return
	}
	c.inbox = append(c.inbox, f)
	if len(c.inbox) > maxInbox {
		c.inbox = slices.Delete(c.inbox, 0, 1)
	}
}

// shortcut: keyed by sentence only, so within the TTL the same sentence in an app with another style reuses
// this answer; key by style too if per-app styles see real use.
func (c *Checker) remember(e cached) {
	e.key = key(e.sentence)
	c.cache = slices.DeleteFunc(c.cache, func(o cached) bool { return o.key == e.key })
	c.cache = append(c.cache, e)
	if len(c.cache) > maxCache {
		c.cache = slices.Delete(c.cache, 0, 1)
	}
}

func (c *Checker) expire(now time.Time) {
	c.cache = slices.DeleteFunc(c.cache, func(e cached) bool { return now.Sub(e.at) >= cacheTTL })
	c.inbox = slices.DeleteFunc(c.inbox, func(f Found) bool { return now.Sub(f.at) >= inboxTTL })
	for k, at := range c.failed {
		if now.Sub(at) >= retryAfter {
			delete(c.failed, k)
		}
	}
}

// Snapshot takes the focused field as it is now, or why it could not be read.
func (c *Checker) Snapshot(s helper.Snapshot, err error, now time.Time) Effects {
	var fx Effects
	c.expire(now)
	if err != nil || !s.Visible || s.Text == nil {
		// Focus often blips to a button or toolbar for one poll: keep the field, so it comes back intact.
		fx.logf("no field: err=%v visible=%v why=%v", err, s.Visible, s.Reason)
		return fx
	}
	if f := (field{s.PID, s.BundleID}); f != c.field {
		c.enter(f, s.AppName)
	}
	c.appName = s.AppName
	t := text.ToUTF16(*s.Text)
	c.caret = s.Caret
	changed := !slices.Equal(t, c.text)
	if changed {
		c.text, c.changedAt = t, now
		c.inbox = slices.DeleteFunc(c.inbox, func(f Found) bool {
			_, here := c.locate(f.Start, f.Sentence)
			return f.field == c.field && !here
		})
		for i, f := range c.inbox {
			if f.field == c.field {
				c.inbox[i].Start, _ = c.locate(f.Start, f.Sentence)
			}
		}
		c.hideIfMovedOn(&fx)
	}

	sent, ended := sentence.Ended(t, s.Caret)
	if p := c.candidate; p != nil && !(ended && sent.Text == p.Text) {
		c.candidate = nil
		if at, ok := c.locate(p.Start, p.Text); ok && at == p.Start {
			// Typed past it: the sentence is done, no need to wait for the text to settle.
			c.consider(*p, false, &fx)
		}
	}
	if changed && ended {
		seen := sent
		c.candidate = &seen
	}
	if s.SelLen > 0 {
		return fx
	}

	quiet := now.Sub(c.changedAt)
	if !ended && quiet >= openStable {
		sent, ended = sentence.AtCaret(t, s.Caret)
	}
	wait := stable
	if ended && endsSentence(sent.Text) {
		wait = punctStable
	}
	if quiet >= wait {
		if ended {
			c.consider(sent, true, &fx)
		} else if !slices.Equal(t, c.logged) {
			fx.logf("no sentence app=%s len=%d caret=%d", s.BundleID, len(t), s.Caret)
			c.logged = t
		}
	}
	c.nextJob(&fx)
	if quiet >= idle {
		c.showWaiting(&fx)
	}
	return fx
}

func endsSentence(s string) bool {
	return s != "" && strings.ContainsAny(s[len(s)-1:], sentence.Terminators)
}

// hideIfMovedOn: text typed after the shown sentence means the user moved on. Spaces, and finishing the
// sentence with . ? !, do not.
func (c *Checker) hideIfMovedOn(fx *Effects) {
	f := c.showing
	if f == nil || f.field != c.field {
		return
	}
	start, ok := c.locate(f.Start, f.Sentence)
	end := start + text.Len16(f.Sentence)
	if !ok || c.caret <= end || c.caret > len(c.text) {
		return
	}
	for _, u := range c.text[end:c.caret] {
		if r := rune(u); !unicode.IsSpace(r) && !strings.ContainsRune(sentence.Terminators, r) {
			fx.Hide = f.ID
			c.pushInbox(*f)
			c.showing = nil
			return
		}
	}
}

// consider takes a finished sentence: reuse its cached answer, or queue it for the engine.
func (c *Checker) consider(s sentence.Range, atCaret bool, fx *Effects) {
	k := key(s.Text)
	if c.dismissed[k] || c.inflight == k || slices.ContainsFunc(c.queue, func(q sentence.Range) bool { return key(q.Text) == k }) {
		return
	}
	if i := slices.IndexFunc(c.cache, func(e cached) bool { return e.key == k }); i >= 0 {
		// Fix offsets only hold for the exact text checked.
		if e := c.cache[i]; e.corrected != "" && e.sentence == s.Text {
			c.deliver(Found{field: c.field, AppName: c.appName, Start: s.Start, Sentence: s.Text, Corrected: e.corrected, Notes: e.notes, at: e.at}, atCaret, fx)
		}
		return
	}
	if _, bad := c.failed[k]; bad {
		return
	}
	c.queue = append(c.queue, s)
	if len(c.queue) > maxQueue {
		c.queue = c.queue[1:]
	}
}

// deliver opens a fix now if the user is still at it, else after the next typing pause. Another field's goes
// to the inbox.
func (c *Checker) deliver(f Found, now bool, fx *Effects) {
	if (c.showing != nil && f.sameAs(*c.showing)) || slices.ContainsFunc(c.waiting, f.sameAs) || slices.ContainsFunc(c.inbox, f.sameAs) {
		return
	}
	c.lastID++
	f.ID = c.lastID
	switch {
	case f.field != c.field:
		c.pushInbox(f)
	case now && c.showing == nil:
		c.show(f, fx)
	default:
		c.waiting = append(c.waiting, f)
	}
}

func (c *Checker) show(f Found, fx *Effects) {
	c.showing = &f
	shown := f
	fx.Show = &shown
}

func (c *Checker) showWaiting(fx *Effects) {
	for c.showing == nil && len(c.waiting) > 0 {
		f := c.waiting[0]
		c.waiting = c.waiting[1:]
		if at, ok := c.locate(f.Start, f.Sentence); ok {
			f.Start = at
			c.show(f, fx)
		}
	}
}

func (c *Checker) nextJob(fx *Effects) {
	for c.inflight == "" && len(c.queue) > 0 {
		s := c.queue[0]
		c.queue = c.queue[1:]
		at, ok := c.locate(s.Start, s.Text)
		if !ok {
			continue
		}
		fx.logf("check start app=%s len=%d", c.field.bundleID, s.End-s.Start)
		j := Job{Sentence: s.Text, offset: at, field: c.field, appName: c.appName}
		if cur, ok := sentence.AtCaret(c.text, c.caret); ok && cur.Start == at && cur.Text == s.Text {
			j.before = c.text
		}
		c.inflight = key(s.Text)
		fx.Check = &j
	}
}

// CheckDone takes the engine's answer to j. A failure is never cached; the sentence may be sent again later.
func (c *Checker) CheckDone(j Job, r engine.Result, err error, now time.Time) Effects {
	var fx Effects
	c.inflight = ""
	if err != nil {
		fx.logf("check error %v", err)
		if !errors.Is(err, context.Canceled) { // called off, as for a new engine, says nothing about the sentence
			c.failed[key(j.Sentence)] = now
		}
		c.nextJob(&fx)
		return fx
	}
	corrected := r.Corrected
	if !endsSentence(j.Sentence) {
		// The user is still writing it: the period the model adds is not a fix.
		corrected = strings.TrimRight(corrected, sentence.Terminators)
	}
	if corrected == j.Sentence {
		corrected = ""
	}
	here := j.field == c.field
	fx.logf("check done changed=%v stale=%v", corrected != "", !here)
	c.remember(cached{sentence: j.Sentence, corrected: corrected, notes: r.Notes, at: now})
	start, found := j.offset, true
	if here {
		start, found = c.locate(j.offset, j.Sentence)
	}
	if corrected != "" && found {
		atIt := here && j.before != nil && slices.Equal(j.before, c.text)
		c.deliver(Found{field: j.field, AppName: j.appName, Start: start, Sentence: j.Sentence, Corrected: corrected, Notes: r.Notes, at: now}, atIt, &fx)
	}
	c.nextJob(&fx)
	return fx
}
