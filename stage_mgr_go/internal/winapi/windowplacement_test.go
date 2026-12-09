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
