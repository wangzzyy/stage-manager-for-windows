//go:build windows

package parking

import (
	"errors"
	"fmt"
	"math"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// CoverageWindow is an immutable observation of a parked top-level window.
// Planning never changes the HWND or its rectangle.
type CoverageWindow struct {
	HWND winapi.HWND
	Rect winapi.Rect
}

// CoveragePlan is geometry only. It is not a DisplayConfig validation result
// and must never be applied without querying the actual active display paths.
type CoveragePlan struct {
	Side          string
	Monitor       winapi.Rect
	ParkedBounds  winapi.Rect
	WindowCount   int
}

// SnapshotCoverage captures the current parked HWND rectangles and active
// monitor rectangles. It is read-only: it does not call SetWindowPos, alter
// visibility/styles, or change the display topology.
type CoverageSnapshot struct {
	VirtualScreen winapi.Rect
	Displays      []winapi.Rect
	Windows       []CoverageWindow
}

func (s *Service) SnapshotCoverage() (CoverageSnapshot, error) {
	snapshot := CoverageSnapshot{VirtualScreen: winapi.VirtualScreen()}
	if !validCoverageRect(snapshot.VirtualScreen) {
		return CoverageSnapshot{}, errors.New("virtual screen is unavailable or invalid")
	}
	for i, monitor := range winapi.Monitors() {
		if !validCoverageRect(monitor.Monitor) {
			return CoverageSnapshot{}, fmt.Errorf("active display %d has an invalid rectangle", i)
		}
		snapshot.Displays = append(snapshot.Displays, monitor.Monitor)
	}
	if len(snapshot.Displays) == 0 {
		return CoverageSnapshot{}, errors.New("no active displays were enumerated")
	}
	for hwnd := range s.parked {
		if !winapi.IsWindow(hwnd) {
			continue
		}
		r := winapi.WindowRect(hwnd)
		if !validCoverageRect(r) {
			return CoverageSnapshot{}, fmt.Errorf("parked window %x has an unavailable or invalid rectangle", hwnd)
		}
		snapshot.Windows = append(snapshot.Windows, CoverageWindow{HWND: hwnd, Rect: r})
	}
	return snapshot, nil
}

// validCoverageRect checks dimensions in int64: winapi.Rect.Empty uses int32
// subtraction, which can overflow for malformed or extreme input coordinates.
func validCoverageRect(r winapi.Rect) bool {
	return int64(r.Right)-int64(r.Left) > 0 && int64(r.Bottom)-int64(r.Top) > 0
}

// PlanVirtualDisplayCoverage proposes one rectangular display attached to
// the current virtual-screen edge that contains every supplied parked HWND.
// It supports windows parked on one common side only. The result is a
// geometric proposal, not proof that Windows/IddCx accepts the topology.
func PlanVirtualDisplayCoverage(virtualScreen winapi.Rect, displays []winapi.Rect, windows []CoverageWindow) (CoveragePlan, error) {
	if !validCoverageRect(virtualScreen) {
		return CoveragePlan{}, errors.New("virtual screen is empty")
	}
	for i, display := range displays {
		if !validCoverageRect(display) {
			return CoveragePlan{}, fmt.Errorf("active display %d has an invalid rectangle", i)
		}
	}
	if len(windows) == 0 {
		return CoveragePlan{}, errors.New("no parked windows to cover")
	}

	var union winapi.Rect
	for i, window := range windows {
		if !validCoverageRect(window.Rect) {
			return CoveragePlan{}, fmt.Errorf("window %x has an invalid rectangle", window.HWND)
		}
		for _, display := range displays {
			if display.Intersects(window.Rect) {
				return CoveragePlan{}, fmt.Errorf("window %x still intersects an active display", window.HWND)
			}
		}
		if i == 0 {
			union = window.Rect
		} else {
			union.Left = min(union.Left, window.Rect.Left)
			union.Top = min(union.Top, window.Rect.Top)
			union.Right = max(union.Right, window.Rect.Right)
			union.Bottom = max(union.Bottom, window.Rect.Bottom)
		}
	}

	type candidate struct {
		side string
		rect winapi.Rect
		area int64
	}
	var candidates []candidate
	add := func(side string, r winapi.Rect) {
		if !validCoverageRect(r) {
			return
		}
		// Reject a proposal that would cover any currently active display.
		for _, display := range displays {
			if display.Intersects(r) {
				return
			}
		}
		w, h := int64(r.Right)-int64(r.Left), int64(r.Bottom)-int64(r.Top)
		if w > 0 && h > 0 && w <= math.MaxInt32 && h <= math.MaxInt32 && w*h > 0 {
			candidates = append(candidates, candidate{side: side, rect: r, area: w * h})
		}
	}

	// Each candidate touches one edge of the current virtual screen and
	// expands only far enough to include the union of parked HWND rectangles.
	if union.Left >= virtualScreen.Right {
		add("right", winapi.Rect{Left: virtualScreen.Right, Top: min(virtualScreen.Top, union.Top), Right: union.Right, Bottom: max(virtualScreen.Bottom, union.Bottom)})
	}
	if union.Right <= virtualScreen.Left {
		add("left", winapi.Rect{Left: union.Left, Top: min(virtualScreen.Top, union.Top), Right: virtualScreen.Left, Bottom: max(virtualScreen.Bottom, union.Bottom)})
	}
	if union.Top >= virtualScreen.Bottom {
		add("bottom", winapi.Rect{Left: min(virtualScreen.Left, union.Left), Top: virtualScreen.Bottom, Right: max(virtualScreen.Right, union.Right), Bottom: union.Bottom})
	}
	if union.Bottom <= virtualScreen.Top {
		add("top", winapi.Rect{Left: min(virtualScreen.Left, union.Left), Top: union.Top, Right: max(virtualScreen.Right, union.Right), Bottom: virtualScreen.Top})
	}
	if len(candidates) == 0 {
		return CoveragePlan{}, errors.New("parked windows are not all beyond the same virtual-screen edge")
	}

	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.area < best.area {
			best = c
		}
	}
	// Verify containment explicitly; this also protects the planner if the
	// candidate construction is changed later.
	for _, window := range windows {
		r := window.Rect
		if r.Left < best.rect.Left || r.Top < best.rect.Top || r.Right > best.rect.Right || r.Bottom > best.rect.Bottom {
			return CoveragePlan{}, fmt.Errorf("candidate on %s does not fully contain HWND %x", best.side, window.HWND)
		}
	}
	return CoveragePlan{Side: best.side, Monitor: best.rect, ParkedBounds: union, WindowCount: len(windows)}, nil
}
