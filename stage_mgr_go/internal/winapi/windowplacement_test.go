//go:build windows

package winapi

import (
	"testing"
	"unsafe"
)

func TestWindowPlacementSnapshotMatchesWin32ABI(t *testing.T) {
	if got := unsafe.Sizeof(nativeWindowPlacement{}); got != 44 {
		t.Fatalf("WINDOWPLACEMENT size = %d, want 44", got)
	}
}


// DWM frame insets follow DPI, not the size of the monitor's work area.
func TestScaleFrameInsetsForDPI(t *testing.T) {
	insets := Rect{Left: 8, Top: 2, Right: -8, Bottom: -6}
	if got := ScaleFrameInsetsForDPI(insets, 144, 144); got != insets {
		t.Fatalf("same-DPI insets = %+v, want %+v", got, insets)
	}
	want := Rect{Left: 11, Top: 3, Right: -11, Bottom: -8}
	if got := ScaleFrameInsetsForDPI(insets, 144, 192); got != want {
		t.Fatalf("scaled insets = %+v, want %+v", got, want)
	}
	if got := ScaleFrameInsetsForDPI(insets, 0, 192); got != insets {
		t.Fatalf("unknown source DPI changed insets: %+v", got)
	}
}


func TestWindowPlacementMatchesWin32ABI(t *testing.T) {
	if got := unsafe.Sizeof(windowPlacement{}); got != 44 {
		t.Fatalf("WINDOWPLACEMENT size = %d, want 44", got)
	}
}
