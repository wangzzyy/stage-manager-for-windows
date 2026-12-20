//go:build windows

package winapi

import (
	"os"
	"math"
	"time"
	"unsafe"
)

// WindowPlacementSnapshot is the native WINDOWPLACEMENT state captured before
// Windows changes a maximized or snapped window for a caption drag. The
// NormalPosition field remains in Win32 workspace coordinates.
type WindowPlacementSnapshot struct {
	Flags          uint32
	ShowCmd        uint32
	MinPosition    Point
	MaxPosition    Point
	NormalPosition Rect
}

type nativeWindowPlacement struct {
	Length         uint32
	Flags          uint32
	ShowCmd        uint32
	MinPosition    Point
	MaxPosition    Point
	NormalPosition Rect
}

// CaptureWindowPlacement reads the exact 44-byte Win32 WINDOWPLACEMENT ABI.
func CaptureWindowPlacement(h HWND) (WindowPlacementSnapshot, bool) {
	if !IsWindow(h) {
		return WindowPlacementSnapshot{}, false
	}
	wp := nativeWindowPlacement{Length: uint32(unsafe.Sizeof(nativeWindowPlacement{}))}
	if !boolCall(procGetWindowPlacement, uintptr(h), uintptr(unsafe.Pointer(&wp))) {
		return WindowPlacementSnapshot{}, false
	}
	return WindowPlacementSnapshot{
		Flags: wp.Flags, ShowCmd: wp.ShowCmd, MinPosition: wp.MinPosition,
		MaxPosition: wp.MaxPosition, NormalPosition: wp.NormalPosition,
	}, !wp.NormalPosition.Empty()
}

// SetWindowPlacementSnapshot applies a previously captured native placement.
func SetWindowPlacementSnapshot(h HWND, snapshot WindowPlacementSnapshot) (ok bool) {
	trace := os.Getenv("STAGEMANAGER_ZORDER_DEBUG") != ""
	previous, caller := HWND(0), ""
	if trace {
		previous, caller = PreviousWindow(h), zOrderCaller(2)
	}
	defer func() {
		if trace {
			traceZOrderMutation("SetWindowPlacement", caller, h, 0, snapshot.ShowCmd, ok, previous)
		}
	}()
	if !IsWindow(h) || snapshot.NormalPosition.Empty() {
		return false
	}
	wp := nativeWindowPlacement{
		Length: uint32(unsafe.Sizeof(nativeWindowPlacement{})),
		Flags: snapshot.Flags, ShowCmd: snapshot.ShowCmd,
		MinPosition: snapshot.MinPosition, MaxPosition: snapshot.MaxPosition,
		NormalPosition: snapshot.NormalPosition,
	}
	return boolCall(procSetWindowPlacement, uintptr(h), uintptr(unsafe.Pointer(&wp)))
}

// MaximizeNoActivate asks Windows to maximize without stealing foreground.
func MaximizeNoActivate(h HWND) {
	trace := os.Getenv("STAGEMANAGER_ZORDER_DEBUG") != ""
	previous, caller := HWND(0), ""
	if trace {
		previous, caller = PreviousWindow(h), zOrderCaller(2)
	}
	if IsWindow(h) {
		procShowWindowAsync.Call(uintptr(h), 3) // SW_SHOWMAXIMIZED
	}
	if trace {
		traceZOrderMutation("MaximizeNoActivate", caller, h, 0, 3, true, previous)
	}
}


// StartCaptionDrag resumes a pointer gesture as a native caption drag. The
// blocking non-client message runs away from the app's UI/event thread.
func StartCaptionDrag(h HWND, p Point) bool {
	const (
		wmNCLButtonDown = 0x00A1
		htCaption = 2
		mouseEventLeftDown = 0x0002
		mouseEventLeftUp = 0x0004
	)
	if !IsWindow(h) {
		return false
	}
	sendMessage := user32.NewProc("SendMessageW")
	mouseEvent := user32.NewProc("mouse_event")
	mouseEvent.Call(mouseEventLeftUp, 0, 0, 0, 0)
	time.Sleep(15 * time.Millisecond)
	mouseEvent.Call(mouseEventLeftDown, 0, 0, 0, 0)
	lparam := uintptr(uint32(uint16(p.X)) | uint32(uint16(p.Y))<<16)
	go sendMessage.Call(uintptr(h), wmNCLButtonDown, htCaption, lparam)
	return true
}


// ScaleFrameInsetsForDPI converts signed DWM frame insets between monitor DPI
// scales. Work-area dimensions are deliberately not used: an app bar or
// sidebar can change the work area without changing a window's non-client
// frame metrics.
func ScaleFrameInsetsForDPI(insets Rect, fromDPI, toDPI uint32) Rect {
	if fromDPI == 0 || toDPI == 0 || fromDPI == toDPI {
		return insets
	}
	scale := float64(toDPI) / float64(fromDPI)
	scaleEdge := func(v int32) int32 { return int32(math.Round(float64(v) * scale)) }
	return Rect{
		Left: scaleEdge(insets.Left), Top: scaleEdge(insets.Top),
		Right: scaleEdge(insets.Right), Bottom: scaleEdge(insets.Bottom),
	}
}
