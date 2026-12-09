package app

import (
	"fmt"
	"log"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// visualTracef is the focused drag-to-card trace. It remains enabled by
// STAGEMANAGER_DEBUG while the older general debugf stream is gated separately.
func visualTracef(traceID, format string, args ...any) {
	if !debugOn {
		return
	}
	prefix := ""
	if traceID != "" {
		prefix = "visual[" + traceID + "] "
	}
	log.Printf(prefix+format, args...)
}

// visualTraceWindow records the native HWND as observed at a specific
// handoff boundary. Rect and Frame are both needed: their difference exposes
// non-client-frame and DPI changes that WindowRect alone can conceal.
func visualTraceWindow(a *App, traceID, phase string, h winapi.HWND) {
	if !debugOn || h == 0 {
		return
	}
	if !winapi.IsWindow(h) {
		visualTracef(traceID, "window phase=%s hwnd=%x valid=false", phase, h)
		return
	}
	r, frame := winapi.WindowRect(h), winapi.FrameBounds(h)
	p, placeOK := winapi.CaptureWindowPlacement(h)
	parked := false
	var home winapi.Rect
	if a != nil && a.park != nil {
		parked = a.park.IsParked(h)
		home, _ = a.park.Home(h)
	}
	visualTracef(traceID,
		"window phase=%s hwnd=%x rect=%v frame=%v visible=%t iconic=%t zoomed=%t snapped=%t hung=%t parked=%t parkHome=%v placement=%t/%#x/%d/%v dpi=%d monitor=%x at=%s",
		phase, h, r, frame, winapi.IsWindowVisible(h), winapi.IsIconic(h),
		winapi.IsZoomed(h), winapi.IsSnapped(h), winapi.IsHung(h), parked, home,
		placeOK, p.Flags, p.ShowCmd, p.NormalPosition, winapi.DpiForWindow(h),
		winapi.MonitorFromRect(frame), time.Now().Format("15:04:05.000000"))
}

// visualTraceLayer records both the full-display overlay HWND and its
// compositor geometry, plus the card suppression/presentation handshake.
func visualTraceLayer(traceID, phase string, l *layer, h winapi.HWND, p pose, progress float64) {
	if !debugOn || l == nil {
		return
	}
	layerRect := winapi.WindowRect(l.hwnd)
	underRect := winapi.WindowRect(l.uhwnd)
	card := (*cardState)(nil)
	if l.landing != nil && l.landing.d != nil {
		card = l.landing.d.card(l.landing.key)
	}
	visualTracef(traceID,
		"overlay phase=%s display=%s layerHwnd=%x layerVisible=%t layerShown=%t layerRect=%v logicalRect=%v low=%t underHwnd=%x underVisible=%t underRect=%v landing=%t sourceHwnd=%x pose={x=%.1f y=%.1f w=%.1f h=%.1f tilt=%.3f} progress=%.3f cardLayer=%t cardPresented=%t cardAnimating=%t",
		phase, l.name, l.hwnd, winapi.IsWindowVisible(l.hwnd), l.shown, layerRect,
		l.rect, l.low, l.uhwnd, winapi.IsWindowVisible(l.uhwnd), underRect,
		l.landing != nil, h, p.x, p.y, p.w, p.h, p.tilt, progress,
		card != nil && card.externalLayer, card != nil && card.externalPresented,
		card != nil && card.externalAnimating)
}

var _ = fmt.Sprintf
