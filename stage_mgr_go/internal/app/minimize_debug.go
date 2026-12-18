package app

import (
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
