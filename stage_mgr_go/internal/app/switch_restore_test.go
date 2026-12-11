package app

import (
	"slices"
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


func TestCardWindowOrderKeepsMergedAppOrder(t *testing.T) {
	const source, target, sourceChild, targetChild winapi.HWND = 10, 20, 11, 21
	s := &set{
		apps: []*group{
			{app: "source", windows: []catalog.Window{{HWND: source}, {HWND: sourceChild}}},
			{app: "target", windows: []catalog.Window{{HWND: target}, {HWND: targetChild}}},
		},
		// The display order may have changed after the first activation.
		windows: []catalog.Window{{HWND: target}, {HWND: source}, {HWND: targetChild}, {HWND: sourceChild}},
	}
	got := cardWindowOrder(s)
	want := []winapi.HWND{source, sourceChild, target, targetChild}
	if !slices.Equal(got, want) {
		t.Fatalf("cardWindowOrder() = %v, want merged app order %v", got, want)
	}
}

func TestOrderArrivingForCardIgnoresChangedLiveZOrder(t *testing.T) {
	const source, target, other winapi.HWND = 10, 20, 30
	order := []winapi.HWND{source, target}
	// The target is now above the source in the live catalog order, as can
	// happen after the first pick activated the source window.
	arriving := []catalog.Window{
		{HWND: target, Z: 0},
		{HWND: source, Z: 1},
		{HWND: other, Z: 2},
	}
	orderArrivingForCard(arriving, order, source, true)
	want := []winapi.HWND{source, target, other}
	got := make([]winapi.HWND, len(arriving))
	for i, w := range arriving {
		got[i] = w.HWND
	}
	if !slices.Equal(got, want) {
		t.Fatalf("arriving order = %v, want HWNDs %v", got, want)
	}
}
