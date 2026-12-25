package popover

import (
	"testing"

	"github.com/tinwritescode/ugrammar/internal/ipc"
	"github.com/tinwritescode/ugrammar/internal/place"
)

var (
	message = ipc.PopoverPayload{Kind: ipc.Message, Message: "hi"}
	fix     = ipc.DiffPayload("I has a apple.", "I have an apple.", "", nil)
	at      = place.BelowMouse(place.Point{X: 700, Y: 300})
)

func got(t *testing.T, c <-chan Answer) Answer {
	t.Helper()
	select {
	case a := <-c:
		return a
	default:
		t.Fatal("no answer")
		return Answer{}
	}
}

func TestReplacingAnswersLater(t *testing.T) {
	var s Session
	old, answer, closed := s.Open(message, at)
	closed.Answer(ipc.Dismiss) // nothing was open: no one to answer
	now, _, closed := s.Open(message, at)
	closed.Answer(ipc.Later)
	if a := got(t, answer); a.Choice != ipc.Later {
		t.Error(a)
	}
	if s.IsCurrent(old) || !s.IsCurrent(now) {
		t.Error("the replaced ticket is still current")
	}
	s.Close().Answer(ipc.Dismiss)
	if s.IsCurrent(now) || s.Showing() != nil {
		t.Error("still showing after a close")
	}
}

func TestAcceptWritesOnlyTheFixesLeftOn(t *testing.T) {
	for _, c := range []struct {
		skipped []int
		want    Answer
	}{
		{nil, Answer{ipc.Accept, "I have an apple."}},
		{[]int{1}, Answer{ipc.Accept, "I have a apple."}},
		{[]int{0, 1}, Answer{ipc.Dismiss, ""}},
	} {
		var s Session
		s.Open(fix, at)
		s.SetSkipped([]int{0}) // must not carry over to the next popover
		_, answer, _ := s.Open(fix, at)
		if c.skipped != nil {
			s.SetSkipped(c.skipped)
		}
		s.Close().Answer(ipc.Accept)
		if a := got(t, answer); a != c.want {
			t.Errorf("skipping %v: %+v", c.skipped, a)
		}
	}
}

func TestAutoFixesWaitForAFreePopover(t *testing.T) {
	var s Session
	if !s.ClaimAuto(1) || s.ClaimAuto(2) || s.ReleaseAuto(2) || !s.HoldsAuto(1) || !s.ReleaseAuto(1) || s.HoldsAuto(1) {
		t.Error("claims do not hold")
	}
	s.Open(message, at)
	if s.ClaimAuto(3) {
		t.Error("claimed while a message is showing")
	}
}

func TestSizeAndHover(t *testing.T) {
	screens := []place.Screen{{Bounds: place.Rect{W: 1440, H: 900}, Work: place.Rect{W: 1440, H: 900}}}
	var s Session
	s.Open(message, at)
	if r := s.Place(screens); r.W != place.PopoverW || r.H != FirstH {
		t.Errorf("first size %+v", r)
	}
	if s.Resize(0, 0) || !s.Resize(900.2, 120.4) {
		t.Error("resize")
	}
	r := s.Place(screens)
	if r.W != 121 || r.H != maxH {
		t.Errorf("capped size %+v", r)
	}
	if !s.Hovered(place.Point{X: r.X + 1, Y: r.Y + 1}) || s.Hovered(place.Point{X: r.X - 9, Y: r.Y}) {
		t.Error("hover")
	}
	s.Open(message, at)
	if r := s.Place(screens); r.W != place.PopoverW || r.H != maxH {
		t.Errorf("a new popover measures at full width and the last height, got %+v", r)
	}
	s.Close()
	if s.Hovered(place.Point{X: r.X + 1, Y: r.Y + 1}) {
		t.Error("hovered while closed")
	}
}
