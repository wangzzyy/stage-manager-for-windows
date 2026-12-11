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


func TestCardWindowOrderUsesCapturedStageZOrder(t *testing.T) {
	const (
		source winapi.HWND = 101
		target winapi.HWND = 202
	)
	s := &set{windows: []catalog.Window{{HWND: target, Z: 0}, {HWND: source, Z: 1}}}
	got := cardWindowOrder(s, map[winapi.HWND]int{source: 0, target: 1})
	if len(got) != 2 || got[0] != source || got[1] != target {
		t.Fatalf("cardWindowOrder() = %v, want captured order [%x %x]", got, source, target)
	}
}

func TestOrderArrivingForCardUsesCapturedOrderNotParkedZOrder(t *testing.T) {
	const (
		source winapi.HWND = 101
		target winapi.HWND = 202
	)
	arriving := []catalog.Window{{HWND: target, Z: 0}, {HWND: source, Z: 1}}
	orderArrivingForCard(arriving, []winapi.HWND{source, target}, 0, false)
	if len(arriving) != 2 || arriving[0].HWND != source || arriving[1].HWND != target {
		t.Fatalf("arriving order = %v, want captured order [%x %x]", hwnds(arriving), source, target)
	}
}

func TestSortWindowsByCapturedZOrderIgnoresParkedEnumeration(t *testing.T) {
	const (
		front winapi.HWND = 101
		back  winapi.HWND = 202
	)
	windows := []catalog.Window{
		{HWND: back, Z: 0},
		{HWND: front, Z: 1},
	}
	sortWindowsByCapturedZOrder(windows, map[winapi.HWND]int{front: 0, back: 1})
	if len(windows) != 2 || windows[0].HWND != front || windows[1].HWND != back {
		t.Fatalf("sorted windows = %v, want captured order [%x %x]", hwnds(windows), front, back)
	}
}

func TestRememberMergedCardZOrderUsesSourceThenTarget(t *testing.T) {
	const (
		source winapi.HWND = 101
		target winapi.HWND = 202
	)
	d := &display{}
	s := &set{windows: []catalog.Window{{HWND: source}}}
	targetSet := &set{windows: []catalog.Window{{HWND: target}}}
	rememberMergedCardZOrder(d, s, targetSet)
	if d.zOrder[source] != 0 || d.zOrder[target] != 1 {
		t.Fatalf("merged ranks = source:%d target:%d, want 0 and 1", d.zOrder[source], d.zOrder[target])
	}
}
