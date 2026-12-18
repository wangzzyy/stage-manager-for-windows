package app

import (
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Keep this enabled while validating the intercepted minimize handoff boundary.
// Caption-button clicks are swallowed, then the marker is shown without starting the handoff.
const minimizeDetectionTest = true

type minimizeTestOverlay struct {
	win  *mygo.Window
	hwnd winapi.HWND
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
	return o
}

// show leaves a small, click-through red marker at the center of the
// primary display. Position it while hidden so its first visible frame is
// already at the intended test location.
func (o *minimizeTestOverlay) show() {
	if o == nil || o.win == nil || o.hwnd == 0 {
		return
	}
	const size int32 = 48
	monitors := winapi.Monitors()
	if len(monitors) == 0 {
		return
	}
	primary := monitors[0]
	for _, m := range monitors {
		if m.Primary {
			primary = m
			break
		}
	}
	x := primary.Monitor.Left + (primary.Monitor.W()-size)/2
	y := primary.Monitor.Top + (primary.Monitor.H()-size)/2
	winapi.SetWindowPos(o.hwnd, winapi.HwndTopmost, x, y, size, size, winapi.SwpNoActivate)
	if !winapi.IsWindowVisible(o.hwnd) {
		o.win.ShowInactive()
	}
	o.win.Invalidate()
}

func (a *App) showMinimizeTest(h winapi.HWND) {
	if a == nil || a.quitting {
		return
	}
	if a.minimizeTest == nil {
		a.minimizeTest = newMinimizeTestOverlay(a)
	}
	debugf("MINIMIZE TEST DETECTED hwnd=%x class=%q title=%q", h, winapi.ClassName(h), winapi.Title(h))
	a.minimizeTest.show()
}
