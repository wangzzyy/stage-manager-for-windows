package app

import (
	"fmt"
	"time"
	"github.com/e1roy/stage_manager_for_windows/internal/parking"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)


// windowStateTraceKey is a compact fingerprint used to suppress duplicate
// diagnostics. It is checked on every stateful drag callback, so even brief
// changes are observed without logging every pointer movement.
func windowStateTraceKey(h winapi.HWND) string {
	if h == 0 || !winapi.IsWindow(h) {
		return "invalid"
	}
	r, frame := winapi.WindowRect(h), winapi.FrameBounds(h)
	p, placementOK := winapi.CaptureWindowPlacement(h)
	return fmt.Sprintf("rect=%v frame=%v visible=%t iconic=%t zoomed=%t snapped=%t placementOK=%t flags=%#x show=%d normal=%v min=%v max=%v dpi=%d monitor=%v",
		r, frame, winapi.IsWindowVisible(h), winapi.IsIconic(h), winapi.IsZoomed(h), winapi.IsSnapped(h),
		placementOK, p.Flags, p.ShowCmd, p.NormalPosition, p.MinPosition, p.MaxPosition,
		winapi.DpiForWindow(h), winapi.MonitorFromRect(frame))
}

func traceWindowState(phase string, h winapi.HWND, snapshot *windowDragState) {
	if !debugOn || h == 0 { return }
	if !winapi.IsWindow(h) { debugf("window-trace phase=%s hwnd=%x valid=false", phase, h); return }
	rect, frame := winapi.WindowRect(h), winapi.FrameBounds(h)
	placement, placementOK := winapi.CaptureWindowPlacement(h)
	normal, normalOK := winapi.NormalRect(h)
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(frame))
	pid, tid := winapi.ProcessID(h)
	mode := -1 // Unknown when tracing a restore after the parking snapshot was consumed.
	snapshotText := "none"
	if snapshot != nil {
		mode = int(snapshot.mode)
		snapshotText = fmt.Sprintf("origRect=%v origFrame=%v normal=%v restore=%v snap=%v fullscreenNormal=%v fullscreenFrame=%v snapshotPlacementValid=%v snapshotPlacement={flags:%#x show:%d normal:%v} monitor={%s work:%v dpi:%d}", snapshot.OriginalRect, snapshot.OriginalFrame, snapshot.NormalRect, snapshot.RestoreRect, snapshot.SnapRect, snapshot.FullscreenNormal, snapshot.FullscreenFrame, snapshot.PlacementValid, snapshot.Placement.Flags, snapshot.Placement.ShowCmd, snapshot.Placement.NormalPosition, snapshot.MonitorDevice, snapshot.MonitorWork, snapshot.MonitorDPI)
	}
	debugf("window-trace phase=%s hwnd=%x pid=%d tid=%d title=%q class=%q mode=%d rect=%v size=%dx%d frame=%v frameSize=%dx%d visible=%v iconic=%v zoomed=%v snapped=%v hung=%v dpi=%d monitor=%q work=%v monitorRect=%v placementOK=%v placement={flags:%#x show:%d normal:%v min:%v max:%v} normalOK=%v normalRect=%v style=%#x exStyle=%#x foreground=%x cursor=%v snapshot={%s}",
		phase, h, pid, tid, winapi.Title(h), winapi.ClassName(h), mode, rect, rect.W(), rect.H(), frame, frame.W(), frame.H(), winapi.IsWindowVisible(h), winapi.IsIconic(h), winapi.IsZoomed(h), winapi.IsSnapped(h), winapi.IsHung(h), winapi.DpiForWindow(h), monitor.Device, monitor.Work, monitor.Monitor, placementOK, placement.Flags, placement.ShowCmd, placement.NormalPosition, placement.MinPosition, placement.MaxPosition, normalOK, normal, winapi.Style(h), winapi.ExStyle(h), winapi.Foreground(), winapi.Cursor(), snapshotText)
}

type dragWindowMode uint8

const (
	dragWindowNormal dragWindowMode = iota
	dragWindowMaximized
	dragWindowSnapped
	dragWindowFullscreen
)

// windowDragState is the immutable pre-drag snapshot plus the native state
// changes Windows may apply inside its modal move/size loop. Maximized and
// snapped windows deliberately share one mode-driven drag path; the mode is
// only needed to capture and reconstruct their different final states.
type windowDragState struct {
	mode dragWindowMode

	OriginalRect  winapi.Rect
	OriginalFrame winapi.Rect
	NormalRect    winapi.Rect
	RestoreRect   winapi.Rect
	Placement     winapi.WindowPlacementSnapshot
	PlacementValid bool

	SnapRect        winapi.Rect
	FullscreenNormal winapi.Rect
	FullscreenFrame  winapi.Rect
	NativeRestarted  bool
	MonitorDevice    string
	MonitorWork      winapi.Rect
	MonitorDPI       uint32
}

func captureWindowDragState(h winapi.HWND) windowDragState {
	// Read the geometry and native state flags first. Windows can restore a
	// maximized window as soon as its caption enters the modal move loop, so
	// querying placement only after the geometry can otherwise combine the
	// pre-restore rectangle with post-restore flags and misclassify the drag.
	originalRect := winapi.WindowRect(h)
	originalFrame := winapi.FrameBounds(h)
	initialStyle := winapi.Style(h)
	initialZoomed := winapi.IsZoomed(h)
	initialSnapped := winapi.IsSnapped(h)
	initialIconic := winapi.IsIconic(h)
	initialPlacement, initialPlacementOK := winapi.CaptureWindowPlacement(h)

	s := windowDragState{OriginalRect: originalRect, OriginalFrame: originalFrame}
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(s.OriginalFrame))
	s.MonitorDevice, s.MonitorWork, s.MonitorDPI = monitor.Device, monitor.Work, monitor.DPI
	if initialPlacementOK {
		s.Placement, s.PlacementValid = initialPlacement, true
	}
	if r, ok := winapi.NormalRect(h); ok {
		s.NormalRect = r
	}

	if normal, frame, ok := winapi.FullscreenRestoreRect(h); ok {
		s.mode, s.FullscreenNormal, s.FullscreenFrame = dragWindowFullscreen, normal, frame
		s.RestoreRect = normal
	} else {
		maximized := initialZoomed
		if s.PlacementValid {
			maximized = maximized || s.Placement.ShowCmd == 3 || s.Placement.Flags&0x2 != 0
		}
		// If Windows normalized the HWND between the first geometry read and
		// the state queries, IsZoomed and WINDOWPLACEMENT may already describe
		// the restored window. A captioned, resizable frame exactly matching
		// its monitor is the pre-normalization geometry of a maximized window
		// (borderless fullscreen was handled above).
		const (
			wsMaximize  = 0x01000000
			wsCaption   = 0x00C00000
			wsThickFrame = 0x00040000
		)
		maximizedFrame := !s.OriginalFrame.Empty() &&
			s.OriginalFrame == monitor.Monitor &&
			initialStyle&wsCaption == wsCaption &&
			initialStyle&wsThickFrame != 0
		maximized = maximized || initialStyle&wsMaximize != 0 || maximizedFrame

		switch {
		case maximized:
			// When the OS has already restored the window, use its fresh normal
			// placement as the maximize restore target. Keep the original
			// maximized frame separately for the card flight and final display.
			currentRect := winapi.WindowRect(h)
			if !initialZoomed && currentRect != s.OriginalRect {
				if p, ok := winapi.CaptureWindowPlacement(h); ok {
					s.Placement, s.PlacementValid = p, true
				}
				if r, ok := winapi.NormalRect(h); ok && !r.Empty() {
					s.NormalRect = r
				}
				if (s.NormalRect.Empty() || s.NormalRect == s.OriginalRect) && !currentRect.Empty() {
					s.NormalRect = currentRect
				}
			}
			if s.NormalRect.Empty() {
				s.NormalRect = s.OriginalRect
			}
			s.mode, s.RestoreRect = dragWindowMaximized, s.NormalRect
		case !initialIconic && initialSnapped:
			s.mode, s.SnapRect, s.RestoreRect = dragWindowSnapped, s.OriginalRect, s.OriginalRect
		}
	}
	return s
}

func (s windowDragState) isMaximizedOrSnapped() bool {
	return s.mode == dragWindowMaximized || s.mode == dragWindowSnapped
}

func (s windowDragState) isStateful() bool {
	return s.mode != dragWindowNormal
}

func (s windowDragState) needsTransitionSuppression() bool {
	return s.isMaximizedOrSnapped()
}

func (s windowDragState) homeRect() winapi.Rect {
	if !s.RestoreRect.Empty() {
		return s.RestoreRect
	}
	return s.OriginalRect
}

// restoreFrameFor is the final visible frame after the saved state is restored.
// It is deliberately distinct from homeRect: maximized windows are parked at
// their normal rectangle but their card flight lands at the maximized frame.
func (s windowDragState) restoreFrameFor(home winapi.Rect, target *display) winapi.Rect {
	switch s.mode {
	case dragWindowMaximized:
		if target != nil && target.mon.Device != s.MonitorDevice && !s.MonitorWork.Empty() {
			return scaleRectBetweenWorkAreas(s.OriginalFrame, s.MonitorWork, target.mon.Work)
		}
		return s.OriginalFrame
	case dragWindowSnapped:
		if target != nil && target.mon.Device != s.MonitorDevice && !s.MonitorWork.Empty() {
			return scaleRectBetweenWorkAreas(s.OriginalFrame, s.MonitorWork, target.mon.Work)
		}
		snap := s.snapRectFor(home, target)
		return s.OriginalFrame.Offset(snap.Left-s.SnapRect.Left, snap.Top-s.SnapRect.Top)
	case dragWindowFullscreen:
		if target != nil && target.mon.Device != s.MonitorDevice {
			return target.mon.Monitor
		}
		return s.FullscreenFrame
	}
	return s.OriginalFrame
}

// placementFor keeps the saved normal rectangle on the destination monitor
// when a stateful window is dragged across displays.
func (s windowDragState) placementFor(h winapi.HWND, target *display) winapi.WindowPlacementSnapshot {
	if !s.PlacementValid || target == nil || target.mon.Device == s.MonitorDevice ||
		s.NormalRect.Empty() || s.MonitorWork.Empty() {
		return s.Placement
	}
	normal := scaleRectBetweenWorkAreas(s.NormalRect, s.MonitorWork, target.mon.Work)
	return winapi.PlacementAtScreenRect(s.Placement, normal, target.mon, winapi.ExStyle(h)&winapi.WsExToolWindow != 0)
}

// restartFullscreenDrag normalizes a borderless fullscreen window, then
// starts a native caption loop. Maximized and snapped windows deliberately
// stay in Windows' original caption loop; restarting those loses the first drag.
func (a *App) restartFullscreenDrag(g *drag, rect winapi.Rect) bool {
	if g != nil { traceWindowState("fullscreen-restart-before", g.h, &g.state) }
	if g == nil || rect.Empty() || g.state.NativeRestarted {
		return false
	}
	cursor := winapi.Cursor()
	if !winapi.CancelMoveSize(g.h) {
		debugf("fullscreen drag %x: native move loop did not end; HWND left untouched", g.h)
		return false
	}
	if !winapi.SetWindowPos(g.h, 0, rect.Left, rect.Top, rect.W(), rect.H(),
		winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged) ||
		!winapi.StartCaptionDrag(g.h, cursor) {
		winapi.SetWindowPos(g.h, 0, g.state.FullscreenFrame.Left, g.state.FullscreenFrame.Top,
			g.state.FullscreenFrame.W(), g.state.FullscreenFrame.H(),
			winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged)
		if g.transitionsDisabled {
			winapi.SetTransitionsDisabled(g.h, false)
		}
		a.media.setDragging(g.h, false)
		a.drag = nil
		debugf("fullscreen drag %x: restart failed; restored the captured window state", g.h)
		return false
	}
	g.state.NativeRestarted = true
	g.restartPending = true
	debugf("fullscreen drag %x: restarted caption-drag session at %v", g.h, rect)
	return true
}

func (s windowDragState) snapRectFor(home winapi.Rect, target *display) winapi.Rect {
	if target != nil && target.mon.Device != s.MonitorDevice && !s.MonitorWork.Empty() && !s.SnapRect.Empty() {
		return scaleRectBetweenWorkAreas(s.SnapRect, s.MonitorWork, target.mon.Work)
	}
	// The saved snap cell is already in screen coordinates. Do not translate
	// it by the transient restored drag rectangle; that rectangle is only
	// used to restart the native caption loop.
	return s.SnapRect
}

func scaleRectBetweenWorkAreas(r, from, to winapi.Rect) winapi.Rect {
	if r.Empty() || from.Empty() || to.Empty() {
		return r
	}
	scale := func(v, start, oldSize, newStart, newSize int32) int32 {
		return newStart + int32(int64(v-start)*int64(newSize)/int64(oldSize))
	}
	return winapi.Rect{
		Left: scale(r.Left, from.Left, from.W(), to.Left, to.W()),
		Top: scale(r.Top, from.Top, from.H(), to.Top, to.H()),
		Right: scale(r.Right, from.Left, from.W(), to.Left, to.W()),
		Bottom: scale(r.Bottom, from.Top, from.H(), to.Top, to.H()),
	}
}

func (s windowDragState) parkingRestoreMode() parking.RestoreMode {
	switch s.mode {
	case dragWindowMaximized:
		return parking.RestoreModeMaximized
	case dragWindowSnapped:
		return parking.RestoreModeSnapped
	case dragWindowFullscreen:
		return parking.RestoreModeFullscreen
	default:
		return 0
	}
}

func (a *App) rememberDragRestore(h winapi.HWND, state windowDragState, home winapi.Rect, target *display) {
	mode := state.parkingRestoreMode()
	if mode == 0 {
		return
	}
	var rect winapi.Rect
	switch state.mode {
	case dragWindowSnapped:
		rect = state.snapRectFor(home, target)
	case dragWindowFullscreen:
		rect = state.restoreFrameFor(home, target)
	}
	a.park.RestoreWindowState(h, mode, state.placementFor(h, target),
		state.PlacementValid, rect, state.restoreFrameFor(home, target))
	if state.isMaximizedOrSnapped() {
		a.park.Protect(h)
	}
}

func (a *App) restoreDragStateNow(h winapi.HWND, state windowDragState, home winapi.Rect, target *display) {
	traceWindowState("restore-drag-state-before", h, &state)
	defer traceWindowState("restore-drag-state-after", h, &state)
	switch state.mode {
	case dragWindowMaximized:
		placement := state.placementFor(h, target)
		if state.PlacementValid && winapi.ShowMaximizedPlacementNoActivate(h, placement) {
			return
		}
		// Preserve the captured normal placement whenever possible. If the
		// native placement cannot be applied, at least maximize from the
		// recorded normal-size home rectangle rather than leave a restored
		// intermediate drag frame on screen.
		applied := false
		if state.PlacementValid {
			normal := placement
			normal.ShowCmd = 1
			applied = winapi.SetWindowPlacementSnapshot(h, normal)
		}
		if !applied {
			winapi.SetWindowPos(h, 0, home.Left, home.Top, home.W(), home.H(),
				winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpShowWindow)
		}
		winapi.MaximizeNoActivate(h)
		deadline := time.Now().Add(750 * time.Millisecond)
		for time.Now().Before(deadline) {
			current, valid := winapi.CaptureWindowPlacement(h)
			placementOK := !state.PlacementValid || (valid && current.NormalPosition == placement.NormalPosition)
			if winapi.IsZoomed(h) && placementOK { return }
			time.Sleep(10 * time.Millisecond)
		}
		debugf("drag restore %x: maximized placement did not settle at %v", h, placement.NormalPosition)
	case dragWindowSnapped:
		r := state.snapRectFor(home, target)
		if !winapi.OnAnyMonitor(r) {
			r = winapi.FitOnScreen(r)
		}
		placement := state.placementFor(h, target)
		restored := false
		if state.PlacementValid {
			restored = winapi.ShowSnappedPlacementNoActivate(h, placement, r)
		}
		if !restored { restored = winapi.ShowSnappedRectNoActivate(h, r) }
		if !restored { debugf("drag restore %x: snapped rectangle %v could not be applied", h, r) }
	case dragWindowFullscreen:
		r := state.FullscreenFrame
		if target != nil && target.mon.Device != state.MonitorDevice {
			r = target.mon.Monitor
		}
		if !winapi.OnAnyMonitor(r) {
			r = winapi.FitOnScreen(r)
		}
		if !winapi.ShowFullscreenRectNoActivate(h, r) {
			debugf("drag restore %x: fullscreen rectangle %v could not be applied", h, r)
		}
	}
}
