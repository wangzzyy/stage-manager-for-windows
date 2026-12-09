package app

import (
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// logWindowDragState records a point-in-time native snapshot. Keep this
// intentionally verbose: it is diagnostic instrumentation for intermittent
// HWND presentation/restore flashes, not a user-facing status message.
func logWindowDragState(phase string, h winapi.HWND, session time.Time, saved *windowDragSnapshot) {
	now := time.Now()
	pid, pidOK := winapi.ProcessID(h)
	wp, wpOK := winapi.CaptureWindowPlacement(h)
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(winapi.FrameBounds(h)))
	cursor := winapi.Cursor()
	debugf("window-handoff phase=%s ts=%s session=%d elapsed=%s hwnd=%x valid=%v pid=%d pid_ok=%v class=%q title=%q foreground=%x cursor=(%d,%d) rect=%v frame=%v style=%08x exstyle=%08x zoomed=%v iconic=%v visible=%v cloaked=%v placement_ok=%v placement=%+v monitor=%q monitor_rect=%v work=%v saved=%+v",
		phase, now.Format(time.RFC3339Nano), session.UnixNano(), now.Sub(session),
		h, winapi.IsWindow(h), pid, pidOK, winapi.ClassName(h), winapi.Title(h),
		winapi.Foreground(), cursor.X, cursor.Y, winapi.WindowRect(h), winapi.FrameBounds(h),
		winapi.Style(h), winapi.ExStyle(h), winapi.IsZoomed(h), winapi.IsIconic(h), winapi.IsWindowVisible(h), winapi.IsCloaked(h),
		wpOK, wp, monitor.Device, monitor.Monitor, monitor.Work, saved)
}
