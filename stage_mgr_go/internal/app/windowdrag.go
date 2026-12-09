package app

import (
	"github.com/e1roy/stage_manager_for_windows/internal/parking"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

type windowDragMode uint8

const (
	windowDragNormal windowDragMode = iota
	windowDragMaximized
	windowDragSnapped
	windowDragFullscreen
)

// windowDragSnapshot is immutable for the lifetime of one native drag.
// Geometry used for the card home is deliberately separate from the live
// frame used as the flight origin.
type windowDragSnapshot struct {
	mode windowDragMode
	frame winapi.Rect
	home winapi.Rect
	snap winapi.Rect
	placement winapi.WindowPlacementSnapshot
	placementValid bool
	monitor winapi.Monitor
	toolWindow bool
}

func captureWindowDragSnapshot(h winapi.HWND) windowDragSnapshot {
	s := windowDragSnapshot{
		frame: winapi.FrameBounds(h),
		monitor: winapi.MonitorInfo(winapi.MonitorFromRect(winapi.FrameBounds(h))),
		toolWindow: winapi.ExStyle(h)&winapi.WsExToolWindow != 0,
	}
	s.placement, s.placementValid = winapi.CaptureWindowPlacement(h)
	if s.placementValid {
		s.home = placementScreenRect(s.placement.NormalPosition, s.monitor, s.toolWindow)
	}
	if s.home.Empty() {
		s.home = winapi.WindowRect(h)
	}
	style := winapi.Style(h)
	const (
		wsMaximize = 0x01000000
		wsCaption = 0x00C00000
		wsThickFrame = 0x00040000
	)
	fullscreen := frameCovers(s.frame, s.monitor.Monitor) && style&wsCaption == 0
	maximized := winapi.IsZoomed(h) || style&wsMaximize != 0 ||
		(s.placementValid && s.placement.ShowCmd == 3)
	switch {
	case fullscreen:
		s.mode = windowDragFullscreen
		s.frame = s.monitor.Monitor
	case maximized || (frameCovers(s.frame, s.monitor.Monitor) && style&wsCaption == wsCaption && style&wsThickFrame != 0):
		s.mode = windowDragMaximized
		if !s.monitor.Work.Empty() {
			s.frame = s.monitor.Work
		}
	case snappedFrame(s.frame, s.monitor.Work):
		s.mode, s.snap = windowDragSnapped, s.frame
	default:
		s.mode = windowDragNormal
	}
	return s
}

func (s windowDragSnapshot) stateful() bool { return s.mode != windowDragNormal }

func placementScreenRect(r winapi.Rect, m winapi.Monitor, toolWindow bool) winapi.Rect {
	if !toolWindow {
		r = r.Offset(m.Work.Left-m.Monitor.Left, m.Work.Top-m.Monitor.Top)
	}
	return r
}

func placementWorkspaceRect(r winapi.Rect, m winapi.Monitor, toolWindow bool) winapi.Rect {
	if !toolWindow {
		r = r.Offset(m.Monitor.Left-m.Work.Left, m.Monitor.Top-m.Work.Top)
	}
	return r
}

func frameCovers(frame, monitor winapi.Rect) bool {
	if frame.Empty() || monitor.Empty() {
		return false
	}
	const tolerance int32 = 3
	near := func(a, b int32) bool { d := a-b; if d < 0 { d = -d }; return d <= tolerance }
	return near(frame.Left, monitor.Left) && near(frame.Top, monitor.Top) &&
		near(frame.Right, monitor.Right) && near(frame.Bottom, monitor.Bottom)
}

// snappedFrame recognizes the geometry Windows uses for common Snap Layout
// cells. It intentionally does not claim to recover Snap Group membership.
func snappedFrame(r, work winapi.Rect) bool {
	if r.Empty() || work.Empty() {
		return false
	}
	const tolerance int32 = 24
	onGrid := func(v, start, size int32) bool {
		for _, f := range [][2]int32{{0,1},{1,4},{1,3},{1,2},{2,3},{3,4},{1,1}} {
			edge := start + size*f[0]/f[1]
			d := v-edge
			if d < 0 { d = -d }
			if d <= tolerance { return true }
		}
		return false
	}
	if !onGrid(r.Left, work.Left, work.W()) || !onGrid(r.Right, work.Left, work.W()) ||
		!onGrid(r.Top, work.Top, work.H()) || !onGrid(r.Bottom, work.Top, work.H()) {
		return false
	}
	fullWidth := windowDragAbs32(r.Left-work.Left) <= tolerance && windowDragAbs32(r.Right-work.Right) <= tolerance
	fullHeight := windowDragAbs32(r.Top-work.Top) <= tolerance && windowDragAbs32(r.Bottom-work.Bottom) <= tolerance
	return !fullWidth || !fullHeight
}

func windowDragAbs32(v int32) int32 { if v < 0 { return -v }; return v }

func scaleDragRect(r, from, to winapi.Rect) winapi.Rect {
	if r.Empty() || from.Empty() || to.Empty() {
		return r
	}
	scaleX := float64(to.W()) / float64(from.W())
	scaleY := float64(to.H()) / float64(from.H())
	left := to.Left + int32(float64(r.Left-from.Left)*scaleX)
	top := to.Top + int32(float64(r.Top-from.Top)*scaleY)
	width := max(int32(1), int32(float64(r.W())*scaleX))
	height := max(int32(1), int32(float64(r.H())*scaleY))
	return winapi.Rect{Left:left, Top:top, Right:left+width, Bottom:top+height}
}

// onDisplay adapts saved normal and visible geometry to a destination display.
func (s windowDragSnapshot) onDisplay(target winapi.Monitor) windowDragSnapshot {
	if target.Device == "" || s.monitor.Device == "" || target.Device == s.monitor.Device {
		return s
	}
	sourceWork := s.monitor.Work
	if sourceWork.Empty() { sourceWork = s.monitor.Monitor }
	targetWork := target.Work
	if targetWork.Empty() { targetWork = target.Monitor }
	out := s
	out.home = scaleDragRect(s.home, sourceWork, targetWork)
	switch s.mode {
	case windowDragMaximized:
		out.frame = target.Work
		if out.frame.Empty() {
			out.frame = target.Monitor
		}
	case windowDragFullscreen:
		out.frame = target.Monitor
	case windowDragSnapped:
		out.frame = scaleDragRect(s.frame, sourceWork, targetWork)
		out.snap = out.frame
	}
	if out.placementValid {
		out.placement.NormalPosition = placementWorkspaceRect(out.home, target, out.toolWindow)
	}
	out.monitor = target
	return out
}

// restore reapplies the saved native mode only after the card's return flight
// has landed and the real HWND has been brought home.
func (s windowDragSnapshot) restore(h winapi.HWND) bool {
	if !winapi.IsWindow(h) || !s.stateful() {
		return false
	}
	placement := s.placement
	if s.placementValid {
		placement.ShowCmd = 1 // SW_SHOWNORMAL
		if !winapi.SetWindowPlacementSnapshot(h, placement) {
			return false
		}
	}
	switch s.mode {
	case windowDragMaximized:
		if s.placementValid {
			placement.ShowCmd = 3
			if !winapi.SetWindowPlacementSnapshot(h, placement) {
				return false
			}
		}
		winapi.MaximizeNoActivate(h)
		return true
	case windowDragSnapped:
		if s.snap.Empty() { return false }
		return winapi.SetWindowPos(h, 0, s.snap.Left, s.snap.Top, s.snap.W(), s.snap.H(),
			winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged|winapi.SwpShowWindow)
	case windowDragFullscreen:
		if s.frame.Empty() { return false }
		return winapi.SetWindowPos(h, 0, s.frame.Left, s.frame.Top, s.frame.W(), s.frame.H(),
			winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged|winapi.SwpShowWindow)
	}
	return false
}

func (s windowDragSnapshot) parkingState() parking.RestoreState {
	state := parking.RestoreState{
		Placement: s.placement,
		PlacementValid: s.placementValid,
		Frame: s.frame,
		Work: s.monitor.Work,
		Monitor: s.monitor.Monitor,
		ToolWindow: s.toolWindow,
	}
	switch s.mode {
	case windowDragMaximized:
		state.Mode = parking.RestoreModeMaximized
	case windowDragSnapped:
		state.Mode = parking.RestoreModeSnapped
		state.Rect = s.snap
	case windowDragFullscreen:
		state.Mode = parking.RestoreModeFullscreen
	}
	return state
}
