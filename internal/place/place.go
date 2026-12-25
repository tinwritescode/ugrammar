// Package place decides where popovers and the menu-bar panel go. Pure: anchors, sizes and screens in,
// positions out. All values are logical points from the top left of the main display, the space that
// Accessibility bounds and window positions share.
package place

import (
	"math"
	"slices"
)

type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type Point struct{ X, Y float64 }

type Size struct{ W, H float64 }

// inset keeps windows this far from the edges of a display.
const inset = 8

// fitX is the left edge that keeps a w-wide window inside r.
func (r Rect) fitX(x, w float64) float64 { return min(max(x, r.X+inset), r.X+r.W-w-inset) }

func (r Rect) fitY(y, h float64) float64 { return min(max(y, r.Y+inset), r.Y+r.H-h-inset) }

func (r Rect) Contains(p Point) bool { return r.distance2(p) == 0 }

func (r Rect) distance2(p Point) float64 {
	dx := max(r.X-p.X, p.X-(r.X+r.W), 0)
	dy := max(r.Y-p.Y, p.Y-(r.Y+r.H), 0)
	return dx*dx + dy*dy
}

type Screen struct {
	Bounds Rect
	Work   Rect // without the menu bar and Dock
}

var fallback = Rect{W: 1440, H: 900}

// screenNear is the display containing p, else the closest one.
func screenNear(screens []Screen, p Point) Screen {
	if len(screens) == 0 {
		return Screen{fallback, fallback}
	}
	return slices.MinFunc(screens, func(a, b Screen) int {
		if a.Bounds.distance2(p) <= b.Bounds.distance2(p) {
			return -1
		}
		return 1
	})
}

// Anchor is what a popover points at. The zero value means "not known"; see Known.
type Anchor struct {
	kind anchorKind
	x, y float64
	// Bottom edge when a text popover is placed above. Its y is the top edge when placed below.
	altY  float64
	above bool // try above first
}

type anchorKind int

const (
	nowhere anchorKind = iota
	// Centered on x, below y or above altY.
	byText
	// x, y is the popover's top-right corner, for text without usable bounds.
	corner
)

func (a Anchor) Known() bool { return a.kind != nowhere }

func BelowRect(r Rect) Anchor {
	return Anchor{kind: byText, x: r.X + r.W/2, y: r.Y + r.H + 6, altY: r.Y - 6}
}

func BelowMouse(p Point) Anchor {
	return Anchor{kind: byText, x: p.X, y: p.Y + 20, altY: p.Y - 36}
}

// Popover puts it on the anchor's preferred side if it fits, else the other, always inside the display.
func Popover(a Anchor, size Size, screens []Screen) Rect {
	w, h := size.W, size.H
	var x, y float64
	if a.kind == corner {
		area := screenNear(screens, Point{a.x - 1, a.y}).Work
		x, y = area.fitX(a.x-w, w), area.fitY(a.y, h)
	} else {
		area := screenNear(screens, Point{a.x, a.y}).Work
		fitsBelow := a.y+h <= area.Y+area.H-inset
		top := a.y
		if (a.above && a.altY-h >= area.Y+inset) || !fitsBelow {
			top = a.altY - h
		}
		x, y = area.fitX(a.x-w/2, w), area.fitY(top, h)
	}
	return Rect{x, y, w, h}
}

// PopoverW is the popover's full width.
const PopoverW = 460

// fieldMaxH: taller than this is a text area, not a one-line field.
const fieldMaxH = 80

// Sentence is what is known on screen about a sentence auto-check fixed; the zero value when its app is no
// longer in front.
type Sentence struct {
	Field, Window *Rect
	// Bounds of its first and last character.
	First, Last *Rect
}

// BySentence anchors a popover under a one-line field; else above the sentence's first line (or a line
// below its last); with no bounds, or the sentence scrolled away, at the window's top-right corner, else the
// screen's. The string names the choice, for the log.
func BySentence(s Sentence, screens []Screen, mouse Point) (Anchor, string) {
	if f := s.Field; f != nil && f.H > 0 && f.H <= fieldMaxH {
		return Anchor{kind: byText, x: f.X + PopoverW/2, y: f.Y + f.H + 6, altY: f.Y - 6}, "field"
	}
	shown := func(r Rect) bool {
		if w := s.Window; w != nil {
			return r.Y >= w.Y && r.Y+r.H <= w.Y+w.H
		}
		p := Point{r.X, r.Y}
		return screenNear(screens, p).Bounds.Contains(p)
	}
	if a, z := s.First, s.Last; a != nil && z != nil && shown(*a) && shown(*z) {
		return Anchor{kind: byText, x: a.X + PopoverW/2 - 16, y: z.Y + 2*z.H + 6, altY: a.Y - 6, above: true}, "text"
	}
	if w := s.Window; w != nil {
		return Anchor{kind: corner, x: w.X + w.W - 12, y: w.Y + 40}, "window"
	}
	area := screenNear(screens, mouse).Work
	return Anchor{kind: corner, x: area.X + area.W - 12, y: area.Y + 12}, "screen"
}

const (
	TrayW    = 344
	trayMaxH = 600
)

// Tray is the panel's top left: centered under the menu-bar icon, kept on its display.
func Tray(icon Rect, screens []Screen) Point {
	area := screenNear(screens, Point{icon.X, icon.Y}).Work
	return Point{area.fitX(icon.X+icon.W/2-TrayW/2, TrayW), area.Y + 6}
}

// TrayHeight is the page's height, capped by the display under the icon; taller content scrolls inside.
func TrayHeight(h float64, icon Rect, screens []Screen) float64 {
	return min(math.Ceil(h), trayMaxH, screenNear(screens, Point{icon.X, icon.Y}).Work.H-12)
}
