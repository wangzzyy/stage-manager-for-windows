//go:build windows

package parking

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestSnappedOuterForVisibleFrameUsesCapturedInsets(t *testing.T) {
	insets := winapi.Rect{Left: 8, Top: 0, Right: -8, Bottom: -8}
	cases := []struct {
		name string
		target, want winapi.Rect
	}{
		{"left-half", winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1080}, winapi.Rect{Left: -8, Top: 0, Right: 968, Bottom: 1088}},
		{"right-half", winapi.Rect{Left: 960, Top: 0, Right: 1920, Bottom: 1080}, winapi.Rect{Left: 952, Top: 0, Right: 1928, Bottom: 1088}},
		{"top-right-quarter", winapi.Rect{Left: 960, Top: 0, Right: 1920, Bottom: 540}, winapi.Rect{Left: 952, Top: 0, Right: 1928, Bottom: 548}},
		{"bottom-right-quarter", winapi.Rect{Left: 960, Top: 540, Right: 1920, Bottom: 1080}, winapi.Rect{Left: 952, Top: 540, Right: 1928, Bottom: 1088}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := snappedOuterForVisibleFrame(tc.target, insets); got != tc.want {
				t.Fatalf("snappedOuterForVisibleFrame() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestScaleFrameInsetsForDisplay(t *testing.T) {
	insets := winapi.Rect{Left: 8, Top: 0, Right: -8, Bottom: -8}
	from := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	to := winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 540}
	want := winapi.Rect{Left: 4, Top: 0, Right: -4, Bottom: -4}
	if got := scaleFrameInsets(insets, from, to); got != want {
		t.Fatalf("scaleFrameInsets() = %+v, want %+v", got, want)
	}
}

func TestEdgeSpotLeavesTwoPixelsVisible(t *testing.T) {
	display := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	home := winapi.Rect{Left: 300, Top: 120, Right: 1300, Bottom: 820}

	tests := []struct {
		name  string
		right bool
		want  int32
	}{
		{name: "left edge", right: false, want: display.Left - home.W() + 2},
		{name: "right edge", right: true, want: display.Right - 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spot := edgeSpot(home, display, tt.right)
			if spot.X != tt.want {
				t.Fatalf("edgeSpot X = %d, want %d", spot.X, tt.want)
			}
			if spot.Y != home.Top {
				t.Fatalf("edgeSpot Y = %d, want original top %d", spot.Y, home.Top)
			}
			parked := winapi.Rect{
				Left: spot.X, Top: spot.Y,
				Right: spot.X + home.W(), Bottom: spot.Y + home.H(),
			}
			visible := min(parked.Right, display.Right) - max(parked.Left, display.Left)
			if visible != 2 {
				t.Fatalf("visible width = %d, want exactly 2 pixels (parked=%+v)", visible, parked)
			}
		})
	}
}

func TestEdgeSpotForUsesLiveWidthWithCachedVerticalRank(t *testing.T) {
	display := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	// The cached slot represents a restored 1286px-wide window.
	// During a native drag the same HWND becomes 1938px wide.
	home := winapi.Rect{Left: -8, Top: 292, Right: 1930, Bottom: 1390}
	h := winapi.HWND(1)
	s := &Service{
		edgeLayout: map[winapi.HWND]edgeSlot{
			h: {
				home: winapi.Rect{Left: 282, Top: 144, Right: 1568, Bottom: 940},
				spot: winapi.Point{X: -1284, Y: 5},
				group: edgeGroupKey{display: display, right: false},
			},
		},
	}

	spot := s.edgeSpotFor(h, home, display, false)
	if spot.X != -1936 {
		t.Fatalf("edgeSpotFor X = %d, want -1936 for live width %d", spot.X, home.W())
	}
	if spot.Y != 5 {
		t.Fatalf("edgeSpotFor Y = %d, want cached vertical rank 5", spot.Y)
	}
}


func TestEdgeSpotForKeepsCachedXWhenLiveWindowShrinks(t *testing.T) {
	display := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	// Snap Assist changes this HWND from its original 1317px home width to
	// a 976px half-screen cell. The cached layout may already have been
	// rebuilt from that transient cell, but the escaped record still owns
	// the pre-Snap Assist home and parking position.
	home := winapi.Rect{Left: -8, Top: 15, Right: 968, Bottom: 1103}
	previousHome := winapi.Rect{Left: 439, Top: 68, Right: 1756, Bottom: 851}
	h := winapi.HWND(2)
	want := winapi.Point{X: -1315, Y: 15}
	s := &Service{
		edgeLayout: map[winapi.HWND]edgeSlot{
			h: {
				home:  home, // layout refreshed from the transient snapped size
				spot:  winapi.Point{X: -974, Y: 15},
				// The cached slot can also belong to a stale display group.
				group: edgeGroupKey{display: winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080}, right: false},
			},
		},
		escaped: map[winapi.HWND]parked{
			h: {Home: previousHome, Spot: want},
		},
	}

	spot := s.edgeSpotFor(h, home, display, false)
	if spot != want {
		t.Fatalf("edgeSpotFor = %+v, want pre-escape edge %+v", spot, want)
	}
	if right := spot.X + home.W(); right >= display.Left {
		t.Fatalf("narrowed window still intersects the display: right edge = %d", right)
	}
}


// The edge layout keeps the parked stack on the configured side while
// preserving independent vertical slots for differently sized snapped HWNDs.
func TestLayoutEdgeWindowsUsesRightEdgeForWholeStack(t *testing.T) {
	display := winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080}
	windows := []EdgeWindow{
		{Handle: 11, Home: winapi.Rect{Left: 2200, Top: 80, Right: 3160, Bottom: 1040}, Display: display, Right: true},
		{Handle: 12, Home: winapi.Rect{Left: 2880, Top: 540, Right: 3360, Bottom: 1040}, Display: display, Right: true},
		{Handle: 13, Home: winapi.Rect{Left: 1920, Top: 0, Right: 2880, Bottom: 540}, Display: display, Right: true},
	}
	slots := layoutEdgeWindows(windows)
	if len(slots) != len(windows) {
		t.Fatalf("layout produced %d slots, want %d", len(slots), len(windows))
	}
	ys := map[int32]bool{}
	for _, w := range windows {
		slot := slots[w.Handle]
		if slot.spot.X != display.Right-2 {
			t.Errorf("HWND %x right-edge X = %d, want %d", w.Handle, slot.spot.X, display.Right-2)
		}
		if ys[slot.spot.Y] {
			t.Errorf("HWND %x shares vertical edge slot Y=%d", w.Handle, slot.spot.Y)
		}
		ys[slot.spot.Y] = true
	}
}

func TestScaleRestoreFrameInsetsUsesDPINotRightSidebarWorkWidth(t *testing.T) {
	insets := winapi.Rect{Left: 8, Top: 0, Right: -8, Bottom: -8}
	state := RestoreState{FrameInsets: insets, Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040}, DPI: 144}
	target := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1640, Bottom: 1040},
		DPI: 144,
	}
	if got := scaleRestoreFrameInsets(state, target, state.Work, target.Work); got != insets {
		t.Fatalf("same-DPI insets changed with right sidebar: got %+v want %+v", got, insets)
	}
	target.DPI = 192
	want := winapi.Rect{Left: 11, Top: 0, Right: -11, Bottom: -11}
	if got := scaleRestoreFrameInsets(state, target, state.Work, target.Work); got != want {
		t.Fatalf("DPI-scaled insets = %+v, want %+v", got, want)
	}
	state.DPI = 0
	want = winapi.Rect{Left: 6, Top: 0, Right: -6, Bottom: -6}
	if got := scaleRestoreFrameInsets(state, target, state.Work, target.Work); got != want {
		t.Fatalf("legacy inset fallback = %+v, want %+v", got, want)
	}
}
