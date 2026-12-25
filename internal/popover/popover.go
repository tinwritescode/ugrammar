// Package popover is the state of the one popover: what it shows, who waits on its answer, which auto-check
// fix holds it, and where it sits. The app does the window, shortcut and timer work around it.
package popover

import (
	"math"

	"github.com/tinwritescode/ugrammar/internal/diff"
	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
)

const (
	maxH = 600
	// FirstH is the height to measure the first popover at, before the page reports its own.
	FirstH = 200
)

// Ticket names one showing of the popover; stale once it closes or another opens.
type Ticket int

// Answer is what a popover's waiter gets back.
type Answer struct {
	Choice ipc.Choice
	// With Accept: the text to write, which is the original with the fixes the user left on.
	Text string
}

// Closed is what a close left to do: answer whoever waited.
type Closed struct {
	waiter   chan<- Answer
	accepted string // "" when no fix is left on
}

// Answer passes the user's choice on. Accepting with no fix left on is a dismissal.
func (c Closed) Answer(choice ipc.Choice) {
	if c.waiter == nil {
		return
	}
	a := Answer{Choice: choice}
	if choice == ipc.Accept {
		if a.Text = c.accepted; a.Text == "" {
			a.Choice = ipc.Dismiss
		}
	}
	c.waiter <- a // buffered, and sent to once
}

// Session is not safe for concurrent use. The zero value is a closed popover.
type Session struct {
	ticket  Ticket
	showing *ipc.PopoverPayload
	waiter  chan Answer
	// Fixes of the showing diff the user turned off, numbered as diff.Apply counts them.
	skipped map[int]bool
	// Id of the auto-check fix that holds the popover, from the claim until its answer is handled; 0 for none.
	auto   int
	anchor place.Anchor
	size   place.Size
	rect   place.Rect // where it was last placed
}

func (s *Session) Close() Closed {
	c := Closed{waiter: s.waiter}
	if p := s.showing; p != nil && p.Ops != nil {
		if text := diff.Apply(p.Ops, s.skipped); text != p.Original {
			c.accepted = text
		}
	}
	s.ticket++
	s.showing, s.waiter, s.skipped, s.rect = nil, nil, nil, place.Rect{}
	return c
}

// Open replaces whatever is showing. It measures at full width until the page says otherwise. answer gets one
// value: the user's choice, or Later when it is replaced or closed for them.
func (s *Session) Open(p ipc.PopoverPayload, a place.Anchor) (t Ticket, answer <-chan Answer, closed Closed) {
	closed = s.Close()
	s.showing, s.anchor, s.waiter = &p, a, make(chan Answer, 1)
	if s.size.H == 0 {
		s.size.H = FirstH
	}
	s.size.W = place.PopoverW
	return s.ticket, s.waiter, closed
}

func (s *Session) IsCurrent(t Ticket) bool { return s.showing != nil && s.ticket == t }

// Showing is the payload on screen, nil when closed.
func (s *Session) Showing() *ipc.PopoverPayload { return s.showing }

// SetSkipped takes the whole list of fixes turned off; the page sends it on every toggle.
func (s *Session) SetSkipped(fixes []int) {
	s.skipped = map[int]bool{}
	for _, i := range fixes {
		s.skipped[i] = true
	}
}

// ClaimAuto reserves the popover for an auto-check fix: only when nothing is showing and no other fix holds it.
func (s *Session) ClaimAuto(id int) bool {
	if s.showing != nil || s.auto != 0 {
		return false
	}
	s.auto = id
	return true
}

func (s *Session) HoldsAuto(id int) bool { return s.auto == id }

// ReleaseAuto reports whether id held it.
func (s *Session) ReleaseAuto(id int) bool {
	if s.auto != id {
		return false
	}
	s.auto = 0
	return true
}

// Resize takes the size the page asks for, capped; w is 0 for full width. False for a height that makes no sense.
func (s *Session) Resize(h, w float64) bool {
	if !(h > 0) {
		return false
	}
	if w <= 0 {
		w = place.PopoverW
	}
	s.size = place.Size{W: min(math.Ceil(w), place.PopoverW), H: min(math.Ceil(h), maxH)}
	return true
}

// Place works out where it goes, for its current size.
func (s *Session) Place(screens []place.Screen) place.Rect {
	s.rect = place.Popover(s.anchor, s.size, screens)
	return s.rect
}

// Hovered is whether the mouse is over it.
func (s *Session) Hovered(mouse place.Point) bool { return s.showing != nil && s.rect.Contains(mouse) }
