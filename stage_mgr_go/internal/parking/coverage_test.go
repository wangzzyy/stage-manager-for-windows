//go:build windows

package parking

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestPlanVirtualDisplayCoverageRight(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 2560, Bottom: 1440}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: 2720, Top: 20, Right: 3720, Bottom: 820}},
		{HWND: 2, Rect: winapi.Rect{Left: 3800, Top: 100, Right: 4200, Bottom: 500}},
	}
	got, err := PlanVirtualDisplayCoverage(virtual, []winapi.Rect{{Left: 0, Top: 0, Right: 2560, Bottom: 1440}}, windows)
	if err != nil {
		t.Fatal(err)
	}
	if got.Side != "right" || got.Monitor != (winapi.Rect{Left: 2560, Top: 0, Right: 4200, Bottom: 1440}) {
		t.Fatalf("unexpected plan: %+v", got)
	}
	if got.WindowCount != 2 {
		t.Fatalf("WindowCount = %d, want 2", got.WindowCount)
	}
}

func TestPlanVirtualDisplayCoverageRejectsMixedSides(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 2560, Bottom: 1440}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: 2700, Top: 0, Right: 3000, Bottom: 400}},
		{HWND: 2, Rect: winapi.Rect{Left: -400, Top: 0, Right: -100, Bottom: 400}},
	}
	if _, err := PlanVirtualDisplayCoverage(virtual, []winapi.Rect{{Left: 0, Top: 0, Right: 2560, Bottom: 1440}}, windows); err == nil {
		t.Fatal("expected mixed-side layout to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageRejectsEmptyInput(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	if _, err := PlanVirtualDisplayCoverage(virtual, []winapi.Rect{{Left: 0, Top: 0, Right: 1920, Bottom: 1080}}, nil); err == nil {
		t.Fatal("expected empty input to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageRejectsWindowStillOnDisplay(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 2560, Bottom: 1440}
	displays := []winapi.Rect{{Left: 0, Top: 0, Right: 2560, Bottom: 1440}}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: 2500, Top: 0, Right: 2800, Bottom: 400}},
	}
	if _, err := PlanVirtualDisplayCoverage(virtual, displays, windows); err == nil {
		t.Fatal("expected a window intersecting an active display to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageRejectsCandidateOverlappingDisplay(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 2560, Bottom: 1440}
	displays := []winapi.Rect{
		{Left: 0, Top: 0, Right: 2560, Bottom: 1440},
		// Deliberately inconsistent with virtualScreen to model stale or
		// malformed topology data; the planner must still reject overlap.
		{Left: 2500, Top: 0, Right: 3500, Bottom: 1440},
	}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: 3600, Top: 100, Right: 4000, Bottom: 500}},
	}
	if _, err := PlanVirtualDisplayCoverage(virtual, displays, windows); err == nil {
		t.Fatal("expected candidate overlapping an active display to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageNegativeCoordinatesLeft(t *testing.T) {
	virtual := winapi.Rect{Left: -1920, Top: -200, Right: 2560, Bottom: 1440}
	displays := []winapi.Rect{
		{Left: -1920, Top: -200, Right: 0, Bottom: 880},
		{Left: 0, Top: 0, Right: 2560, Bottom: 1440},
	}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: -2400, Top: -100, Right: -2000, Bottom: 300}},
	}
	got, err := PlanVirtualDisplayCoverage(virtual, displays, windows)
	if err != nil {
		t.Fatal(err)
	}
	want := winapi.Rect{Left: -2400, Top: -200, Right: -1920, Bottom: 1440}
	if got.Side != "left" || got.Monitor != want {
		t.Fatalf("plan = %+v, want left %+v", got, want)
	}
}

func TestPlanVirtualDisplayCoverageBottom(t *testing.T) {
	virtual := winapi.Rect{Left: -1280, Top: -720, Right: 1920, Bottom: 1080}
	displays := []winapi.Rect{{Left: -1280, Top: -720, Right: 1920, Bottom: 1080}}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: -100, Top: 1200, Right: 500, Bottom: 1600}},
	}
	got, err := PlanVirtualDisplayCoverage(virtual, displays, windows)
	if err != nil {
		t.Fatal(err)
	}
	want := winapi.Rect{Left: -1280, Top: 1080, Right: 1920, Bottom: 1600}
	if got.Side != "bottom" || got.Monitor != want {
		t.Fatalf("plan = %+v, want bottom %+v", got, want)
	}
}

func TestPlanVirtualDisplayCoverageTop(t *testing.T) {
	virtual := winapi.Rect{Left: -1280, Top: -720, Right: 1920, Bottom: 1080}
	displays := []winapi.Rect{{Left: -1280, Top: -720, Right: 1920, Bottom: 1080}}
	windows := []CoverageWindow{
		{HWND: 1, Rect: winapi.Rect{Left: 100, Top: -1400, Right: 700, Bottom: -1200}},
	}
	got, err := PlanVirtualDisplayCoverage(virtual, displays, windows)
	if err != nil {
		t.Fatal(err)
	}
	want := winapi.Rect{Left: -1280, Top: -1400, Right: 1920, Bottom: -720}
	if got.Side != "top" || got.Monitor != want {
		t.Fatalf("plan = %+v, want top %+v", got, want)
	}
}

func TestPlanVirtualDisplayCoverageRejectsOverflowedInvertedWindowRect(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	// int32 subtraction in Rect.Empty wraps this inverted width to a
	// positive value. The planner must validate the edges in int64 instead.
	windows := []CoverageWindow{{
		HWND: 1,
		Rect: winapi.Rect{Left: 2147483640, Top: 0, Right: -2147483640, Bottom: 400},
	}}
	if _, err := PlanVirtualDisplayCoverage(virtual, []winapi.Rect{{Left: 0, Top: 0, Right: 1920, Bottom: 1080}}, windows); err == nil {
		t.Fatal("expected inverted rectangle to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageRejectsOverflowedVirtualScreen(t *testing.T) {
	virtual := winapi.Rect{Left: 2147483640, Top: 0, Right: -2147483640, Bottom: 1080}
	windows := []CoverageWindow{{HWND: 1, Rect: winapi.Rect{Left: 3000, Top: 0, Right: 3400, Bottom: 400}}}
	if _, err := PlanVirtualDisplayCoverage(virtual, nil, windows); err == nil {
		t.Fatal("expected overflowed virtual-screen rectangle to be rejected")
	}
}

func TestPlanVirtualDisplayCoverageRejectsInvalidActiveDisplay(t *testing.T) {
	virtual := winapi.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	displays := []winapi.Rect{{Left: 100, Top: 0, Right: -100, Bottom: 1080}}
	windows := []CoverageWindow{{HWND: 1, Rect: winapi.Rect{Left: 2200, Top: 0, Right: 2600, Bottom: 400}}}
	if _, err := PlanVirtualDisplayCoverage(virtual, displays, windows); err == nil {
		t.Fatal("expected invalid active-display rectangle to be rejected")
	}
}
