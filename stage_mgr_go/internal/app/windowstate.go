package app

import "github.com/e1roy/stage_manager_for_windows/internal/winapi"

// windowDragState is the immutable pre-drag snapshot plus the native state
// changes Windows may apply inside its modal move/size loop. The flags are
// independent rather than mutually-exclusive window modes.
type windowDragState struct {
	OriginalRect winapi.Rect
	OriginalFrame winapi.Rect
	NormalRect winapi.Rect
	Placement winapi.WindowPlacementSnapshot
	PlacementValid bool

	SnapRect winapi.Rect
	FullscreenNormal winapi.Rect
	FullscreenFrame winapi.Rect
	WasMaximized bool
	WasSnapped bool
	WasFullscreen bool
	NativeRestarted bool
	RestoredRect winapi.Rect
	MonitorDevice string
	MonitorWork winapi.Rect
	MonitorDPI uint32
}

func captureWindowDragState(h winapi.HWND) windowDragState {
	s := windowDragState{OriginalRect:winapi.WindowRect(h), OriginalFrame:winapi.FrameBounds(h)}
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(s.OriginalFrame))
	s.MonitorDevice, s.MonitorWork, s.MonitorDPI = monitor.Device, monitor.Work, monitor.DPI
	s.WasMaximized = winapi.IsZoomed(h)
	if p, ok := winapi.CaptureWindowPlacement(h); ok {
		s.Placement, s.PlacementValid = p, true
		s.WasMaximized = s.WasMaximized || p.ShowCmd == 3 || p.Flags&0x2 != 0
	}
	if r, ok := winapi.NormalRect(h); ok { s.NormalRect = r }
	if normal, frame, ok := winapi.FullscreenRestoreRect(h); ok {
		s.WasFullscreen, s.FullscreenNormal, s.FullscreenFrame = true, normal, frame
	}
	if !s.WasMaximized && !s.WasFullscreen && !winapi.IsIconic(h) {
		s.WasSnapped = winapi.IsSnapped(h)
		if s.WasSnapped { s.SnapRect = s.OriginalRect }
	}
	return s
}

func (s windowDragState) homeRect() winapi.Rect {
	switch {
	case s.WasMaximized:
		if !s.RestoredRect.Empty() { return s.RestoredRect }
		if !s.NormalRect.Empty() { return s.NormalRect }
	case s.WasSnapped:
		if !s.SnapRect.Empty() { return s.SnapRect }
	case s.WasFullscreen:
		if !s.FullscreenNormal.Empty() { return s.FullscreenNormal }
	}
	return s.OriginalRect
}

// restartNativeDrag normalizes a stateful window and starts a fresh native
// caption loop. Maximized and borderless-fullscreen windows use this same
// gesture transition, then rejoin the shared tracking and handoff path.
func (a *App) restartNativeDrag(g *drag, rect winapi.Rect, reason string) bool {
	if g == nil || rect.Empty() || g.state.NativeRestarted { return false }
	cursor := winapi.Cursor()
	if !winapi.CancelMoveSize(g.h) {
		debugf("%s drag %x: native move loop did not end; HWND left untouched",reason,g.h)
		return false
	}
	if !winapi.SetWindowPos(g.h,0,rect.Left,rect.Top,rect.W(),rect.H(),
		winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged) ||
		!winapi.StartCaptionDrag(g.h,cursor) {
		if g.state.WasFullscreen {
			winapi.SetWindowPos(g.h,0,g.state.FullscreenFrame.Left,g.state.FullscreenFrame.Top,
				g.state.FullscreenFrame.W(),g.state.FullscreenFrame.H(),
				winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged)
		}
		if g.transitionsDisabled { winapi.SetTransitionsDisabled(g.h,false) }
		a.drag=nil
		debugf("%s drag %x: restart failed; left the real HWND visible",reason,g.h)
		return false
	}
	g.state.NativeRestarted = true
	g.restartPending = true
	debugf("%s drag %x: restarted shared caption-drag session at %v",reason,g.h,rect)
	return true
}

func (s windowDragState) snapRectFor(home winapi.Rect, target *display) winapi.Rect {
	if target != nil && target.mon.Device != s.MonitorDevice && !s.MonitorWork.Empty() && !s.SnapRect.Empty() {
		return scaleRectBetweenWorkAreas(s.SnapRect, s.MonitorWork, target.mon.Work)
	}
	return s.SnapRect.Offset(home.Left-s.SnapRect.Left, home.Top-s.SnapRect.Top)
}

func scaleRectBetweenWorkAreas(r, from, to winapi.Rect) winapi.Rect {
	if r.Empty() || from.Empty() || to.Empty() { return r }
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

func (a *App) rememberDragRestore(h winapi.HWND, state windowDragState, home winapi.Rect, target *display) {
	switch {
	case state.WasMaximized:
		a.park.RestoreMaximized(h, state.Placement, state.PlacementValid)
		a.park.Protect(h)
	case state.WasSnapped:
		a.park.RestoreSnapped(h, state.Placement, state.PlacementValid, state.snapRectFor(home, target))
		a.park.Protect(h)
	case state.WasFullscreen:
		r := state.FullscreenFrame
		if target != nil && target.mon.Device != state.MonitorDevice { r = target.mon.Monitor }
		a.park.RestoreFullscreen(h, r)
	}
}

func (a *App) restoreDragStateNow(h winapi.HWND, state windowDragState, home winapi.Rect, target *display) {
	switch {
	case state.WasMaximized:
		if state.PlacementValid { winapi.ShowMaximizedPlacementNoActivate(h, state.Placement) } else { winapi.MaximizeNoActivate(h) }
	case state.WasSnapped:
		r := state.snapRectFor(home, target)
		if !winapi.OnAnyMonitor(r) { r = winapi.FitOnScreen(r) }
		if state.PlacementValid { winapi.ShowSnappedPlacementNoActivate(h, state.Placement, r) } else { winapi.ShowSnappedRectNoActivate(h, r) }
	case state.WasFullscreen:
		r := state.FullscreenFrame
		if target != nil && target.mon.Device != state.MonitorDevice { r = target.mon.Monitor }
		if !winapi.OnAnyMonitor(r) { r = winapi.FitOnScreen(r) }
		winapi.ShowFullscreenRectNoActivate(h, r)
	}
}
