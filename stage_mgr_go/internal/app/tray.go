package app

import (
	"fmt"
	"log"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
)

func (a *App) setUpTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "stagebar",
		Icon:    a.trayIcon,
		ToolTip: a.tr().AppName,
		Menu:    a.trayMenu(),
	})
	if err != nil {
		log.Fatal("stagebar: no tray icon: ", err)
	}
	a.tray = tray
	tray.OnClick(a.openSettings)
}

func (a *App) trayMenu() *mygo.Menu {
	tr := a.tr()
	var items []*mygo.MenuItem
	// A newer release goes first, with the red dot the icon shows, as
	// apps on Windows and macOS offer an update at the top of their menu.
	if r, ok := a.newer(); ok {
		items = append(items,
			&mygo.MenuItem{Label: fmt.Sprintf(tr.NewVersion, r.Version) + "…", Icon: a.dotMenuIcon(), Click: func(*mygo.MenuItem, *mygo.Window) { a.openRelease() }},
			mygo.Separator(),
		)
	}
	return mygo.NewMenu(append(items, []*mygo.MenuItem{
		{Label: tr.Rescue, Click: func(*mygo.MenuItem, *mygo.Window) { a.rescueOffscreen() }},
		{Label: "DWM thumbnail test: show parked windows for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedThumbnailUpdates() }},
		{Label: "DWM thumbnail test: redraw parked windows for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedThumbnailRedraw() }},
		{Label: tr.Settings, Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		mygo.Separator(),
		// Relaunch quits as Quit does, putting every parked window back,
		// and starts the app again once the single instance lock is free.
		{Label: tr.Restart, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Relaunch() }},
		{Label: tr.Quit, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}...))
}

// OpenSettings shows the settings window, as a second launch does.
func (a *App) OpenSettings() { a.openSettings() }

// testParkedThumbnailUpdates temporarily puts parked windows back at their
// desktop positions without removing their parking records. This isolates
// whether off-screen parking is what stops DWM thumbnail sources updating.
// The windows return to their parked positions automatically after five seconds.
func (a *App) testParkedThumbnailUpdates() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("thumbnail experiment skipped: quitting=%v busy=%v peek=%x active=%v", a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	var lifted []winapi.HWND
	for _, w := range a.cat.Windows() {
		if !a.park.IsParked(w.HWND) {
			continue
		}
		a.park.Lift(w.HWND)
		lifted = append(lifted, w.HWND)
		debugf("thumbnail experiment: lift hwnd=%x title=%q rect=%v visible=%v iconic=%v cloaked=%v",
			w.HWND, w.Title, winapi.WindowRect(w.HWND), winapi.IsWindowVisible(w.HWND),
			winapi.IsIconic(w.HWND), winapi.IsCloaked(w.HWND))
	}
	if len(lifted) == 0 {
		debugf("thumbnail experiment: no parked windows")
		return
	}
	debugf("thumbnail experiment: lifted %d parked windows for 5 seconds; watch whether card and Win+Tab previews resume updating", len(lifted))
	a.thumbnailTestTimer = after(5*time.Second, func() {
		for _, h := range lifted {
			if winapi.IsWindow(h) {
				debugf("thumbnail experiment: before lower hwnd=%x rect=%v visible=%v iconic=%v cloaked=%v",
					h, winapi.WindowRect(h), winapi.IsWindowVisible(h), winapi.IsIconic(h), winapi.IsCloaked(h))
			}
		}
		a.park.Lower()
		a.thumbnailTestTimer = nil
		debugf("thumbnail experiment: lowered %d windows back to their off-screen parking positions", len(lifted))
		a.refreshSoon()
	})
}


// testParkedThumbnailRedraw asks parked windows to repaint without moving them
// onto the desktop. This distinguishes an off-screen composition limitation
// from a surface that only stopped updating because parking suppressed redraw.
func (a *App) testParkedThumbnailRedraw() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("thumbnail redraw experiment skipped: quitting=%v busy=%v peek=%x active=%v", a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	var parked []winapi.HWND
	for _, w := range a.cat.Windows() {
		if a.park.IsParked(w.HWND) && winapi.IsWindow(w.HWND) {
			parked = append(parked, w.HWND)
			debugf("thumbnail redraw experiment: hwnd=%x title=%q rect=%v visible=%v iconic=%v cloaked=%v",
				w.HWND, w.Title, winapi.WindowRect(w.HWND), winapi.IsWindowVisible(w.HWND),
				winapi.IsIconic(w.HWND), winapi.IsCloaked(w.HWND))
		}
	}
	if len(parked) == 0 {
		debugf("thumbnail redraw experiment: no parked windows")
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	var repaint func()
	repaint = func() {
		for _, h := range parked {
			if winapi.IsWindow(h) && a.park.IsParked(h) {
				winapi.Redraw(h)
			}
		}
		if time.Now().Before(deadline) && !a.quitting {
			a.thumbnailTestTimer = after(500*time.Millisecond, repaint)
			return
		}
		a.thumbnailTestTimer = nil
		debugf("thumbnail redraw experiment: finished repainting %d parked windows; windows were never moved", len(parked))
	}
	debugf("thumbnail redraw experiment: forcing repaint of %d parked windows every 500ms for 5 seconds; watch card and Win+Tab previews", len(parked))
	repaint()
}
