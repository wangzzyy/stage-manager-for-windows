package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestCardRestoreMayCoverStripForMaximizedAndSnappedModes(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode windowDragMode
		want bool
	}{
		{name: "maximized", mode: windowDragMaximized, want: true},
		{name: "snapped", mode: windowDragSnapped, want: true},
		{name: "fullscreen", mode: windowDragFullscreen, want: false},
		{name: "ordinary", mode: 0, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cardRestoreMayCoverStrip(tc.mode); got != tc.want {
				t.Fatalf("cardRestoreMayCoverStrip(%d) = %v, want %v", tc.mode, got, tc.want)
			}
		})
	}
}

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
	got := cardWindowOrder(s, map[winapi.HWND]int{source: 0, target: 1}, nil)
	if len(got) != 2 || got[0] != source || got[1] != target {
		t.Fatalf("cardWindowOrder() = %v, want captured order [%x %x]", got, source, target)
	}
}

func TestAppendUniqueWindowOrderPreservesSequenceAndRemovesDuplicates(t *testing.T) {
	got := appendUniqueWindowOrder(
		[]winapi.HWND{101, 202, 303},
		[]winapi.HWND{303, 404, 0, 101, 505},
	)
	want := []winapi.HWND{101, 202, 303, 404, 505}
	if len(got) != len(want) {
		t.Fatalf("appendUniqueWindowOrder() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("appendUniqueWindowOrder() = %v, want %v", got, want)
		}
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

func TestOrderArrivingForCardKeepsLatestFrontWhenItIsActivated(t *testing.T) {
	const (
		latestFront winapi.HWND = 101
		oldFront    winapi.HWND = 202
		back        winapi.HWND = 303
	)
	arriving := []catalog.Window{
		{HWND: oldFront, Z: 0},
		{HWND: back, Z: 1},
		{HWND: latestFront, Z: 2},
	}
	// Card picking must choose latestFront as focus from the saved live order.
	// Promoting that already-front HWND must not revert to the stale slice order.
	orderArrivingForCard(arriving, []winapi.HWND{latestFront, oldFront, back}, latestFront, true)
	want := []winapi.HWND{latestFront, oldFront, back}
	if len(arriving) != len(want) {
		t.Fatalf("arriving order = %v, want %v", hwnds(arriving), want)
	}
	for i := range want {
		if arriving[i].HWND != want[i] {
			t.Fatalf("arriving order = %v, want latest saved order %v", hwnds(arriving), want)
		}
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

func TestRememberMergedCardZOrderPreservesEachCardsSavedOrder(t *testing.T) {
	const (
		sourceFront winapi.HWND = 101
		sourceBack  winapi.HWND = 102
		targetFront winapi.HWND = 201
		targetBack  winapi.HWND = 202
	)
	d := &display{zOrder: map[winapi.HWND]int{
		sourceFront: 4, sourceBack: 9,
		targetFront: 2, targetBack: 7,
	}}
	// The slices intentionally disagree with the saved order, as can happen
	// when newSet groups windows by app after an earlier merge.
	s := &set{windows: []catalog.Window{{HWND: sourceBack}, {HWND: sourceFront}}}
	targetSet := &set{windows: []catalog.Window{{HWND: targetBack}, {HWND: targetFront}}}
	rememberMergedCardZOrder(d, s, targetSet)

	want := map[winapi.HWND]int{
		sourceFront: 0, sourceBack: 1,
		targetFront: 2, targetBack: 3,
	}
	for h, rank := range want {
		if got := d.cardZOrder[h]; got != rank {
			t.Fatalf("merged stable rank for %x = %d, want %d (stable ranks: %v)", h, got, rank, d.cardZOrder)
		}
	}
	if d.zOrder[sourceFront] != 4 || d.zOrder[sourceBack] != 9 || d.zOrder[targetFront] != 2 || d.zOrder[targetBack] != 7 {
		t.Fatalf("merge overwrote live Z-order snapshot: %v", d.zOrder)
	}
}

func TestMergedCardOrderRefreshesFromLatestLiveZOrderBeforeParking(t *testing.T) {
	const (
		front  winapi.HWND = 101
		middle winapi.HWND = 102
		back   winapi.HWND = 103
	)
	card := &set{windows: []catalog.Window{{HWND: back, Z: 0}, {HWND: front, Z: 1}, {HWND: middle, Z: 2}}}
	d := &display{
		sets: []*set{card},
		zOrder: map[winapi.HWND]int{middle: 0, front: 1, back: 2},
		cardZOrder: map[winapi.HWND]int{front: 0, middle: 1, back: 2},
	}
	// Foreground activation changed the native order after the original merge.
	refreshCardZOrderFromLive(d, d.zOrder)
	want := []winapi.HWND{middle, front, back}
	got := cardWindowOrder(card, d.zOrder, d.cardZOrder)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("card order after live refresh = %v, want latest live order %v", got, want)
		}
	}
	if d.cardZOrder[middle] != 0 || d.cardZOrder[front] != 1 || d.cardZOrder[back] != 2 {
		t.Fatalf("saved card order was not refreshed: %v", d.cardZOrder)
	}
}

func TestRefreshCardZOrderIncludesCurrentStageBeforeItBecomesACard(t *testing.T) {
	const (
		front winapi.HWND = 301
		back  winapi.HWND = 302
	)
	stageGroup := &group{
		app: "stage-app",
		windows: []catalog.Window{{HWND: back}, {HWND: front}},
	}
	d := &display{
		// The active stage is intentionally absent from the strip cards.
		sets: nil,
		onStage: []*group{stageGroup},
		cardZOrder: map[winapi.HWND]int{front: 1, back: 0}, // stale order from the previous stage snapshot
	}
	live := map[winapi.HWND]int{front: 0, back: 1}
	refreshCardZOrderFromLive(d, live)
	got := cardWindowOrder(&set{windows: stageGroup.windows}, nil, d.cardZOrder)
	if len(got) != 2 || got[0] != front || got[1] != back {
		t.Fatalf("stage order saved before parking = %v, want [%x %x]", got, front, back)
	}
	if d.cardZOrder[front] != 0 || d.cardZOrder[back] != 1 {
		t.Fatalf("stage card order was not refreshed: %v", d.cardZOrder)
	}
}

func TestRefreshCardZOrderSkipsCardsWithPendingNativeOrder(t *testing.T) {
	const (
		front winapi.HWND = 101
		back  winapi.HWND = 202
	)
	card := &set{windows: []catalog.Window{{HWND: front}, {HWND: back}}}
	d := &display{
		sets: []*set{card},
		zOrder: map[winapi.HWND]int{back: 0, front: 1},
		cardZOrder: map[winapi.HWND]int{front: 0, back: 1},
		cardZOrderPending: map[winapi.HWND]int{front: 1, back: 1},
	}
	refreshCardZOrderFromLive(d, d.zOrder)
	if d.cardZOrder[front] != 0 || d.cardZOrder[back] != 1 {
		t.Fatalf("pending native pass overwrote saved card order: %v", d.cardZOrder)
	}
}

func TestRefreshCardZOrderSkipsCardsMissingFromLiveSnapshot(t *testing.T) {
	const (
		visible winapi.HWND = 101
		parked  winapi.HWND = 202
	)
	card := &set{windows: []catalog.Window{{HWND: visible}, {HWND: parked}}}
	d := &display{
		sets: []*set{card},
		zOrder: map[winapi.HWND]int{visible: 0, parked: 9}, // parked rank is stale historical data
		cardZOrder: map[winapi.HWND]int{visible: 0, parked: 1},
	}
	refreshCardZOrderFromLive(d, map[winapi.HWND]int{visible: 0})
	if d.cardZOrder[parked] != 1 {
		t.Fatalf("partial snapshot overwrote parked member order: %v", d.cardZOrder)
	}
}

func TestCardOrderFallsBackToLiveOrderWithoutStableRanks(t *testing.T) {
	const (
		front winapi.HWND = 101
		back winapi.HWND = 102
	)
	s := &set{windows: []catalog.Window{{HWND: back, Z: 0}, {HWND: front, Z: 1}}}
	got := cardWindowOrder(s, map[winapi.HWND]int{front: 0, back: 1}, nil)
	if len(got) != 2 || got[0] != front || got[1] != back {
		t.Fatalf("ordinary card order = %v, want live order [%x %x]", got, front, back)
	}
}

func TestCardHasDragRestoreOnlyForOwnedWindowTransactions(t *testing.T) {
	const (
		ordinary winapi.HWND = 10
		dragged  winapi.HWND = 20
	)
	card := &set{windows: []catalog.Window{{HWND: ordinary}, {HWND: dragged}}}
	if cardHasDragRestore(card, nil, nil) {
		t.Fatal("ordinary card unexpectedly selected drag restore path")
	}
	if cardHasDragRestore(card, nil, map[winapi.HWND]windowDragSnapshot{
		ordinary: {mode: windowDragFullscreen},
	}) {
		t.Fatal("stationary fullscreen hint unexpectedly selected drag restore path")
	}
	if !cardHasDragRestore(card, map[winapi.HWND]windowDragSnapshot{
		dragged: {mode: windowDragMaximized},
	}, nil) {
		t.Fatal("card with a committed drag restore transaction was not recognized")
	}
}

func TestOrdinarySwitchKeepsActivationFirstOrdering(t *testing.T) {
	const (
		front winapi.HWND = 101
		focus winapi.HWND = 202
	)
	arriving := []catalog.Window{
		{HWND: front, Z: 0},
		{HWND: focus, Z: 1},
	}
	sortArrivingForOrdinarySwitch(arriving, focus, true)
	if arriving[0].HWND != focus || arriving[1].HWND != front {
		t.Fatalf("activation-first order = %v, want [%x %x]", hwnds(arriving), focus, front)
	}

	arriving = []catalog.Window{
		{HWND: focus, Z: 1},
		{HWND: front, Z: 0},
	}
	sortArrivingForOrdinarySwitch(arriving, focus, false)
	if arriving[0].HWND != front || arriving[1].HWND != focus {
		t.Fatalf("non-activating order = %v, want [%x %x]", hwnds(arriving), front, focus)
	}
}

func TestMergedCardWindowOrderMatchesSavedSourceThenTargetOrder(t *testing.T) {
	const (
		sourceFront winapi.HWND = 101
		sourceBack  winapi.HWND = 102
		targetFront winapi.HWND = 201
		targetBack  winapi.HWND = 202
	)
	d := &display{zOrder: map[winapi.HWND]int{
		sourceFront: 4, sourceBack: 9,
		targetFront: 2, targetBack: 7,
	}}
	// Both cards' membership slices disagree with their captured order.
	source := &set{windows: []catalog.Window{{HWND: sourceBack}, {HWND: sourceFront}}}
	target := &set{windows: []catalog.Window{{HWND: targetBack}, {HWND: targetFront}}}
	got := mergedCardWindowOrder(d, source, target)
	want := []winapi.HWND{sourceFront, sourceBack, targetFront, targetBack}
	if len(got) != len(want) {
		t.Fatalf("merged order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("merged order = %v, want %v", got, want)
		}
	}
}


func TestSnapAssistCandidateMatchesOnlyChangedGeometryWithinLifetime(t *testing.T) {
	now := time.Unix(100, 0)
	home := winapi.Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}
	candidate := snapAssistCandidate{home: home, expires: now.Add(time.Second)}
	tests := []struct {
		name    string
		current winapi.Rect
		at      time.Time
		want    bool
	}{
		{name: "ordinary unpark at home", current: home, at: now, want: false},
		{name: "new snapped cell", current: winapi.Rect{Left: 100, Top: 100, Right: 500, Bottom: 700}, at: now, want: true},
		{name: "still parked", current: winapi.Rect{Left: -1605, Top: 11, Right: 2, Bottom: 968}, at: now, want: false},
		{name: "expired provenance", current: winapi.Rect{Left: 100, Top: 100, Right: 500, Bottom: 700}, at: now.Add(2 * time.Second), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := snapAssistCandidateMatches(candidate, tt.current, tt.at); got != tt.want {
				t.Fatalf("snapAssistCandidateMatches(%+v, %+v, %v) = %v, want %v", candidate, tt.current, tt.at, got, tt.want)
			}
		})
	}
}

func TestSnapAssistGeometryChanged(t *testing.T) {
	home := winapi.Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}
	tests := []struct {
		name    string
		current winapi.Rect
		want    bool
	}{
		{name: "ordinary unpark at saved home", current: home, want: false},
		{name: "snap assist changes the on-screen cell", current: winapi.Rect{Left: 100, Top: 100, Right: 500, Bottom: 700}, want: true},
		{name: "ordinary parked position", current: winapi.Rect{Left: -1605, Top: 11, Right: 2, Bottom: 968}, want: false},
		{name: "empty frame", current: winapi.Rect{}, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := snapAssistGeometryChanged(tt.current, home); got != tt.want {
				t.Fatalf("snapAssistGeometryChanged(%+v, %+v) = %v, want %v", tt.current, home, got, tt.want)
			}
		})
	}
}

func TestSnapAssistPendingWindowDoesNotExpandExplicitCardPick(t *testing.T) {
	current := []string{"window:4075e"}
	got := snapAssistFollowedStageApps(current, "window:1b07e6", false)
	if len(got) != 0 {
		t.Fatalf("explicit card pick expanded to %v, want no expansion", got)
	}
}

func TestSnapAssistPendingWindowExpandsFollowedStage(t *testing.T) {
	current := []string{"window:4075e"}
	got := snapAssistFollowedStageApps(current, "window:1b07e6", true)
	if len(got) != 2 || got[0] != current[0] || got[1] != "window:1b07e6" {
		t.Fatalf("followed stage expansion = %v, want %v", got, []string{"window:4075e", "window:1b07e6"})
	}
}

