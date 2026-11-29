package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func TestCardThumbnailBoundsIncludesBothCardTransforms(t *testing.T) {
	card := ui.Rect{X: 100, Y: 200, W: 200, H: 100}
	window := ui.Rect{X: 20, Y: 10, W: 80, H: 40}
	got := cardThumbnailBounds(card, window, 0, 0.5, 5, 1.1, 7, -3, 1.2)
	want := struct{ left, top, right, bottom int32 }{113, 188, 219, 241}
	if got.Left != want.left || got.Top != want.top || got.Right != want.right || got.Bottom != want.bottom {
		t.Fatalf("cardThumbnailBounds = %+v, want %+v", got, want)
	}
}

func TestCardThumbnailBoundsRightEdgePivot(t *testing.T) {
	card := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	window := ui.Rect{X: 60, Y: 5, W: 30, H: 20}
	got := cardThumbnailBounds(card, window, 1, 0.5, 0, 1, 0, 0, 1)
	if got.Left != 70 || got.Top != 25 || got.Right != 100 || got.Bottom != 45 {
		t.Fatalf("right-edge pivot moved an unscaled flat window: %+v", got)
	}
}

func TestCardThumbnailRegistrationOrderTracksFrontToBackWindows(t *testing.T) {
	got := cardThumbnailRegistrationOrder([]winapi.HWND{11, 22, 33})
	want := []winapi.HWND{33, 22, 11}
	if len(got) != len(want) {
		t.Fatalf("registration order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registration order = %v, want %v", got, want)
		}
	}
}

func TestCardThumbnailRegistrationOrderSkipsZeroAndDuplicates(t *testing.T) {
	got := cardThumbnailRegistrationOrder([]winapi.HWND{11, 22, 11, 0, 33})
	want := []winapi.HWND{33, 11, 22}
	if len(got) != len(want) {
		t.Fatalf("registration order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registration order = %v, want %v", got, want)
		}
	}
}
