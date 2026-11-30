package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

// The hot corner is the bottom-left corner of its own display, a taskbar's
// height tall and as wide as the settings say, at the display's scale.
func TestHotCorner(t *testing.T) {
	second := winapi.Rect{Left: 1920, Top: 0, Right: 1920 + 2560, Bottom: 1440}
	if r := cornerRect(second, 1.5, 96); r != (winapi.Rect{Left: 1920, Top: 1440 - 72, Right: 1920 + 144, Bottom: 1440}) {
		t.Fatalf("the corner at 150%% is %+v", r)
	}
	if r := cornerRect(second, 1, fallbackCornerHeight); r.W() != fallbackCornerHeight || r.H() != fallbackCornerHeight {
		t.Fatalf("the corner at 100%% is %+v", r)
	}
}

// A wider corner button reaches farther to the right, and its mark shows in
// full along its whole width.
func TestCornerWidth(t *testing.T) {
	first := winapi.Rect{Right: 1920, Bottom: 1080}
	at := func(width float64) float32 { return cornerNearness(first, 1, width, winapi.Point{X: 100, Y: 1079}) }
	if k := at(48); k != 0 {
		t.Fatalf("beyond a narrow corner the mark shows %v", k)
	}
	if k := at(200); k != 1 {
		t.Fatalf("over a wide corner the mark shows %v", k)
	}
}

// The mark shows in full in the corner, comes in as the pointer nears it
// on its own display, and shows nothing from afar or from the display
// beside it.
func TestCornerComesInAsPointerNears(t *testing.T) {
	second := winapi.Rect{Left: 1920, Top: 0, Right: 1920 + 2560, Bottom: 1440}
	near := func(x, y int32) float32 { return cornerNearness(second, 1.5, fallbackCornerHeight, winapi.Point{X: x, Y: y}) }
	if k := near(1920, 1439); k != 1 {
		t.Fatalf("in the corner the mark shows %v", k)
	}
	if k := near(1920+71, 1440-72); k != 1 {
		t.Fatalf("at the corner's inner edge the mark shows %v", k)
	}
	if k := near(1919, 1439); k != 0 {
		t.Fatalf("from the display to the left the mark shows %v", k)
	}
	if k := near(1920+72+cornerReach*1.5, 1439); k != 0 {
		t.Fatalf("from %v DIPs away the mark shows %v", cornerReach, k)
	}
	last := float32(1)
	for x := int32(1920 + 72); x < 1920+72+cornerReach*2; x += 6 {
		k := near(x, 1439)
		if k > last {
			t.Fatalf("the mark shows more, %v, farther away at %v", k, x)
		}
		last = k
	}
	if k := near(1920+72+15, 1440-72-15); k <= 0 || k >= 1 {
		t.Fatalf("on the way in, above and to the right, the mark shows %v", k)
	}
}

// The accent is the blue of the overview's ring unless the settings pick a
// color, and outlines nothing once the user turns it off.
func TestAccent(t *testing.T) {
	a := &App{settings: settings.Default()}
	if c, on := a.accent(); !on || c != ringColor {
		t.Fatalf("the default accent is %v, outlined %v", c, on)
	}
	a.settings.Accent = "#30D158"
	if c, on := a.accent(); !on || c != ui.RGB(48, 209, 88) {
		t.Fatalf("the green accent is %v, outlined %v", c, on)
	}
	a.settings.Accent = settings.AccentNone
	if _, on := a.accent(); on {
		t.Fatal("no accent still outlines the buttons")
	}
}

// A click in the corner opens the overview of its display; one while the
// overview shows asks for no other.
func TestCornerClickOpensOverview(t *testing.T) {
	var got []action
	a := &App{settings: settings.Default(), media: newMedia(), ready: true}
	d := &display{}
	a.act = func(act action, at *display, _ *set) {
		if at != d {
			t.Errorf("asked for display %p, not %p", at, d)
		}
		got = append(got, act)
	}
	h := &cornerHint{a: a, d: d, visible: true, near: 1}
	tt := ui.NewTester(h.view, fallbackCornerHeight, fallbackCornerHeight)
	tt.Frame()
	tt.Move(24, 24)
	tt.Frame()
	tt.ClickAt(24, 24)
	tt.Frame()
	if len(got) != 1 || got[0] != actOverview {
		t.Fatalf("requests %v", got)
	}
	d.ov = &overview{phase: ovOpen}
	tt.ClickAt(24, 24)
	tt.Frame()
	if len(got) != 1 {
		t.Fatalf("a click while the overview shows asked for %v", got)
	}
}

// One overview per display: anyOverview finds the one that shows, and
// overviewWindow tells their windows from others', which the ones a flyout
// is dismissed by are.
func TestOverviewWindows(t *testing.T) {
	one := &overview{phase: ovOpen, hwnd: 0x11}
	hidden := &overview{phase: ovHidden, hwnd: 0x22}
	a := &App{displays: []*display{{ov: one}, {ov: hidden}, {}}}
	if !a.anyOverview() {
		t.Fatal("an overview shows and anyOverview says none does")
	}
	if !a.overviewWindow(0x11) {
		t.Fatal("the window of the overview showing is not recognized")
	}
	if !a.overviewWindow(0x22) {
		t.Fatal("the window of an overview made but hidden is not recognized")
	}
	if a.overviewWindow(0) || a.overviewWindow(0x33) {
		t.Fatal("a window that is no overview's is taken for one")
	}
	one.phase = ovHidden
	if a.anyOverview() {
		t.Fatal("no overview shows and anyOverview says one does")
	}
}

// The button uses the measured taskbar thickness and stays outside the
// taskbar and sidebar hit areas.
func TestTaskbarAwareCornerBounds(t *testing.T) {
	monitor := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	cases := []struct {
		name string
		taskbar winapi.Rect
		edge winapi.TaskbarEdge
		want winapi.Rect
	}{
		{"bottom", winapi.Rect{0, 1020, 1920, 1080}, winapi.TaskbarEdgeBottom, winapi.Rect{0, 960, 48, 1020}},
		{"top", winapi.Rect{0, 0, 1920, 60}, winapi.TaskbarEdgeTop, winapi.Rect{0, 60, 48, 120}},
		{"left", winapi.Rect{0, 0, 60, 1080}, winapi.TaskbarEdgeLeft, winapi.Rect{60, 1020, 108, 1080}},
		{"right", winapi.Rect{1860, 0, 1920, 1080}, winapi.TaskbarEdgeRight, winapi.Rect{1812, 1020, 1860, 1080}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := taskbarCornerRect(monitor, c.taskbar, c.edge, true, 1, 48)
			if r != c.want {
				t.Fatalf("corner=%+v, want %+v", r, c.want)
			}
			if r.Intersects(c.taskbar) {
				t.Fatalf("corner %+v overlaps taskbar %+v", r, c.taskbar)
			}
		})
	}

	a := &App{settings: settings.Default()}
	d := &display{mon: winapi.Monitor{Monitor: monitor, DPI: 96}, taskbar: cases[0].taskbar, taskbarEdge: cases[0].edge, taskbarFound: true}
	s := &strip{a: a, d: d, visible: true, rect: winapi.Rect{Left: 0, Top: 0, Right: 300, Bottom: 1020}}
	d.strip = s
	r := a.cornerBounds(d)
	if r.Left != 300 || r.Intersects(s.rect) || r.Intersects(d.taskbar) {
		t.Fatalf("corner hit area %+v overlaps strip or taskbar", r)
	}
}

func TestTaskbarAwareCornerHitArea(t *testing.T) {
	monitor := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	taskbar := winapi.Rect{Left: 0, Top: 1020, Right: 1920, Bottom: 1080}
	r := taskbarCornerRect(monitor, taskbar, winapi.TaskbarEdgeBottom, true, 1, 48)
	near := func(x, y int32) float32 { return boundsNearness(monitor, r, 1, winapi.Point{X: x, Y: y}) }
	if near(1, 1019) != 1 {
		t.Fatalf("pointer on the outside taskbar-adjacent button should hit: %+v", r)
	}
	if near(1, 1020) != 0 {
		t.Fatalf("pointer inside taskbar should not hit the button: %+v", r)
	}
}

// The mark of a joined button is centered on it, but never across the
// seam between its two windows.
func TestJointGlyph(t *testing.T) {
	for _, c := range []struct{ top, below float32 }{{38, 48}, {12, 48}, {80, 48}, {38, 30}, {48, 48}} {
		const gh = 14
		y := jointGlyph(c.top, c.below, gh)
		if y < c.top && y+gh > c.top {
			t.Fatalf("%v over %v: the mark at %v crosses the seam", c.top, c.below, y)
		}
		if y < 0 || y+gh > c.top+c.below {
			t.Fatalf("%v over %v: the mark at %v is out of the button", c.top, c.below, y)
		}
		if mid := (c.top + c.below) / 2; y+gh/2 < mid-gh || y+gh/2 > mid+gh {
			t.Fatalf("%v over %v: the mark at %v is far from the middle %v", c.top, c.below, y, mid)
		}
	}
}

// A corner button on its own centers the mark, which the joined button
// sizes for both its halves.
func TestJointGlyphBoxAlone(t *testing.T) {
	g, gh, y := jointGlyphBox(0, 48, 120)
	if gh != g*glyphAspect || y != (48-gh)/2 {
		t.Fatalf("alone, the mark is %v by %v at %v", g, gh, y)
	}
	if g2, _, _ := jointGlyphBox(38, 48, 120); g2 < g {
		t.Fatalf("joined, the mark is smaller (%v) than alone (%v)", g2, g)
	}
}
