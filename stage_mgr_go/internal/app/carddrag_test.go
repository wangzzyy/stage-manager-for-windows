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

func TestMergeReflowTargetIndexClosesSourceSlotForLaterCards(t *testing.T) {
	// Dragging original card 6 (index 5) into card 2 leaves cards 1–5
	// in their original slots after merge, while original cards 7–9
	// move up to fill the source's old slot.
	for _, tc := range []struct {
		cardIndex int
		want      int
	}{
		{cardIndex: 0, want: 0},
		{cardIndex: 1, want: 1},
		{cardIndex: 2, want: 2},
		{cardIndex: 3, want: 3},
		{cardIndex: 4, want: 4},
		{cardIndex: 6, want: 5},
		{cardIndex: 7, want: 6},
		{cardIndex: 8, want: 7},
	} {
		if got := mergeReflowTargetIndex(tc.cardIndex, 5); got != tc.want {
			t.Errorf("mergeReflowTargetIndex(%d, 5) = %d, want %d", tc.cardIndex, got, tc.want)
		}
	}
}
