package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/parking"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)


func TestPreferCachedDragSnapshotOverTransientStatefulRead(t *testing.T) {
	cached := windowDragSnapshot{
		mode: windowDragMaximized,
		home: winapi.Rect{Left: 200, Top: 120, Right: 1000, Bottom: 720},
		frame: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1042},
		placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 3,
			NormalPosition: winapi.Rect{Left: 200, Top: 80, Right: 1000, Bottom: 680},
		},
		placementValid: true,
	}
	transient := windowDragSnapshot{
		mode: windowDragMaximized,
		home: winapi.Rect{Left: -9, Top: -9, Right: 1929, Bottom: 1089},
		frame: cached.frame,
		placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 3,
			NormalPosition: winapi.Rect{Left: -9, Top: -9, Right: 1929, Bottom: 1089},
		},
		placementValid: true,
	}
	got := preferCachedDragSnapshot(transient, cached, true)
	if got.home != cached.home || got.placement != cached.placement {
		t.Fatalf("preferred snapshot = %#v, want cached pre-drag snapshot %#v", got, cached)
	}
	if got := preferCachedDragSnapshot(transient, cached, false); got.home != transient.home {
		t.Fatalf("without cached snapshot, got home %#v, want transient %#v", got.home, transient.home)
	}
}

func TestSnappedFrameRecognizesCommonWindowsLayouts(t *testing.T) {
	work := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	cases := []struct {
		name string
		rect winapi.Rect
		want bool
	}{
		{"left-half", winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1080}, true},
		{"right-half", winapi.Rect{Left: 960, Top: 0, Right: 1920, Bottom: 1080}, true},
		{"quarter", winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 540}, true},
		{"third", winapi.Rect{Left: 0, Top: 0, Right: 640, Bottom: 1080}, true},
		{"ordinary", winapi.Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}, false},
		{"full-work-area", work, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := snappedFrame(tc.rect, work); got != tc.want {
				t.Fatalf("snappedFrame(%v) = %t, want %t", tc.rect, got, tc.want)
			}
		})
	}
}

func TestDragHintCandidateRecognizesSnapAssistLayouts(t *testing.T) {
	monitor := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work:    winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	cases := []struct {
		name string
		frame winapi.Rect
		style uint32
		maximized bool
		want bool
	}{
		{name: "snap-assist-left", frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040}, want: true},
		{name: "snap-assist-right", frame: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040}, want: true},
		{name: "ordinary-window", frame: winapi.Rect{Left: 120, Top: 100, Right: 900, Bottom: 700}, want: false},
		{name: "maximized", frame: monitor.Work, maximized: true, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dragHintCandidate(tc.frame, monitor, tc.style, tc.maximized); got != tc.want {
				t.Fatalf("dragHintCandidate() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScaleDragRectBetweenWorkAreas(t *testing.T) {
	from := winapi.Rect{Left: 0, Top: 0, Right: 1000, Bottom: 1000}
	to := winapi.Rect{Left: 1000, Top: 0, Right: 3000, Bottom: 1000}
	input := winapi.Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}
	want := winapi.Rect{Left: 1200, Top: 100, Right: 2800, Bottom: 700}
	if got := scaleDragRect(input, from, to); got != want {
		t.Fatalf("scaleDragRect() = %#v, want %#v", got, want)
	}
}

func TestWindowDragSnapshotAdaptsMaximizedFrameToTargetDisplay(t *testing.T) {
	source := winapi.Monitor{
		Device: "\\\\.\\DISPLAY1",
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	target := winapi.Monitor{
		Device: "\\\\.\\DISPLAY2",
		Monitor: winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080},
		Work: winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1040},
	}
	snapshot := windowDragSnapshot{
		mode: windowDragMaximized,
		frame: source.Work,
		home: winapi.Rect{Left: 200, Top: 140, Right: 1000, Bottom: 740},
		monitor: source,
	}
	got := snapshot.onDisplay(target)
	if got.frame != target.Work {
		t.Fatalf("maximized frame = %#v, want target work area %#v", got.frame, target.Work)
	}
	if got.home != (winapi.Rect{Left: 2120, Top: 104, Right: 2920, Bottom: 728}) {
		t.Fatalf("adapted home = %#v", got.home)
	}
	if got.monitor.Device != target.Device {
		t.Fatalf("adapted monitor = %q, want %q", got.monitor.Device, target.Device)
	}
}

func TestWindowDragSnapshotWithHomePreservesParkingHome(t *testing.T) {
	monitor := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	snapshot := windowDragSnapshot{
		mode: windowDragSnapped,
		monitor: monitor,
		toolWindow: false,
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			NormalPosition: winapi.Rect{Left: -1485, Top: 25, Right: 2, Bottom: 949},
		},
	}
	home := winapi.Rect{Left: 322, Top: 148, Right: 1809, Bottom: 1072}
	got := snapshot.withHome(home)
	if got.home != home {
		t.Fatalf("home = %+v, want parking service home %+v", got.home, home)
	}
	wantPlacement := placementWorkspaceRect(home, monitor, false)
	if got.placement.NormalPosition != wantPlacement {
		t.Fatalf("placement normal position = %+v, want %+v", got.placement.NormalPosition, wantPlacement)
	}
	if got.frame != snapshot.frame || got.mode != snapshot.mode {
		t.Fatalf("withHome changed snapped geometry/mode: before=%+v after=%+v", snapshot, got)
	}
}

func TestWindowDragSnapshotParkingStatePreservesEachNativeMode(t *testing.T) {
	placement := winapi.WindowPlacementSnapshot{
		Flags: 2,
		ShowCmd: 3,
		NormalPosition: winapi.Rect{Left: 120, Top: 80, Right: 920, Bottom: 680},
	}
	work := winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040}
	monitor := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	cases := []struct {
		name string
		snapshot windowDragSnapshot
		mode parking.RestoreMode
		rect, frame winapi.Rect
	}{
		{
			name: "maximized",
			snapshot: windowDragSnapshot{
				mode: windowDragMaximized, frame: work, home: placement.NormalPosition,
				placement: placement, placementValid: true,
				monitor: winapi.Monitor{Work: work, Monitor: monitor},
			},
			mode: parking.RestoreModeMaximized, frame: work,
		},
		{
			name: "snapped",
			snapshot: windowDragSnapshot{
				mode: windowDragSnapped, frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
				snap: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
				home: placement.NormalPosition, placement: placement, placementValid: true,
				monitor: winapi.Monitor{Work: work, Monitor: monitor},
			},
			mode: parking.RestoreModeSnapped,
			rect: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
			frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		},
		{
			name: "fullscreen",
			snapshot: windowDragSnapshot{
				mode: windowDragFullscreen, frame: monitor, home: placement.NormalPosition,
				placement: placement, placementValid: true,
				monitor: winapi.Monitor{Work: work, Monitor: monitor},
			},
			mode: parking.RestoreModeFullscreen, frame: monitor,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.snapshot.parkingState()
			if got.Mode != tc.mode || got.Placement != placement || !got.PlacementValid ||
				got.Rect != tc.rect || got.Frame != tc.frame ||
				got.Work != work || got.Monitor != monitor {
				t.Fatalf("parkingState() = %#v", got)
			}
		})
	}
}


func TestUsesStatefulCardHandoffForSnappedWindows(t *testing.T) {
	snapped := windowDragSnapshot{mode: windowDragSnapped}
	maximized := windowDragSnapshot{mode: windowDragMaximized}
	ordinary := windowDragSnapshot{mode: windowDragNormal}
	if !usesStatefulCardHandoff(&snapped, false) {
		t.Fatal("snapped window must use the stateful card handoff when live thumbnails are disabled")
	}
	if !usesStatefulCardHandoff(&maximized, false) {
		t.Fatal("maximized window must use the stateful card handoff")
	}
	if usesStatefulCardHandoff(&ordinary, false) {
		t.Fatal("ordinary window unexpectedly selected the stateful card handoff")
	}
	if !usesStatefulCardHandoff(nil, true) {
		t.Fatal("continuous thumbnail correction must retain its protected handoff")
	}
}

func TestDragRestoreStateForParkingRetainsStatefulMode(t *testing.T) {
	base := windowDragSnapshot{
		mode: windowDragSnapped,
		snap: winapi.Rect{Left: 960, Right: 1920, Bottom: 1080},
		home: winapi.Rect{Left: 200, Top: 100, Right: 1400, Bottom: 900},
	}
	state, ok := dragRestoreStateForParking(base, true)
	if !ok {
		t.Fatal("stateful snapshot was not attached to the next parking transaction")
	}
	if state.Mode != parking.RestoreModeSnapped || state.Rect != base.snap {
		t.Fatalf("parking state = %+v, want snapped rect %+v", state, base.snap)
	}
}

func TestDragRestoreStateForParkingSkipsOrdinaryOrMissingHints(t *testing.T) {
	ordinary := windowDragSnapshot{mode: windowDragNormal}
	if _, ok := dragRestoreStateForParking(ordinary, true); ok {
		t.Fatal("ordinary window unexpectedly acquired a native restore mode")
	}
	stateful := windowDragSnapshot{mode: windowDragMaximized}
	if _, ok := dragRestoreStateForParking(stateful, false); ok {
		t.Fatal("missing snapshot unexpectedly acquired a native restore mode")
	}
}

func TestSnapAssistSnapshotUpdatesCellButPreservesOriginalRestoreHome(t *testing.T) {
	previous := windowDragSnapshot{
		mode: windowDragSnapped,
		home: winapi.Rect{Left: 120, Top: 80, Right: 920, Bottom: 680},
		frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		snap: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			Flags: 2, ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 120, Top: 40, Right: 920, Bottom: 640},
		},
		monitor: winapi.Monitor{
			Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
			Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
		},
	}
	current := windowDragSnapshot{
		mode: windowDragSnapped,
		frame: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		snap: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			Flags: 0, ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		},
		monitor: previous.monitor,
	}
	got := snapAssistSnapshot(current, previous, true)
	if got.frame != current.frame || got.snap != current.snap {
		t.Fatalf("Snap Assist cell = frame %+v snap %+v, want current %+v", got.frame, got.snap, current.frame)
	}
	if got.home != previous.home {
		t.Fatalf("original home = %+v, want %+v", got.home, previous.home)
	}
	wantPlacement := placementWorkspaceRect(previous.home, current.monitor, previous.toolWindow)
	if !got.placementValid || got.placement.NormalPosition != wantPlacement || got.placement.Flags != previous.placement.Flags {
		t.Fatalf("restore placement = %+v, want original placement with home %+v", got.placement, wantPlacement)
	}
}

func TestSnapAssistHandoffPrefersOriginalDragRestoreOverTransientParkingHome(t *testing.T) {
	monitor := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	parkingHome := winapi.Rect{Left: 151, Top: 82, Right: 1390, Bottom: 740}
	previous := windowDragSnapshot{
		mode: windowDragSnapped,
		home: winapi.Rect{Left: 151, Top: 82, Right: 1127, Bottom: 1170},
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			Flags: 2, ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 151, Top: 42, Right: 1127, Bottom: 1130},
		},
	}
	current := windowDragSnapshot{
		mode: windowDragSnapped,
		frame: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		snap: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		monitor: monitor,
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		},
	}
	got := snapAssistHandoffSnapshot(current, previous, true, parkingHome, true)
	if got.frame != current.frame || got.snap != current.snap {
		t.Fatalf("Snap Assist cell changed: got frame=%+v snap=%+v", got.frame, got.snap)
	}
	if got.home != previous.home {
		t.Fatalf("home = %+v, want original drag-restore home %+v", got.home, previous.home)
	}
	wantPlacement := placementWorkspaceRect(previous.home, monitor, false)
	if got.placement.NormalPosition != wantPlacement {
		t.Fatalf("NormalPosition = %+v, want original size and position %+v", got.placement.NormalPosition, wantPlacement)
	}
}


func TestSnapAssistHandoffUsesPreParkingOrdinaryWindowPlacement(t *testing.T) {
	monitor := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work:    winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	originalHome := winapi.Rect{Left: 240, Top: 130, Right: 1240, Bottom: 830}
	previous := windowDragSnapshot{
		mode: windowDragNormal,
		home: originalHome,
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			Flags: 3, ShowCmd: 1,
			NormalPosition: placementWorkspaceRect(originalHome, monitor, false),
		},
		monitor: monitor,
	}
	current := windowDragSnapshot{
		mode: windowDragSnapped,
		frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		snap: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		placementValid: true,
		placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: -974, Top: 15, Right: 2, Bottom: 815},
		},
		monitor: monitor,
	}
	parkingHome := winapi.Rect{Left: -974, Top: 15, Right: 2, Bottom: 815}
	got := snapAssistHandoffSnapshot(current, previous, true, parkingHome, true)
	if got.mode != windowDragSnapped || got.frame != current.frame || got.snap != current.snap {
		t.Fatalf("Snap Assist geometry changed: got %+v", got)
	}
	if got.home != originalHome {
		t.Fatalf("home = %+v, want pre-parking ordinary home %+v", got.home, originalHome)
	}
	wantPlacement := placementWorkspaceRect(originalHome, monitor, false)
	if !got.placementValid || got.placement.NormalPosition != wantPlacement || got.placement.Flags != previous.placement.Flags {
		t.Fatalf("placement = %+v, want original ordinary placement %+v", got.placement, previous.placement)
	}
}


func TestSameSnapFrameRequiresStableGeometry(t *testing.T) {
	stable := winapi.Rect{Left: 0, Top: 0, Right: 960, Bottom: 1080}
	if !sameSnapFrame(stable, stable) {
		t.Fatal("identical snapped frames should be stable")
	}
	withinTolerance := stable
	withinTolerance.Right++
	if !sameSnapFrame(stable, withinTolerance) {
		t.Fatal("one-pixel frame settling should be tolerated")
	}
	intermediate := stable
	intermediate.Left = 24
	if sameSnapFrame(stable, intermediate) {
		t.Fatal("different intermediate and final frames must not be treated as stable")
	}
	if sameSnapFrame(winapi.Rect{}, stable) {
		t.Fatal("empty frame must never be stable")
	}
}
