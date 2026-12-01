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
