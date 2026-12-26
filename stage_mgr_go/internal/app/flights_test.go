package app

import (
	"image"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func TestAroundLeavesTheHole(t *testing.T) {
	area := ui.Rect{W: 100, H: 80}
	got := around(area, ui.Rect{X: 30, Y: 20, W: 40, H: 30})
	want := []ui.Rect{
		{X: 0, Y: 0, W: 100, H: 20},
		{X: 0, Y: 50, W: 100, H: 30},
		{X: 0, Y: 20, W: 30, H: 30},
		{X: 70, Y: 20, W: 30, H: 30},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("around %v, want %v", got, want)
	}
	// A window dragged half off the display leaves three bands.
	got = around(area, ui.Rect{X: -50, Y: 20, W: 100, H: 30})
	want = []ui.Rect{
		{X: 0, Y: 0, W: 100, H: 20},
		{X: 0, Y: 50, W: 100, H: 30},
		{X: 50, Y: 20, W: 50, H: 30},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("around %v, want %v", got, want)
	}
}

func TestStageHomeForMaximizedWindowUsesWorkArea(t *testing.T) {
	frame := winapi.Rect{Left: 8, Top: 0, Right: 1912, Bottom: 1040}
	window := winapi.Rect{Left: 0, Top: -8, Right: 1920, Bottom: 1048}
	parkedHome := winapi.Rect{Left: 1920, Top: -8, Right: 3840, Bottom: 1048}
	work := winapi.Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1040}

	got := stageHome(frame, window, parkedHome, work, true, true)
	if got != work {
		t.Fatalf("stageHome = %v, want maximized work area %v", got, work)
	}
}

func TestStageHomePreservesRestoredFrameOffset(t *testing.T) {
	frame := winapi.Rect{Left: 12, Top: 20, Right: 812, Bottom: 620}
	window := winapi.Rect{Left: 4, Top: 0, Right: 820, Bottom: 640}
	parkedHome := winapi.Rect{Left: 1000, Top: 200, Right: 1816, Bottom: 840}
	want := winapi.Rect{Left: 1008, Top: 220, Right: 1808, Bottom: 820}

	got := stageHome(frame, window, parkedHome, winapi.Rect{}, true, false)
	if got != want {
		t.Fatalf("stageHome = %v, want %v", got, want)
	}
}

func TestArrivalShadeOnlyCarriesForDWMShadow(t *testing.T) {
	card := cardShade(160)
	if got := arrivalShade(card, false); got != (shade{}) {
		t.Fatalf("arrivalShade without DWM shadow = %+v, want no shadow", got)
	}
	if got := arrivalShade(card, true); got != card {
		t.Fatalf("arrivalShade with DWM shadow = %+v, want %+v", got, card)
	}
}

func TestLerpPoseKeepsSharedPivotInScreenCoordinates(t *testing.T) {
	from := pose{x: 10, y: 20, w: 100, h: 80, originX: 0.25, originY: 0.5, perspective: cardPerspective}
	to := pose{x: 50, y: 60, w: 200, h: 160, originX: 1.5, originY: 1.25, perspective: cardPerspective}
	got := lerpPose(from, to, 0.5)
	wantX := (10 + 100*0.25 + 50 + 200*1.5) / 2
	wantY := (20 + 80*0.5 + 60 + 160*1.25) / 2
	if pivotX := got.x + got.w*float64(got.originX); math.Abs(pivotX-wantX) > 1e-4 {
		t.Fatalf("lerpPose horizontal pivot = %v, want %v", pivotX, wantX)
	}
	if pivotY := got.y + got.h*float64(got.originY); math.Abs(pivotY-wantY) > 1e-4 {
		t.Fatalf("lerpPose vertical pivot = %v, want %v", pivotY, wantY)
	}
}


func TestTripPhaseTransitions(t *testing.T) {
	var p tripPhase
	for _, next := range []tripPhase{tripHolding, tripFlying, tripArrived, tripLanded, tripDone} {
		if !p.to(next) { t.Fatalf("transition to %s rejected from %s",next,p) }
	}
	if p.to(tripFlying) { t.Fatal("completed trip transitioned back to flying") }

	var stopped tripPhase
	for _, next := range []tripPhase{tripHolding,tripFlying,tripStopped} {
		if !stopped.to(next) { t.Fatalf("stopped path transition to %s rejected",next) }
	}
	if !stopped.flown() || stopped.down() { t.Fatal("stopped trip must retain its in-flight shadow state") }
	if !stopped.to(tripDone) { t.Fatal("cancelled stopped trip did not finish") }
}


func TestFlightRefreshesLateStill(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	first := time.Unix(100, 0)
	later := first.Add(time.Second)
	firstBitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 20, 20)))
	m.stills[h] = &still{at: first, fly: firstBitmap}
	fl := flight{hwnd: h}

	if !fl.refreshStill(m) {
		t.Fatal("flight did not bind the available still")
	}
	if !fl.stillAt.Equal(first) || fl.still != firstBitmap {
		t.Fatalf("first still binding = (%v, %p), want (%v, %p)", fl.stillAt, fl.still, first, firstBitmap)
	}
	if fl.refreshStill(m) {
		t.Fatal("flight rebound an unchanged still")
	}

	laterBitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 30, 30)))
	m.stills[h] = &still{at: later, fly: laterBitmap}
	if !fl.refreshStill(m) {
		t.Fatal("flight did not rebind a late newer still")
	}
	if !fl.stillAt.Equal(later) || fl.still != laterBitmap {
		t.Fatalf("late still binding = (%v, %p), want (%v, %p)", fl.stillAt, fl.still, later, laterBitmap)
	}
}

func TestLayerHoldsCardHandoffOnlyForReturningFlightAfterLanding(t *testing.T) {
	const hwnd = winapi.HWND(0x1234)
	g := &set{windows: []catalog.Window{{HWND: hwnd}}}
	l := &layer{trip: &trip{phase: tripFlying}, list: []flight{{hwnd: hwnd}}}
	if l.holdsCardHandoff(g) {
		t.Fatal("an in-flight card was treated as being in the landing overlap")
	}
	l.trip.phase = tripLanded
	if !l.holdsCardHandoff(g) {
		t.Fatal("a returning flight did not hold its card through the landing overlap")
	}
	if l.holdsCardHandoff(&set{windows: []catalog.Window{{HWND: hwnd + 1}}}) {
		t.Fatal("a different card was held by this flight")
	}
	l.list[0].lands = true
	if l.holdsCardHandoff(g) {
		t.Fatal("a flight arriving on the stage held a strip card")
	}
	if (*layer)(nil).holdsCardHandoff(g) {
		t.Fatal("a missing flight layer held a card")
	}
}

func TestSwitchFlightCaptureHandlesRefreshesBothDirections(t *testing.T) {
	departing := []catalog.Window{{HWND: 1}, {HWND: 2}}
	arriving := []catalog.Window{{HWND: 3}, {HWND: 4}}
	got := switchFlightCaptureHandles(departing, arriving, nil)
	want := []winapi.HWND{1, 2, 3, 4}
	if !slices.Equal(got, want) {
		t.Fatalf("capture handles = %v, want %v", got, want)
	}
}

func TestSwitchFlightCaptureHandlesKeepsAirborneBitmap(t *testing.T) {
	departing := []catalog.Window{{HWND: 1}, {HWND: 2}}
	arriving := []catalog.Window{{HWND: 2}, {HWND: 3}}
	air := map[winapi.HWND]aloft{2: {}}
	got := switchFlightCaptureHandles(departing, arriving, air)
	want := []winapi.HWND{1, 3}
	if !slices.Equal(got, want) {
		t.Fatalf("capture handles = %v, want %v", got, want)
	}
}
