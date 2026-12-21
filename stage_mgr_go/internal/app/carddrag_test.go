package app

import (
	"slices"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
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




func TestMergeDestinationSlotKeepsTargetPosition(t *testing.T) {
	if got := mergeDestinationSlot(5, 1); got != 2 {
		t.Fatalf("dragging card 6 onto card 2: destination slot = %d, want 2", got)
	}
	if got := mergeDestinationSlot(1, 5); got != 5 {
		t.Fatalf("dragging card 2 onto card 6: destination slot = %d, want 5", got)
	}
}

func TestMergePreviewKeepsReorderSlotsWithoutMovingUnrelatedCards(t *testing.T) {
	s, _, _ := testStrip(t)
	s.d.sets = nil
	for i := 1; i <= 9; i++ {
		s.d.sets = append(s.d.sets, &set{key: string(rune('0' + i))})
	}
	// Original card 6 is dragged to new position 3, immediately after card 2.
	// The held merge preview must read visually as:
	// 1, (2 6), empty, 3, 4, 5, 7, 8, 9.
	// Cards 3-5 stay shifted to zero-based slots 3-5; they must not slide
	// back into slots 2-4 while the mouse is still held. The source follows
	// the pointer over card 2, leaving its sorting destination (slot 2) empty.
	s.a.cardDrag = &cardDrag{from: s.d, key: "6", aim: aimMerge, to: s.d, at: 2}
	slots, n, order := s.room()
	wantSlots := []int{0, 1, 3, 4, 5, 5, 6, 7, 8}
	wantOrder := []int{0, 1, 2, 3, 4, 6, 7, 8, 5}
	if !slices.Equal(slots, wantSlots) || n != 9 || !slices.Equal(order, wantOrder) {
		t.Fatalf("merge preview: slots %v of %d, order %v; want %v of 9, order %v",
			slots, n, order, wantSlots, wantOrder)
	}
	for _, i := range []int{0, 1, 3, 4, 5, 6, 7, 8} {
		if !slices.Contains(slots, i) {
			t.Fatalf("merge preview slot %d is empty, want it occupied; slots=%v", i, slots)
		}
	}
	if slices.Contains(slots, 2) {
		t.Fatalf("merge preview destination slot 2 is occupied, want the visible gap; slots=%v", slots)
	}
	if slots[5] != 5 {
		t.Fatalf("held source card layout slot = %d, want its original slot 5 while it follows the pointer", slots[5])
	}
}

func TestMergeReflowTargetIndexUsesPostMergeCardOrder(t *testing.T) {
	// Original card 6 was merged into card 2. The merged card keeps source
	// identity 6 but occupies target slot 2, so the order is now
	// 1, 6, 3, 4, 5, 7, 8, 9. Cards 7–9 must resolve to slots 5–7.
	sets := []*set{
		{key: "1"},
		{key: "6"},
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
		{key: "6", want: 1},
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


func TestMergedCardWindowOrderKeepsDraggedSourceAheadOfTarget(t *testing.T) {
	source := &set{windows: []catalog.Window{{HWND: 1}, {HWND: 2}}}
	target := &set{windows: []catalog.Window{{HWND: 3}, {HWND: 4}}}
	d := &display{zOrder: map[winapi.HWND]int{
		2: 0, 1: 1, // source card's captured front-to-back order
		4: 2, 3: 3, // target card's captured front-to-back order
	}}

	got := mergedCardWindowOrder(d, source, target)
	want := []winapi.HWND{2, 1, 4, 3}
	if !slices.Equal(got, want) {
		t.Fatalf("mergedCardWindowOrder(source, target) = %v, want %v", got, want)
	}
}

func TestMergedCardWindowOrderWhenAnotherCardIsDraggedIntoGroup(t *testing.T) {
	other := &set{windows: []catalog.Window{{HWND: 5}, {HWND: 6}}}
	group := &set{windows: []catalog.Window{{HWND: 7}, {HWND: 8}}}
	d := &display{zOrder: map[winapi.HWND]int{
		6: 0, 5: 1, // dragged card is the source and stays in front
		8: 2, 7: 3, // receiving group is the target
	}}

	got := mergedCardWindowOrder(d, other, group)
	want := []winapi.HWND{6, 5, 8, 7}
	if !slices.Equal(got, want) {
		t.Fatalf("mergedCardWindowOrder(other, group) = %v, want %v", got, want)
	}
}
