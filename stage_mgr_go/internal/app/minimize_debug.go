package app

import (
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Keep this enabled while validating the system-wide minimize event signal.
// It intentionally disables all Stage Manager minimize handling.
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

// show leaves a small, click-through red marker at the upper-left of the
// primary display. It is deliberately persistent so a detected event cannot
// be missed while testing.
func (o *minimizeTestOverlay) show() {
	if o == nil || o.win == nil || o.hwnd == 0 {
		return
	}
	const size int32 = 48
	const inset int32 = 24
	if !winapi.IsWindowVisible(o.hwnd) {
		o.win.ShowInactive()
	}
	winapi.SetWindowPos(o.hwnd, winapi.HwndTopmost, inset, inset, size, size, winapi.SwpNoActivate)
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
