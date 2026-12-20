//go:build windows

package parking

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestSplitCardZOrderBandsPreservesOrderWithinEachBand(t *testing.T) {
	handles := []winapi.HWND{1, 2, 3, 4, 5}
	topmost := map[winapi.HWND]bool{1: true, 3: true, 5: true}
	front, ordinary := splitCardZOrderBands(handles, func(h winapi.HWND) bool {
		return topmost[h]
	})
	if len(front) != 3 || front[0] != 1 || front[1] != 3 || front[2] != 5 {
		t.Fatalf("topmost band = %v, want [1 3 5]", front)
	}
	if len(ordinary) != 2 || ordinary[0] != 2 || ordinary[1] != 4 {
		t.Fatalf("ordinary band = %v, want [2 4]", ordinary)
	}
}

func TestEdgeLayoutOwnsPhysicalOrderOnlyForParkedManagedWindows(t *testing.T) {
	const (
		managed winapi.HWND = 11
		unparked winapi.HWND = 12
		legacy winapi.HWND = 13
	)
	parkedWindows := map[winapi.HWND]parked{
		managed: {},
		legacy:  {},
	}
	layout := map[winapi.HWND]edgeSlot{managed: {}}
	if !edgeLayoutOwnsCardOrder([]winapi.HWND{managed, legacy}, parkedWindows, layout) {
		t.Fatal("edge-managed parked member did not claim physical stack ownership")
	}
	if edgeLayoutOwnsCardOrder([]winapi.HWND{unparked}, parkedWindows, layout) {
		t.Fatal("unparked edge-layout entry claimed physical stack ownership")
	}
	if edgeLayoutOwnsCardOrder([]winapi.HWND{legacy}, parkedWindows, layout) {
		t.Fatal("legacy parked window claimed edge stack ownership without a slot")
	}
}

func TestLayoutEdgeWindowsUsesFivePixelTitleBarSlots(t *testing.T) {
	display := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	windows := []EdgeWindow{
		{Handle: 3, Home: winapi.Rect{Left: 200, Top: 300, Right: 900, Bottom: 800}, Display: display, Right: true},
		{Handle: 1, Home: winapi.Rect{Left: 100, Top: 100, Right: 800, Bottom: 700}, Display: display, Right: true},
		{Handle: 2, Home: winapi.Rect{Left: 300, Top: 200, Right: 900, Bottom: 900}, Display: display, Right: true},
	}

	got := layoutEdgeWindows(windows)
	for i, h := range []winapi.HWND{1, 2, 3} {
		slot := got[h]
		if slot.rank != i {
			t.Fatalf("window %d rank = %d, want %d", h, slot.rank, i)
		}
		if want := int32(100 + i*5); slot.spot.Y != want {
			t.Fatalf("window %d Y = %d, want %d", h, slot.spot.Y, want)
		}
		if slot.spot.X != display.Right-2 {
			t.Fatalf("window %d X = %d, want right edge %d", h, slot.spot.X, display.Right-2)
		}
	}
}

func TestLayoutEdgeWindowsCompressesWhenVerticalSpaceRunsOut(t *testing.T) {
	display := winapi.Rect{Left: 0, Top: 10, Right: 800, Bottom: 30}
	var windows []EdgeWindow
	for i := 0; i < 8; i++ {
		windows = append(windows, EdgeWindow{
			Handle: winapi.HWND(i + 1),
			Home: winapi.Rect{Left: 20, Top: int32(i * 10), Right: 420, Bottom: int32(i*10 + 300)},
			Display: display,
		})
	}
	got := layoutEdgeWindows(windows)
	last := int32(-1)
	for i := 1; i <= len(windows); i++ {
		y := got[winapi.HWND(i)].spot.Y
		if y <= last {
			t.Fatalf("window %d Y = %d, not strictly below previous slot %d", i, y, last)
		}
		if y < display.Top || y > display.Bottom-1 {
			t.Fatalf("window %d Y = %d outside display bounds", i, y)
		}
		last = y
	}
}

func TestLayoutEdgeWindowsIsStableAndSeparatesDisplays(t *testing.T) {
	left := winapi.Rect{Left: 0, Top: 0, Right: 1000, Bottom: 800}
	right := winapi.Rect{Left: 1000, Top: 0, Right: 2000, Bottom: 800}
	windows := []EdgeWindow{
		{Handle: 2, Home: winapi.Rect{Left: 1100, Top: 20, Right: 1500, Bottom: 500}, Display: right},
		{Handle: 1, Home: winapi.Rect{Left: 100, Top: 20, Right: 500, Bottom: 500}, Display: left},
	}
	first := layoutEdgeWindows(windows)
	second := layoutEdgeWindows([]EdgeWindow{windows[1], windows[0]})
	if first[1] != second[1] || first[2] != second[2] {
		t.Fatalf("layout depends on input order: first=%v second=%v", first, second)
	}
	if first[1].spot.X != left.Left-400+2 || first[2].spot.X != right.Left-400+2 {
		t.Fatalf("left/right display slots are wrong: %v", first)
	}
}