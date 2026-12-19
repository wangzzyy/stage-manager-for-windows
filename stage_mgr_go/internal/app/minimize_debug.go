package app

import (
	"sync"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Keep this enabled while validating the intercepted minimize boundary.
const minimizeDetectionTest = true

type minimizeTestOverlay struct {
	win  *mygo.Window
	hwnd winapi.HWND
	x, y int32

	boundsWin  *mygo.Window
	bounds_hwnd winapi.HWND
	boundsMu   sync.Mutex
	boundsTimer *time.Timer
	boundsGeneration uint64
}

func newMinimizeTestOverlay(a *App) *minimizeTestOverlay {
	o := &minimizeTestOverlay{}
	o.win = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: a.tray, Hidden: true, Width: 48, Height: 48,
		Content: ui.View(func(c *ui.Context) {
			c.Root().Background(ui.RGB(255, 0, 0))
		}),
	})
	o.hwnd = winapi.HWND(o.win.NativeHandle())
	winapi.SetLayered(o.hwnd)
	winapi.SetExStyleBits(o.hwnd, winapi.WsExTransparent, 0)
	winapi.SetTransitionsDisabled(o.hwnd, true)

	const size int32 = 48
	monitors := winapi.Monitors()
	if len(monitors) > 0 {
		primary := monitors[0]
		for _, m := range monitors {
			if m.Primary {
				primary = m
				break
			}
		}
		o.x = primary.Monitor.Left + (primary.Monitor.W()-size)/2
		o.y = primary.Monitor.Top + (primary.Monitor.H()-size)/2
		// Establish the final position and topmost order while still hidden.
		winapi.SetWindowPos(o.hwnd, winapi.HwndTopmost, o.x, o.y, size, size, winapi.SwpNoActivate)
	}
	o.boundsWin = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: a.tray, Hidden: true, Width: 1, Height: 1,
		Content: ui.View(func(c *ui.Context) {
			// A translucent cyan fill lets the actual browser hover highlight
			// remain visible underneath while showing our computed hit rectangle.
			c.Root().Background(ui.RGB(0, 220, 255))
		}),
	})
	o.bounds_hwnd = winapi.HWND(o.boundsWin.NativeHandle())
	winapi.SetLayered(o.bounds_hwnd)
	winapi.SetLayeredAlpha(o.bounds_hwnd, 88)
	winapi.SetExStyleBits(o.bounds_hwnd, winapi.WsExTransparent, 0)
	winapi.SetTransitionsDisabled(o.bounds_hwnd, true)
	winapi.SetWindowPos(o.bounds_hwnd, winapi.HwndTopmost, 0, 0, 1, 1, winapi.SwpNoActivate)
	return o
}

// show only changes the visibility of an already-created, already-positioned
// window. It is safe to call from the low-level mouse-hook callback: no main
// thread post, window creation, layout, capture, or card handoff is involved.
func (o *minimizeTestOverlay) show() {
	if o == nil || o.win == nil || o.hwnd == 0 {
		return
	}
	const size int32 = 48
	winapi.SetWindowPos(o.hwnd, winapi.HwndTopmost, o.x, o.y, size, size,
		winapi.SwpNoActivate|winapi.SwpShowWindow)
}

func (a *App) showMinimizeTest(h winapi.HWND) {
	if a == nil || a.quitting || a.minimizeTest == nil {
		return
	}
	// Reveal first; diagnostics must not delay the visible marker.
	a.minimizeTest.show()
	debugf("MINIMIZE TEST INTERCEPTED hwnd=%x", h)
}


// showBounds paints the exact rectangle currently used by the minimize
// hit-test. The translucent, click-through overlay is intentionally short
// lived so it can be compared with the browser's native hover highlight.
func (o *minimizeTestOverlay) showBounds(r winapi.Rect) {
	if o == nil || o.boundsWin == nil || o.bounds_hwnd == 0 || r.Empty() {
		return
	}
	o.boundsMu.Lock()
	defer o.boundsMu.Unlock()
	o.boundsGeneration++
	generation := o.boundsGeneration
	if o.boundsTimer != nil {
		o.boundsTimer.Stop()
	}
	winapi.SetWindowPos(o.bounds_hwnd, winapi.HwndTopmost, r.Left, r.Top, r.W(), r.H(),
		winapi.SwpNoActivate|winapi.SwpShowWindow)
	o.boundsTimer = time.AfterFunc(4*time.Second, func() {
		o.boundsMu.Lock()
		defer o.boundsMu.Unlock()
		if o.boundsGeneration == generation {
			winapi.Hide(o.bounds_hwnd)
			o.boundsTimer = nil
		}
	})
}
