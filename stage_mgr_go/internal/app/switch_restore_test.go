package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestRestoreWindowsForHandlesUsesExactCardMembership(t *testing.T) {
	const (
		snapped  winapi.HWND = 101
		sibling  winapi.HWND = 202
		target   winapi.HWND = 303
	)
	windows := []catalog.Window{
		{HWND: snapped},
		{HWND: sibling},
		{HWND: target},
	}
	snapshots := map[winapi.HWND]windowDragSnapshot{
		snapped: {mode: windowDragSnapped},
		sibling: {mode: windowDragMaximized},
	}
	// The merged card contains the snapped source and the target card's
	// window, but not another same-app HWND that is not in that card.
	got := restoreWindowsForHandles(
		[]winapi.HWND{snapped, target, snapped},
		windows,
		snapshots,
	)
	if len(got) != 1 || got[0].HWND != snapped {
		t.Fatalf("restoreWindowsForHandles() = %v, want only snapped HWND %x", hwnds(got), snapped)
	}
}

func TestRestoreWindowsForHandlesIgnoresMissingAndUnownedWindows(t *testing.T) {
	const (
		owned   winapi.HWND = 101
		missing winapi.HWND = 202
	)
	windows := []catalog.Window{{HWND: owned}}
	snapshots := map[winapi.HWND]windowDragSnapshot{
		owned: {mode: windowDragSnapped},
	}
	got := restoreWindowsForHandles([]winapi.HWND{missing, owned}, windows, snapshots)
	if len(got) != 1 || got[0].HWND != owned {
		t.Fatalf("restoreWindowsForHandles() = %v, want only owned HWND %x", hwnds(got), owned)
	}
}

