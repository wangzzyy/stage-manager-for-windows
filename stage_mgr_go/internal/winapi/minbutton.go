//go:build windows

package winapi

import (
	"log"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	whMouseLL = 14
	wmLButtonDown = 0x0201
	wmLButtonUp = 0x0202
	wmMouseMove = 0x0200
	wmNcHitTest = 0x0084
	wmGetTitleBarInfoEx = 0x033F
	dwmwaCaptionButtonBounds = 5
	htMinButton = 8
	stateSystemUnavailable = 0x00000001
	stateSystemInvisible = 0x00008000
	stateSystemOffscreen = 0x00010000
	llmhfInjected = 0x1
	minBand = 64
	minAsk = 50
)

type msllHookStruct struct { Pt Point; Data uint32; Flags uint32; Time uint32; Extra uintptr }

type titleBarInfoEx struct {
	Size uint32
	TitleBar Rect
	State [6]uint32
	Buttons [6]Rect
}

// titleBarMinButtonAt asks the target window for its individual caption-button
// rectangles. Chromium uses Buttons[2] for minimize; this remains useful when
// client-drawn caption controls report HTCAPTION from WM_NCHITTEST.
func titleBarMinButtonAt(h HWND, p Point) (bool, bool, uint32, Rect, error) {
	info := titleBarInfoEx{Size: uint32(unsafe.Sizeof(titleBarInfoEx{}))}
	const smtoAbortIfHung = 0x0002
	var result uintptr
	ok, _, callErr := procSendMessageTimeoutW.Call(
		uintptr(h), wmGetTitleBarInfoEx, 0, uintptr(unsafe.Pointer(&info)),
		smtoAbortIfHung, minAsk, uintptr(unsafe.Pointer(&result)),
	)
	if ok == 0 {
		return false, false, 0, Rect{}, callErr
	}
	// TITLEBARINFOEX index 2 is the minimize button (0 is the title bar,
	// 1 is reserved). Its rectangle is returned in screen coordinates.
	state, r := info.State[2], info.Buttons[2]
	valid := !r.Empty() && state&(stateSystemUnavailable|stateSystemInvisible|stateSystemOffscreen) == 0
	var dwmBounds Rect
	dwmHR, _, _ := procDwmGetWindowAttribute.Call(uintptr(h), dwmwaCaptionButtonBounds, uintptr(unsafe.Pointer(&dwmBounds)), unsafe.Sizeof(dwmBounds))
	log.Printf("stagebar: minimize hook titlebar-details hwnd=%x titlebar=%v state=%#x minimize=%v dwm_hr=%#x dwm_bounds=%v style=%#x exstyle=%#x", h, info.TitleBar, state, r, dwmHR, dwmBounds, Style(h), ExStyle(h))
	if valid {
		return r.Contains(p), true, state, r, callErr
	}
	// Chromium may return an empty TITLEBARINFOEX button rectangle even
	// though DWM knows the caption-button cluster. Use the documented DWM
	// cluster bounds as a fallback, dividing it according to the window's
	// actual caption-button styles. In an LTR window minimize is the first
	// button; for an RTL window it is the last one.
	if dwmHR == 0 && !dwmBounds.Empty() {
		const (
			wsMaximizeBox = 0x00010000
			wsMinimizeBox = 0x00020000
			wsSysMenu = 0x00080000
			wsExLayoutRTL = 0x00400000
			wsExContextHelp = 0x00000400
		)
		style, exstyle := Style(h), ExStyle(h)
		if style&wsSysMenu != 0 && style&wsMinimizeBox != 0 {
			count := int32(1) // Close button.
			if style&wsMaximizeBox != 0 && exstyle&wsExContextHelp == 0 {
				count++
			}
			count++ // Minimize button.
			// DWMWA_CAPTION_BUTTON_BOUNDS is window-relative (not relative
			// to DWM's visible extended frame). Convert it with WindowRect's
			// origin; FrameBounds is a screen-space rectangle and is not the
			// coordinate origin for this attribute.
			window := WindowRect(h)
			cluster := dwmBounds.Offset(window.Left, window.Top)
			index := int32(0)
			if exstyle&wsExLayoutRTL != 0 {
				index = count - 1
			}
			minimize := Rect{
				Left: cluster.Left + cluster.W()*index/count,
				Top: cluster.Top,
				Right: cluster.Left + cluster.W()*(index+1)/count,
				Bottom: cluster.Bottom,
			}
			// DWM's cluster rectangle can be a pixel shorter than the
			// effective caption-button hit area after DPI scaling and
			// coordinate rounding. Add a small vertical-only tolerance;
			// do not widen horizontally into the adjacent caption buttons.
			// Keep only the small tolerance for DWM/DPI edge rounding.
			// The diagnostic overlay is shown after a click anywhere in the
			// caption band, so that click position is not evidence that the
			// actual minimize target extends to that point.
			slop := int32((DpiForWindow(h) + 95) / 96)
			minimize.Top -= slop
			minimize.Bottom += slop
			log.Printf("stagebar: minimize hook dwm-fallback hwnd=%x cluster=%v window=%v screen=%v buttons=%d index=%d vertical_slop=%d contains=%v", h, dwmBounds, window, minimize, count, index, slop, minimize.Contains(p))
			// This is only an estimate of one button inside DWM's whole
			// caption-button cluster. Do not mark it as an authoritative
			// per-button rectangle: Chromium's own WM_NCHITTEST result may
			// identify the real minimize button outside this estimate.
			return minimize.Contains(p), false, state, minimize, callErr
		}
		log.Printf("stagebar: minimize hook dwm-fallback-ineligible hwnd=%x style=%#x exstyle=%#x", h, style, exstyle)
	}
	// No reliable per-button geometry was available. Let the caller
	// fall back to WM_NCHITTEST when it reports HTMINBUTTON.
	return false, false, state, r, callErr
}
var minButton struct {
	want atomic.Pointer[func(HWND) bool]
	fn atomic.Pointer[func(HWND)]
	debugRect atomic.Pointer[func(Rect)]
	taken atomic.Uintptr
	at atomic.Pointer[Rect]
	buttons atomic.Pointer[[]TaskbarTarget]
}
type TaskbarTarget struct { Rect Rect; HWND HWND }
func SetTaskbarTargets(ts []TaskbarTarget) {
	if len(ts)==0 { minButton.buttons.Store(nil); return }
	minButton.buttons.Store(&ts)
}
func onTaskbarTarget(p Point) (HWND,Rect) {
	ts:=minButton.buttons.Load(); if ts==nil { return 0,Rect{} }
	r,_,_:=procWindowFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&p))))
	if r==0 || !IsTaskbar(Root(HWND(r))) { return 0,Rect{} }
	fg:=Foreground()
	owner,_,_:=procGetAncestor.Call(uintptr(fg),gaRootOwner)
	for _,t:=range *ts {
		if t.Rect.Contains(p) && (t.HWND==Root(fg) || uintptr(t.HWND)==owner) { return t.HWND,t.Rect }
	}
	return 0,Rect{}
}
func onMinButton(p Point,want func(HWND)bool, debugRect func(Rect)) HWND {
	r,_,_:=procWindowFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&p))))
	if r==0 { return 0 }
	under:=HWND(r); root:=Root(under)
	if root==0 { return 0 }
	wr:=WindowRect(root)
	band:=int32(minBand*DpiForWindow(root)/96)
	// Only diagnose clicks in the caption's right half. This keeps the
	// temporary test logging quiet while exposing why Chromium-style
	// client-drawn caption buttons are not being intercepted.
	if p.Y<wr.Top || p.Y>=wr.Top+band || p.X<wr.Left+wr.W()/2 || p.X>=wr.Right {
		return 0
	}
	eligible:=want(root)
	if !eligible {
		log.Printf("stagebar: minimize hook candidate hwnd=%x root=%x class=%q title=%q point=%v rect=%v eligible=false", under, root, ClassName(root), Title(root), p, wr)
		return 0
	}
	const smtoAbortIfHung=0x0002
	lp:=uintptr(uint16(p.X))|uintptr(uint16(p.Y))<<16
	var hit uintptr
	ok,_,callErr:=procSendMessageTimeoutW.Call(uintptr(root),wmNcHitTest,0,lp,smtoAbortIfHung,minAsk,uintptr(unsafe.Pointer(&hit)))
	log.Printf("stagebar: minimize hook hit-test hwnd=%x class=%q point=%v rect=%v dpi=%d band=%d ok=%v hit=%d err=%v", root, ClassName(root), p, wr, DpiForWindow(root), band, ok!=0, hit, callErr)
	// WindowFromPoint may return a child HWND even when the pointer is
	// over the top-level caption. WM_NCHITTEST must be sent to that root
	// window; asking the child reports HTCLIENT and lets native minimize run.
	// Validate HTMINBUTTON against the actual caption-button rectangle when
	// Windows can provide one. Some custom/system caption implementations can
	// report HTMINBUTTON for an adjacent button, so a known rectangle must win.
	hitButton, known, state, buttonRect, infoErr := titleBarMinButtonAt(root, p)
	if known {
		log.Printf("stagebar: minimize hook titlebar-info hwnd=%x point=%v minimize=%v state=%#x contains=%v known=true err=%v", root, p, buttonRect, state, hitButton, infoErr)
		if debugRect != nil && !buttonRect.Empty() {
			debugRect(buttonRect)
		}
		if hitButton {
			return root
		}
		return 0
	} else {
		log.Printf("stagebar: minimize hook titlebar-info hwnd=%x point=%v known=false rect=%v contains=%v err=%v", root, p, buttonRect, buttonRect.Contains(p), infoErr)
		// Draw the DWM-derived estimate for comparison, but do not let it
		// suppress the window's own HTMINBUTTON result.
		if debugRect != nil && !buttonRect.Empty() {
			debugRect(buttonRect)
		}
	}
	// Only a real HTMINBUTTON result is authoritative here. The DWM
	// caption-button bounds describe the entire button cluster, not the
	// individual minimize button; dividing that cluster into equal pieces
	// is useful for diagnostics but must never swallow a click.
	if ok != 0 && hit == htMinButton {
		return root
	}
	return 0
}
var minButtonCallback=syscall.NewCallback(func(code,wParam uintptr,m *msllHookStruct) uintptr {
	if int32(code)==hcAction && m.Flags&llmhfInjected==0 {
		want,fn:=minButton.want.Load(),minButton.fn.Load()
		switch wParam {
		case wmMouseMove:
			if want != nil {
				var draw func(Rect)
				if p := minButton.debugRect.Load(); p != nil { draw = *p }
				queueMinButtonAccessibilityProbe(m.Pt, *want, draw)
			}
		case wmLButtonDown:
			minButton.taken.Store(0); minButton.at.Store(nil)
			if want!=nil && fn!=nil {
				if h,r:=onTaskbarTarget(m.Pt); h!=0 && (*want)(h) { minButton.at.Store(&r); minButton.taken.Store(uintptr(h)); return 1 }
				var draw func(Rect)
				if p := minButton.debugRect.Load(); p != nil { draw = *p }
				if h:=onMinButton(m.Pt,*want,draw); h!=0 { minButton.taken.Store(uintptr(h)); return 1 }
			}
		case wmLButtonUp:
			if h:=HWND(minButton.taken.Swap(0)); h!=0 {
				at:=minButton.at.Swap(nil)
				var still bool
				if at!=nil { still=at.Contains(m.Pt) } else { still=want!=nil && onMinButton(m.Pt,*want,nil)==h }
				if fn!=nil && still { (*fn)(h) }
				return 1
			}
		}
	}
	r,_,_:=procCallNextHookEx.Call(0,code,wParam,uintptr(unsafe.Pointer(m)))
	return r
})
func HookMinButton(want func(HWND) bool, fn func(HWND), debugRect func(Rect)) (func(), error) {
	return runHook(whMouseLL, minButtonCallback,
		func() { minButton.taken.Store(0); minButton.want.Store(&want); minButton.fn.Store(&fn); minButton.debugRect.Store(&debugRect) },
		func() { minButton.want.Store(nil); minButton.fn.Store(nil); minButton.debugRect.Store(nil); minButton.taken.Store(0); minButton.buttons.Store(nil) })
}
