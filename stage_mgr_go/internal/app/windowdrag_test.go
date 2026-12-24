package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/parking"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)


func TestUsesLegacyOrdinaryDragOnlyWhenContinuousCorrectionIsOff(t *testing.T) {
	ordinary := &windowDragSnapshot{mode: windowDragNormal}
	maximized := &windowDragSnapshot{mode: windowDragMaximized}
	snapped := &windowDragSnapshot{mode: windowDragSnapped}
	fullscreen := &windowDragSnapshot{mode: windowDragFullscreen}
	if !usesLegacyOrdinaryDrag(ordinary, false) {
		t.Fatal("ordinary window with continuous correction off should use the Actions-build drag path")
	}
	for name, state := range map[string]*windowDragSnapshot{
		"maximized": maximized, "snapped": snapped, "fullscreen": fullscreen,
	} {
		if usesLegacyOrdinaryDrag(state, false) {
			t.Fatalf("%s window must remain on the stateful drag path", name)
		}
	}
	if usesLegacyOrdinaryDrag(ordinary, true) {
		t.Fatal("ordinary window with continuous correction on must remain on the PR path")
	}
	if !usesLegacyOrdinaryDrag(nil, false) {
		t.Fatal("unclassified ordinary drag should retain the legacy fallback when correction is off")
	}
}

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

func TestSnapZOrderStateChanged(t *testing.T) {
	cases := []struct {
		name     string
		previous bool
		known    bool
		current  bool
		want     bool
	}{
		{name: "first ordinary observation", current: false, want: false},
		{name: "first snapped observation establishes baseline", current: true, want: false},
		{name: "duplicate snapped notification", previous: true, known: true, current: true, want: false},
		{name: "enter snapped layout", previous: false, known: true, current: true, want: true},
		{name: "leave snapped layout", previous: true, known: true, current: false, want: true},
		{name: "duplicate ordinary notification", previous: false, known: true, current: false, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := snapZOrderStateChanged(tc.previous, tc.known, tc.current); got != tc.want {
				t.Fatalf("snapZOrderStateChanged() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSnapZOrderRefreshRequiresCellSizeTransition(t *testing.T) {
	previous := winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040}
	positionOnly := winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040}
	cellResize := winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 540}
	if snapZOrderGeometryChanged(previous, positionOnly) {
		t.Fatal("position-only move must not refresh Snap Layout z-order")
	}
	if !snapZOrderGeometryChanged(previous, cellResize) {
		t.Fatal("Snap Layout cell resize must refresh z-order")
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
		{"top-right-quarter", winapi.Rect{Left: 960, Top: 0, Right: 1920, Bottom: 540}, true},
		{"bottom-right-quarter", winapi.Rect{Left: 960, Top: 540, Right: 1920, Bottom: 1080}, true},
		{"bottom-left-quarter", winapi.Rect{Left: 0, Top: 540, Right: 960, Bottom: 1080}, true},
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

func TestSnappedFrameRecognizesRightSidebarWorkAreaGrid(t *testing.T) {
	work := winapi.Rect{Left: 0, Top: 40, Right: 1640, Bottom: 1040}
	cases := []struct { name string; rect winapi.Rect }{
		{"right-half", winapi.Rect{Left: 820, Top: 40, Right: 1640, Bottom: 1040}},
		{"top-right-quarter", winapi.Rect{Left: 820, Top: 40, Right: 1640, Bottom: 540}},
		{"bottom-right-quarter", winapi.Rect{Left: 820, Top: 540, Right: 1640, Bottom: 1040}},
		{"right-third", winapi.Rect{Left: 1093, Top: 40, Right: 1640, Bottom: 1040}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !snappedFrame(tc.rect, work) { t.Fatalf("snappedFrame(%+v, right-sidebar work area %+v) = false", tc.rect, work) }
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
				monitor: winapi.Monitor{Work: work, Monitor: monitor, DPI: 144},
			},
			mode: parking.RestoreModeMaximized, frame: work,
		},
		{
			name: "snapped",
			snapshot: windowDragSnapshot{
				mode: windowDragSnapped, frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
				snap: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
				home: placement.NormalPosition, placement: placement, placementValid: true,
				monitor: winapi.Monitor{Work: work, Monitor: monitor, DPI: 144},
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
				monitor: winapi.Monitor{Work: work, Monitor: monitor, DPI: 144},
			},
			mode: parking.RestoreModeFullscreen, frame: monitor,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.snapshot.parkingState()
			if got.Mode != tc.mode || got.Placement != placement || !got.PlacementValid ||
				got.Rect != tc.rect || got.Frame != tc.frame ||
				got.Work != work || got.Monitor != monitor || got.DPI != 144 {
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

func TestCommittedDragRestoreStateRetainsStatefulMode(t *testing.T) {
	base := windowDragSnapshot{
		mode: windowDragSnapped,
		snap: winapi.Rect{Left: 960, Right: 1920, Bottom: 1080},
		home: winapi.Rect{Left: 200, Top: 100, Right: 1400, Bottom: 900},
	}
	state, ok := dragRestoreStateForParking(base, true)
	if !ok {
		t.Fatal("committed stateful snapshot did not produce a parking restore record")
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

func TestPreserveDragOriginUpdatesSnapFrameWithoutLosingOriginalHome(t *testing.T) {
	home := winapi.Rect{Left: 240, Top: 120, Right: 1040, Bottom: 720}
	normal := winapi.WindowPlacementSnapshot{
		ShowCmd: 1,
		NormalPosition: winapi.Rect{Left: 240, Top: 160, Right: 1040, Bottom: 760},
	}
	previous := windowDragSnapshot{
		mode: windowDragSnapped, home: home,
		frame: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		snap: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		placement: normal, placementValid: true,
		monitor: winapi.Monitor{
			Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
			Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
		},
	}
	current := windowDragSnapshot{
		mode: windowDragSnapped,
		frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		snap: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		placement: winapi.WindowPlacementSnapshot{
			ShowCmd: 1,
			NormalPosition: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040},
		},
		placementValid: true,
		monitor: previous.monitor,
	}
	got := preserveDragOrigin(current, previous, true, winapi.Rect{}, false)
	if got.frame != current.frame || got.snap != current.snap {
		t.Fatalf("new Snap Assist frame was not retained: %+v", got)
	}
	if got.home != home || got.placement.NormalPosition.W() != normal.NormalPosition.W() ||
		got.placement.NormalPosition.H() != normal.NormalPosition.H() {
		t.Fatalf("original restore geometry changed: home=%+v placement=%+v", got.home, got.placement)
	}
}



// A right-side fixed sidebar reduces the target work-area width. That changes
// the snapped cell geometry, but it must not scale the DWM border insets when
// the source and target monitors have the same DPI.
func TestWindowDragSnapshotAdaptsSnappedFrameInsetsForRightSidebar(t *testing.T) {
	source := winapi.Monitor{
		Device: "DISPLAY1",
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
		DPI: 144,
	}
	target := winapi.Monitor{
		Device: "DISPLAY2",
		Monitor: winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080},
		// The fixed sidebar is reserved at the right edge.
		Work: winapi.Rect{Left: 1920, Top: 40, Right: 3560, Bottom: 1040},
		DPI: 144,
	}
	snapshot := windowDragSnapshot{
		mode: windowDragSnapped,
		frame: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		snap: winapi.Rect{Left: 960, Top: 40, Right: 1920, Bottom: 1040},
		frameInsets: winapi.Rect{Left: 8, Top: 0, Right: -8, Bottom: -8},
		home: winapi.Rect{Left: 240, Top: 120, Right: 1040, Bottom: 720},
		monitor: source,
	}
	got := snapshot.onDisplay(target)
	if got.frame != (winapi.Rect{Left: 2740, Top: 40, Right: 3560, Bottom: 1040}) {
		t.Fatalf("adapted snapped frame = %+v", got.frame)
	}
	if got.frameInsets != snapshot.frameInsets {
		t.Fatalf("same-DPI frame insets = %+v, want unchanged %+v", got.frameInsets, snapshot.frameInsets)
	}
	if got.snap != got.frame {
		t.Fatalf("adapted snap target = %+v, want frame %+v", got.snap, got.frame)
	}
}


 
func TestClassifyWindowDragSnapshotUsesSampledState(t *testing.T) {
	monitor := winapi.Monitor{
		Monitor: winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work: winapi.Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1040},
	}
	cases := []struct {
		name string
		frame winapi.Rect
		style uint32
		maximized bool
		placementShow int32
		want windowDragMode
	}{
		{name: "fullscreen", frame: monitor.Monitor, want: windowDragFullscreen},
		{name: "maximized", frame: monitor.Work, style: 0x01000000, want: windowDragMaximized},
		{name: "maximized from sampled IsZoomed", frame: monitor.Work, maximized: true, want: windowDragMaximized},
		{name: "snapped", frame: winapi.Rect{Left: 0, Top: 40, Right: 960, Bottom: 1040}, want: windowDragSnapped},
		{name: "normal", frame: winapi.Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}, want: windowDragNormal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := windowDragSnapshot{frame: tc.frame, monitor: monitor}
			got := classifyWindowDragSnapshot(snapshot, tc.style, tc.maximized)
			if got.mode != tc.want {
				t.Fatalf("mode = %v, want %v (snapshot: %+v)", got.mode, tc.want, got)
			}
		})
	}
}
