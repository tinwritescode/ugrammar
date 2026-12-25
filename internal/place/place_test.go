package place

import "testing"

// 1440×900 with a 25pt menu bar, and a second display to its right.
var screens = []Screen{
	{Rect{0, 0, 1440, 900}, Rect{0, 25, 1440, 875}},
	{Rect{1440, 0, 1920, 1080}, Rect{1440, 25, 1920, 1055}},
}

func TestDistance(t *testing.T) {
	r := Rect{0, 0, 100, 50}
	for p, want := range map[Point]float64{{10, 10}: 0, {103, 54}: 25, {-2, 10}: 4} {
		if got := r.distance2(p); got != want {
			t.Errorf("%v: %v", p, got)
		}
	}
}

func TestNearestScreenOrFallback(t *testing.T) {
	if screenNear(screens, Point{2000, 10}) != screens[1] || screenNear(screens, Point{-50, 10}) != screens[0] {
		t.Error("wrong screen")
	}
	if screenNear(nil, Point{}).Bounds != fallback {
		t.Error("no fallback")
	}
}

func TestPopover(t *testing.T) {
	for name, c := range map[string]struct {
		a    Anchor
		w    float64
		want Rect
	}{
		"below":           {Anchor{kind: byText, x: 500, y: 300, altY: 280}, 200, Rect{400, 300, 200, 100}},
		"flips above":     {Anchor{kind: byText, x: 500, y: 850, altY: 830}, 200, Rect{400, 730, 200, 100}},
		"prefers above":   {Anchor{kind: byText, x: 500, y: 300, altY: 280, above: true}, 200, Rect{400, 180, 200, 100}},
		"no room above":   {Anchor{kind: byText, x: 500, y: 300, altY: 60, above: true}, 200, Rect{400, 300, 200, 100}},
		"clamped":         {Anchor{kind: byText, x: 1430, y: 300, altY: 280}, 200, Rect{1440 - 200 - inset, 300, 200, 100}},
		"corner, display": {Anchor{kind: corner, x: 3348, y: 37}, 460, Rect{3348 - 460, 37, 460, 100}},
	} {
		if got := Popover(c.a, Size{c.w, 100}, screens); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestBySentenceFallsBackFieldTextWindowScreen(t *testing.T) {
	win := &Rect{100, 100, 800, 600}
	first := &Rect{200, 300, 8, 16}
	for want, c := range map[string]struct {
		s Sentence
		a Anchor
	}{
		"field":  {Sentence{Field: &Rect{10, 50, 300, 24}, Window: win, First: first, Last: first}, Anchor{kind: byText, x: 240, y: 80, altY: 44}},
		"text":   {Sentence{Field: &Rect{10, 50, 300, 400}, Window: win, First: first, Last: &Rect{400, 320, 8, 16}}, Anchor{kind: byText, x: 200 + PopoverW/2 - 16, y: 358, altY: 294, above: true}},
		"window": {Sentence{Window: win, First: first, Last: &Rect{400, 900, 8, 16}}, Anchor{kind: corner, x: 888, y: 140}},
		"screen": {Sentence{}, Anchor{kind: corner, x: 3348, y: 37}},
	} {
		if a, why := BySentence(c.s, screens, Point{2000, 10}); why != want || a != c.a {
			t.Errorf("%s: %s %+v", want, why, a)
		}
	}
}

func TestTray(t *testing.T) {
	icon := Rect{1300, 0, 30, 24}
	if got := Tray(icon, screens); got != (Point{1440 - TrayW - inset, 31}) {
		t.Error(got)
	}
	if a, b := TrayHeight(450.3, icon, screens), TrayHeight(5000, icon, screens); a != 451 || b != trayMaxH {
		t.Error(a, b)
	}
}
