package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCardOverlapTargetUsesRenderedBounds(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	rendered := ui.Rect{X: 30, Y: 40, W: 100, H: 80}
	d := &display{cards: map[string]*cardState{
		"target": {
			box:       layout,
			visualBox: rendered,
		},
	}}

	if got := cardOverlapTarget(d, "target", layout); got != rendered {
		t.Fatalf("cardOverlapTarget() = %#v, want rendered bounds %#v", got, rendered)
	}
}

func TestCardOverlapTargetFallsBackToCurrentBox(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	d := &display{cards: map[string]*cardState{
		"target": {box: layout},
	}}

	if got := cardOverlapTarget(d, "target", ui.Rect{}); got != layout {
		t.Fatalf("cardOverlapTarget() = %#v, want current box %#v", got, layout)
	}
}

func TestCardOverlapTargetFallsBackToLayout(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	if got := cardOverlapTarget(&display{}, "missing", layout); got != layout {
		t.Fatalf("cardOverlapTarget() = %#v, want layout bounds %#v", got, layout)
	}
}

func TestDraggedCardOverlapsAtTwentyPercent(t *testing.T) {
	st := &cardState{box: ui.Rect{X: 0, Y: 0, W: 100, H: 100}}
	target := ui.Rect{X: 80, Y: 0, W: 100, H: 100}

	if !draggedCardOverlaps(st, target) {
		t.Fatal("draggedCardOverlaps() = false, want true at exactly 20% overlap")
	}
}

func TestDraggedCardDoesNotOverlapBelowTwentyPercent(t *testing.T) {
	st := &cardState{box: ui.Rect{X: 0, Y: 0, W: 100, H: 100}}
	target := ui.Rect{X: 81, Y: 0, W: 100, H: 100}

	if draggedCardOverlaps(st, target) {
		t.Fatal("draggedCardOverlaps() = true, want false below 20% overlap")
	}
}


func TestDraggedCardOverlapHysteresisKeepsMergeTarget(t *testing.T) {
	st := &cardState{box: ui.Rect{X: 0, Y: 0, W: 100, H: 100}}
	target := ui.Rect{X: 85, Y: 0, W: 100, H: 100}

	if draggedCardOverlaps(st, target) {
		t.Fatal("draggedCardOverlaps() = true, want false below the 20% entry threshold")
	}
	if !draggedCardOverlapsAt(st, target, 0.10) {
		t.Fatal("draggedCardOverlapsAt() = false, want true above the 10% merge-retention threshold")
	}
}

func TestDraggedCardDoesNotOverlapWhenBoundsAreSeparate(t *testing.T) {
	st := &cardState{box: ui.Rect{X: 0, Y: 0, W: 100, H: 100}}
	target := ui.Rect{X: 101, Y: 0, W: 100, H: 100}

	if draggedCardOverlaps(st, target) {
		t.Fatal("draggedCardOverlaps() = true, want false for separate bounds")
	}
}

func TestMergeReflowTargetIndexUsesPostMergeCardOrder(t *testing.T) {
	// Original card 6 was merged into card 2. The surviving order is now
	// 1, 2, 3, 4, 5, 7, 8, 9. Cards 7–9 must resolve to slots 5–7.
	sets := []*set{
		{key: "1"},
		{key: "2"},
		{key: "3"},
		{key: "4"},
		{key: "5"},
		{key: "7"},
		{key: "8"},
		{key: "9"},
	}
	for _, tc := range []struct {
		key  string
		want int
	}{
		{key: "1", want: 0},
		{key: "2", want: 1},
		{key: "3", want: 2},
		{key: "4", want: 3},
		{key: "5", want: 4},
		{key: "7", want: 5},
		{key: "8", want: 6},
		{key: "9", want: 7},
	} {
		if got := mergeReflowTargetIndex(sets, tc.key); got != tc.want {
			t.Errorf("mergeReflowTargetIndex(sets, %q) = %d, want %d", tc.key, got, tc.want)
		}
	}
}
