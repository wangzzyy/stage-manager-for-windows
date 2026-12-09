//go:build windows

package parking

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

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
