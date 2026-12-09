//go:build windows

package winapi

import (
	"syscall"
	"time"
)

var (
	procSendMessageWDrag = syscall.NewLazyDLL("user32.dll").NewProc("SendMessageW")
	procMouseEventDrag = syscall.NewLazyDLL("user32.dll").NewProc("mouse_event")
)

// FullscreenRestoreRect recognizes a borderless window covering its monitor
// and returns its saved normal rectangle and original fullscreen frame.
func FullscreenRestoreRect(h HWND) (normal, frame Rect, ok bool) {
	if !IsWindow(h) || IsIconic(h) || IsZoomed(h) || Style(h)&WsCaption != 0 {
		return Rect{}, Rect{}, false
	}
	frame = FrameBounds(h)
	if frame.Empty() { return Rect{}, Rect{}, false }
	monitor := MonitorInfo(MonitorFromRect(frame)).Monitor
	const tolerance int32 = 2
	near := func(a,b int32) bool { d:=a-b; if d<0 { d=-d }; return d<=tolerance }
	if !near(frame.Left,monitor.Left) || !near(frame.Top,monitor.Top) ||
		!near(frame.Right,monitor.Right) || !near(frame.Bottom,monitor.Bottom) {
		return Rect{}, Rect{}, false
	}
	normal, ok = NormalRect(h)
	if !ok || normal.Empty() || (normal.W() >= frame.W()-4 && normal.H() >= frame.H()-4) {
		return Rect{}, Rect{}, false
	}
	return normal, frame, true
}

// StartCaptionDrag resumes the pointer gesture as a native caption drag.
// The blocking WM_NCLBUTTONDOWN is sent on a separate goroutine.
func StartCaptionDrag(h HWND, p Point) bool {
	const (
		wmNCLButtonDown = 0x00A1
		htCaption = 2
		mouseeventfLeftDown = 0x0002
		mouseeventfLeftUp = 0x0004
	)
	if !IsWindow(h) { return false }
	procMouseEventDrag.Call(mouseeventfLeftUp,0,0,0,0)
	time.Sleep(15*time.Millisecond)
	procMouseEventDrag.Call(mouseeventfLeftDown,0,0,0,0)
	lparam := uintptr(uint32(uint16(p.X)) | uint32(uint16(p.Y))<<16)
	go procSendMessageWDrag.Call(uintptr(h),wmNCLButtonDown,htCaption,lparam)
	return true
}
