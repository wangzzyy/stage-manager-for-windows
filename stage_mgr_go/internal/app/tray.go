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
		{Label: "DWM diagnostic: audit fully off-screen visibility state for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.auditFullyOffscreenVisibility() }},
		{Label: "DWM diagnostic: compare fully off-screen positions on all four sides", Click: func(*mygo.MenuItem, *mygo.Window) { a.testFullyOffscreenSides() }},
		{Label: "DWM ETW: check WPR availability", Click: func(*mygo.MenuItem, *mygo.Window) { a.checkShellPreviewWPR() }},
		{Label: "DWM ETW: start Shell/taskbar preview capture", Click: func(*mygo.MenuItem, *mygo.Window) { a.startShellPreviewETW() }},
		{Label: "DWM ETW: mark taskbar preview OPEN", Click: func(*mygo.MenuItem, *mygo.Window) { a.markShellPreviewETW("TASKBAR_PREVIEW_OPEN") }},
		{Label: "DWM ETW: mark taskbar preview CLOSED", Click: func(*mygo.MenuItem, *mygo.Window) { a.markShellPreviewETW("TASKBAR_PREVIEW_CLOSED") }},
		{Label: "DWM ETW: stop capture and save ETL", Click: func(*mygo.MenuItem, *mygo.Window) { a.stopShellPreviewETW() }},
		{Label: "DWM thumbnail test: redraw parked windows for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedThumbnailRedraw() }},
		{Label: "PrintWindow test: sample parked windows for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPrintWindow() }},

		{Label: "DWM thumbnail registration test: re-register parked thumbnails once", Click: func(*mygo.MenuItem, *mygo.Window) { a.testThumbnailRegistration(false) }},
		{Label: "DWM thumbnail registration test: re-register every second for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testThumbnailRegistration(true) }},
		{Label: "Parking test: allow redraw while off-screen for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedMoveFlags(false) }},
		{Label: "Parking test: synchronous move with redraw suppressed for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedMoveFlags(true) }},
		{Label: "Parking test: lift parked windows onto desktop for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedOnDesktop() }},
		{Label: "Parking test: move parked windows to 50% visible at monitor edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibility() }},
		{Label: "Parking test: move parked windows to 1% visible at monitor edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityPercent(1) }},
		{Label: "Parking test: 1% overlap at monitor top edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityAtEdge(1, "top") }},
		{Label: "Parking test: 1% bottom overlap, monitor left aligned for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedBottomOverlapAligned("left") }},
		{Label: "Parking test: 1% bottom overlap, monitor centered for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedBottomOverlapAligned("center") }},
		{Label: "Parking test: 1% bottom overlap, monitor right aligned for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedBottomOverlapAligned("right") }},
		{Label: "Parking test: 1% overlap at monitor left edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityAtEdge(1, "left") }},
		{Label: "Parking test: 1% overlap at monitor right edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityAtEdge(1, "right") }},
		{Label: "Parking test: move parked windows to 10% visible at monitor edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityPercent(10) }},
		{Label: "Parking test: move parked windows to 5% visible at monitor edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedPartialVisibilityPercent(5) }},
		{Label: "Parking test: move parked windows to 1 pixel visible at monitor edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixels(1) }},
		{Label: "Parking test: 1 px overlap at monitor top edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixelsAtEdge(1, "top") }},
		{Label: "Parking test: 0 px overlap at monitor top edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixelsAtEdge(0, "top") }},
		{Label: "Parking test: 1 px overlap at monitor left edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixelsAtEdge(1, "left") }},
		{Label: "Parking test: 1x1 px overlap at monitor top-left corner for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixelAtCorner("top-left") }},
		{Label: "Parking test: 0 px overlap at monitor left edge for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixelsAtEdge(0, "left") }},
		{Label: "Parking test: park windows exactly outside monitor edge (0 pixel overlap) for 5 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisiblePixels(0) }},
		{Label: "Parking test: hide then show parked windows off-screen", Click: func(*mygo.MenuItem, *mygo.Window) { a.testParkedVisibility() }},
		{Label: "DWM thumbnail test: freeze representations for 2 seconds", Click: func(*mygo.MenuItem, *mygo.Window) { a.testFreezeThumbnailRepresentations() }},
		{Label: tr.Settings, Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		mygo.Separator(),
		// Relaunch quits as Quit does, putting every parked window back,
		// and starts the app again once the single instance lock is free.
		{Label: tr.Restart, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Relaunch() }},
		{Label: tr.Quit, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}...))
}


// testThumbnailRegistration experimentally unregisters and registers the DWM
// thumbnails of parked windows again, using the same destination and geometry.
// The periodic variant repeats this once per second for five seconds.
func (a *App) testThumbnailRegistration(repeat bool) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("thumbnail registration experiment skipped: quitting=%v busy=%v peek=%x active=%v", a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	type item struct {
		strip *strip
		hwnd winapi.HWND
		thumb *lineThumb
	}
	var targets []item
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil { continue }
		for _, card := range d.strip.line.cards {
			for h, th := range card {
				if a.park.IsParked(h) && winapi.IsWindow(h) && !seen[h] {
					seen[h] = true
					targets = append(targets, item{strip:d.strip, hwnd:h, thumb:th})
				}
			}
		}
	}
	if len(targets) == 0 {
		debugf("thumbnail registration experiment: no parked windows with registered card thumbnails")
		return
	}
	apply := func(round int) {
		for _, it := range targets {
			if !winapi.IsWindow(it.hwnd) || !a.park.IsParked(it.hwnd) { continue }
			old := it.thumb.t
			wasVisible, dest, src, opacity := it.thumb.visible, it.thumb.dest, it.thumb.src, it.thumb.op
			old.Unregister()
			fresh, ok := winapi.RegisterThumbnail(cardThumbnailHost(a.settings.Tilt, it.strip.hwnd, it.strip.thumbHWND), it.hwnd)
			if !ok {
				it.thumb.visible = false
				debugf("thumbnail registration experiment: round=%d hwnd=%x unregister=OK register=FAILED", round, it.hwnd)
				continue
			}
			it.thumb.t = fresh
			if wasVisible { fresh.Show(dest, src, opacity) } else { fresh.Hide() }
			debugf("thumbnail registration experiment: round=%d hwnd=%x old=%x new=%x visible=%v dest=%v src=%v opacity=%.2f", round, it.hwnd, old, fresh, wasVisible, dest, src, opacity)
		}
	}
	if !repeat {
		apply(1)
		debugf("thumbnail registration experiment: one-shot re-registration completed for %d parked thumbnails; observe whether preview resumes", len(targets))
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	round := 0
	var tick func()
	tick = func() {
		round++
		apply(round)
		if time.Now().Before(deadline) && !a.quitting {
			a.thumbnailTestTimer = after(time.Second, tick)
			return
		}
		 a.thumbnailTestTimer = nil
		debugf("thumbnail registration experiment: periodic re-registration finished for %d thumbnails", len(targets))
	}
	debugf("thumbnail registration experiment: re-registering %d parked thumbnails every second for 5 seconds", len(targets))
	tick()
}

// testFreezeThumbnailRepresentations toggles DWMWA_FREEZE_REPRESENTATION on
// parked windows that currently have card thumbnails. DWM's attribute is
// write-only, so this diagnostic explicitly clears it after two seconds;
// it cannot preserve an unknown pre-existing TRUE value.
func (a *App) testFreezeThumbnailRepresentations() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("thumbnail freeze experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	var targets []winapi.HWND
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h != 0 && !seen[h] && winapi.IsWindow(h) && a.park.IsParked(h) {
					seen[h] = true
					targets = append(targets, h)
				}
			}
		}
	}
	if len(targets) == 0 {
		debugf("thumbnail freeze experiment: no parked windows with registered card thumbnails")
		return
	}
	var frozen []winapi.HWND
	for _, h := range targets {
		hr := winapi.SetFreezeRepresentation(h, true)
		debugf("thumbnail freeze experiment: freeze hwnd=%x hr=0x%08x", h, uint32(hr))
		if hr == 0 {
			frozen = append(frozen, h)
		}
	}
	if len(frozen) == 0 {
		debugf("thumbnail freeze experiment: DwmSetWindowAttribute failed for all %d targets", len(targets))
		return
	}
	a.thumbnailFreezeTargets = frozen
	debugf("thumbnail freeze experiment: froze %d/%d parked thumbnail sources for 2 seconds; observe card, Win+Tab and Alt+Tab", len(frozen), len(targets))
	a.thumbnailTestTimer = after(2*time.Second, func() {
		for _, h := range frozen {
			if winapi.IsWindow(h) {
				hr := winapi.SetFreezeRepresentation(h, false)
				debugf("thumbnail freeze experiment: unfreeze hwnd=%x hr=0x%08x", h, uint32(hr))
			}
		}
		a.thumbnailFreezeTargets = nil
		a.thumbnailTestTimer = nil
		debugf("thumbnail freeze experiment: unfreeze phase complete; compare whether live previews resume")
	})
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


// testParkedPrintWindow samples parked windows with the legacy Win32
// PrintWindow API. Captures run off the UI thread because PrintWindow is
// synchronous and may wait for the target application's message loop.
func (a *App) testParkedPrintWindow() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("PrintWindow experiment skipped: quitting=%v busy=%v peek=%x active=%v", a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	type target struct {
		h winapi.HWND
		title string
	}
	var targets []target
	for _, w := range a.cat.Windows() {
		if a.park.IsParked(w.HWND) && winapi.IsWindow(w.HWND) {
			targets = append(targets, target{h: w.HWND, title: w.Title})
			debugf("PrintWindow experiment: hwnd=%x title=%q rect=%v visible=%v iconic=%v cloaked=%v",
				w.HWND, w.Title, winapi.WindowRect(w.HWND), winapi.IsWindowVisible(w.HWND),
				winapi.IsIconic(w.HWND), winapi.IsCloaked(w.HWND))
		}
	}
	if len(targets) == 0 {
		debugf("PrintWindow experiment: no parked windows")
		return
	}

	const duration = 5 * time.Second
	deadline := time.Now().Add(duration)
	a.thumbnailTestTimer = after(duration, func() {
		a.thumbnailTestTimer = nil
		debugf("PrintWindow experiment: five-second sampling window ended")
	})
	debugf("PrintWindow experiment: sampling %d parked windows every 500ms; no window will be moved", len(targets))

	go func() {
		previous := make(map[winapi.HWND]uint64, len(targets))
		havePrevious := make(map[winapi.HWND]bool, len(targets))
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for round := 1; time.Now().Before(deadline); round++ {
			for _, t := range targets {
				if !time.Now().Before(deadline) {
					break
				}
				if !winapi.IsWindow(t.h) {
					debugf("PrintWindow experiment: round=%d hwnd=%x title=%q gone", round, t.h, t.title)
					continue
				}
				started := time.Now()
				hash, ok := winapi.PrintWindowHash(t.h)
				elapsed := time.Since(started)
				if !ok {
					debugf("PrintWindow experiment: round=%d hwnd=%x title=%q capture=FAILED elapsed=%v rect=%v",
						round, t.h, t.title, elapsed, winapi.WindowRect(t.h))
					continue
				}
				changed := havePrevious[t.h] && previous[t.h] != hash
				debugf("PrintWindow experiment: round=%d hwnd=%x title=%q capture=OK hash=%016x changed=%v elapsed=%v rect=%v",
					round, t.h, t.title, hash, changed, elapsed, winapi.WindowRect(t.h))
				previous[t.h], havePrevious[t.h] = hash, true
			}
			if !time.Now().Before(deadline) {
				return
			}
			select {
			case <-ticker.C:
			case <-time.After(time.Until(deadline)):
				return
			}
		}
	}()
}


// testParkedMoveFlags changes exactly one parking move flag while keeping
// each source window off-screen. A one-pixel offset makes SetWindowPos perform
// a real position change; the original parking spot is restored after 5 sec.
// asyncTest=false removes SWP_NOREDRAW but keeps asynchronous positioning.
// asyncTest=true removes SWP_ASYNCWINDOWPOS but keeps SWP_NOREDRAW.
func (a *App) testParkedMoveFlags(asyncTest bool) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("parking flag experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	name := "SWP_NOREDRAW removed; asynchronous positioning retained"
	if !asyncTest {
		flags |= winapi.SwpAsyncWindowPos
	} else {
		flags |= winapi.SwpNoRedraw
		name = "SWP_ASYNCWINDOWPOS removed; SWP_NOREDRAW retained"
	}
	type target struct {
		hwnd winapi.HWND
		spot winapi.Point
	}
	var targets []target
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				original, ok := a.park.MoveParkedForDiagnostic(h, 1, 0, flags)
				if !ok {
					debugf("parking flag experiment: %s hwnd=%x move FAILED rect=%v flags=0x%08x",
						name, h, winapi.WindowRect(h), flags)
					continue
				}
				targets = append(targets, target{hwnd: h, spot: original})
				debugf("parking flag experiment: %s hwnd=%x shifted one pixel rect=%v flags=0x%08x",
					name, h, winapi.WindowRect(h), flags)
			}
		}
	}
	if len(targets) == 0 {
		debugf("parking flag experiment: %s; no parked card thumbnail sources moved", name)
		return
	}
	debugf("parking flag experiment: %s applied to %d parked windows for 5 seconds; observe StageManager and Win+Tab", name, len(targets))
	a.thumbnailTestTimer = after(5*time.Second, func() {
		for _, item := range targets {
			if !a.park.RestoreParkedForDiagnostic(item.hwnd, item.spot) {
				debugf("parking flag experiment: restore FAILED hwnd=%x original=%v", item.hwnd, item.spot)
				continue
			}
			debugf("parking flag experiment: restored hwnd=%x rect=%v", item.hwnd, winapi.WindowRect(item.hwnd))
		}
		a.thumbnailTestTimer = nil
		debugf("parking flag experiment: %s complete; original parking spots restored", name)
		a.refreshSoon()
	})
}


// testParkedOnDesktop uses the parking service's Lift operation to put card
// sources back at their desktop coordinates without activating or raising
// them. They remain in the parking journal and are lowered after five seconds.
func (a *App) testParkedOnDesktop() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("on-desktop parking experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	seen := map[winapi.HWND]bool{}
	count := 0
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				a.park.Lift(h)
				count++
				debugf("on-desktop parking experiment: lifted hwnd=%x rect=%v visible=%v foreground=%x",
					h, winapi.WindowRect(h), winapi.IsWindowVisible(h), winapi.Foreground())
			}
		}
	}
	if count == 0 {
		debugf("on-desktop parking experiment: no parked card sources found")
		return
	}
	debugf("on-desktop parking experiment: %d sources moved to their desktop positions without activation/z-order changes for 5 seconds; observe card and Win+Tab", count)
	a.thumbnailTestTimer = after(5*time.Second, func() {
		a.park.Lower()
		a.thumbnailTestTimer = nil
		debugf("on-desktop parking experiment: lowered all lifted windows back to their parking spots")
		a.refreshSoon()
	})
}

// testParkedPartialVisibility moves parked card sources so that half of each
// window overlaps the bottom edge of its home monitor. It preserves parking
// records, activation and z-order, then restores the original off-screen spots.
// This distinguishes "any on-monitor overlap" from requiring a mostly visible
// or fully on-desktop window for DWM to keep composing the source.
func (a *App) testParkedPartialVisibility() {
	a.testParkedPartialVisibilityPercent(50)
}

// testParkedPartialVisibilityPercent places the requested fraction of each
// parked source window inside the bottom edge of its home monitor. It preserves
// parking records, activation and z-order, then restores the original spots.
type parkedVisibilityTarget struct {
	hwnd winapi.HWND
	spot winapi.Point
}

func (a *App) testParkedPartialVisibilityPercent(percent int32) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("partial-visibility parking experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if percent < 1 || percent > 99 {
		debugf("partial-visibility parking experiment: invalid visible percentage %d", percent)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home))
				visibleHeight := (home.H()*percent + 99) / 100
				if visibleHeight < 1 {
					visibleHeight = 1
				}
				a.moveParkedForVisibilityTest(h, home, monitor.Monitor, visibleHeight, percentLabel(percent), flags, &targets)
			}
		}
	}
	a.finishParkedVisibilityTest(targets, percentLabel(percent))
}

// testParkedPartialVisibilityAtEdge keeps the overlap at 1% but changes
// which monitor edge the source window crosses. This isolates edge position
// from overlap size.
func (a *App) testParkedPartialVisibilityAtEdge(percent int32, edge string) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("edge visibility parking experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if percent < 1 || percent > 99 || (edge != "top" && edge != "left" && edge != "right") {
		debugf("edge visibility parking experiment: invalid percent=%d edge=%q", percent, edge)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home)).Monitor
				current := winapi.WindowRect(h)
				targetX, targetY := home.Left, home.Top
				if edge == "top" {
					visible := (home.H()*percent + 99) / 100
					if visible < 1 { visible = 1 }
					targetY = monitor.Top - home.H() + visible
				} else if edge == "left" {
					visible := (home.W()*percent + 99) / 100
					if visible < 1 { visible = 1 }
					targetX = monitor.Left - home.W() + visible
				} else {
					visible := (home.W()*percent + 99) / 100
					if visible < 1 { visible = 1 }
					targetX = monitor.Right - visible
				}
				original, moved := a.park.MoveParkedForDiagnostic(h,
					targetX-current.Left, targetY-current.Top, flags)
				if !moved {
					debugf("edge visibility parking experiment: %d%% %s hwnd=%x move FAILED home=%v monitor=%v",
						percent, edge, h, home, monitor)
					continue
				}
				targets = append(targets, parkedVisibilityTarget{hwnd: h, spot: original})
				debugf("edge visibility parking experiment: %d%% %s hwnd=%x home=%v monitor=%v target=%v",
					percent, edge, h, home, monitor, winapi.WindowRect(h))
			}
		}
	}
	a.finishParkedVisibilityTest(targets, fmt.Sprintf("%d%% overlap at %s edge", percent, edge))
}

// testParkedBottomOverlapAligned holds the vertical overlap at 1% while
// aligning each source window to the left, center, or right of its home monitor.
func (a *App) testParkedBottomOverlapAligned(alignment string) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("bottom-alignment parking experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if alignment != "left" && alignment != "center" && alignment != "right" {
		debugf("bottom-alignment parking experiment: invalid alignment %q", alignment)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home)).Monitor
				visibleHeight := (home.H() + 99) / 100
				if visibleHeight < 1 {
					visibleHeight = 1
				}
				targetX := monitor.Left
				switch alignment {
				case "center":
					targetX = monitor.Left + (monitor.W()-home.W())/2
				case "right":
					targetX = monitor.Right - home.W()
				}
				targetY := monitor.Bottom - visibleHeight
				current := winapi.WindowRect(h)
				original, moved := a.park.MoveParkedForDiagnostic(h,
					targetX-current.Left, targetY-current.Top, flags)
				if !moved {
					debugf("bottom-alignment parking experiment: 1%% %s hwnd=%x move FAILED home=%v monitor=%v",
						alignment, h, home, monitor)
					continue
				}
				targets = append(targets, parkedVisibilityTarget{hwnd: h, spot: original})
				debugf("bottom-alignment parking experiment: 1%% %s hwnd=%x home=%v monitor=%v target=%v",
					alignment, h, home, monitor, winapi.WindowRect(h))
			}
		}
	}
	a.finishParkedVisibilityTest(targets, fmt.Sprintf("1%% bottom overlap, %s aligned", alignment))
}

func percentLabel(percent int32) string {
	return fmt.Sprintf("%d%%", percent)
}

// testParkedVisiblePixels tests exact pixel overlap (including zero, where
// the source window touches but does not cross the monitor boundary).
func (a *App) testParkedVisiblePixels(pixels int32) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("pixel-overlap parking experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if pixels < 0 {
		debugf("pixel-overlap parking experiment: invalid pixel count %d", pixels)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home))
				a.moveParkedForVisibilityTest(h, home, monitor.Monitor, pixels,
					fmt.Sprintf("%d px", pixels), flags, &targets)
			}
		}
	}
	a.finishParkedVisibilityTest(targets, fmt.Sprintf("%d px overlap", pixels))
}

// testParkedVisiblePixelsAtEdge tests exact one-pixel or zero-pixel overlap
// at the requested top or left monitor edge. Zero means the window edge
// exactly touches the monitor boundary without entering its pixel area.
func (a *App) testParkedVisiblePixelsAtEdge(pixels int32, edge string) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("edge pixel-overlap experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if (pixels != 0 && pixels != 1) || (edge != "top" && edge != "left") {
		debugf("edge pixel-overlap experiment: invalid pixels=%d edge=%q", pixels, edge)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home)).Monitor
				current := winapi.WindowRect(h)
				targetX, targetY := home.Left, home.Top
				if edge == "top" {
					targetY = monitor.Top - home.H() + pixels
				} else {
					targetX = monitor.Left - home.W() + pixels
				}
				original, moved := a.park.MoveParkedForDiagnostic(h,
					targetX-current.Left, targetY-current.Top, flags)
				if !moved {
					debugf("edge pixel-overlap experiment: %d px %s hwnd=%x move FAILED home=%v monitor=%v",
						pixels, edge, h, home, monitor)
					continue
				}
				targets = append(targets, parkedVisibilityTarget{hwnd: h, spot: original})
				debugf("edge pixel-overlap experiment: %d px %s hwnd=%x home=%v monitor=%v target=%v",
					pixels, edge, h, home, monitor, winapi.WindowRect(h))
			}
		}
	}
	a.finishParkedVisibilityTest(targets, fmt.Sprintf("%d px overlap at %s edge", pixels, edge))
}

// testParkedVisiblePixelAtCorner positions each parked source so exactly
// a 1x1-pixel square overlaps the requested monitor corner. This distinguishes
// a true corner pixel from independent one-pixel edge overlaps.
func (a *App) testParkedVisiblePixelAtCorner(corner string) {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("corner pixel-overlap experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	if corner != "top-left" {
		debugf("corner pixel-overlap experiment: invalid corner=%q", corner)
		return
	}
	var targets []parkedVisibilityTarget
	seen := map[winapi.HWND]bool{}
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				home, ok := a.park.Home(h)
				if !ok || home.Empty() {
					continue
				}
				monitor := winapi.MonitorInfo(winapi.MonitorFromRect(home)).Monitor
				current := winapi.WindowRect(h)
				visibleBefore := winapi.IsWindowVisible(h)
				cloakedBefore := winapi.IsCloaked(h)
				targetX := monitor.Left - home.W() + 1
				targetY := monitor.Top - home.H() + 1
				debugf("corner pixel-overlap experiment: before hwnd=%x visible=%v cloaked=%v rect=%v home=%v monitor=%v",
					h, visibleBefore, cloakedBefore, current, home, monitor)
				original, moved := a.park.MoveParkedForDiagnostic(h,
					targetX-current.Left, targetY-current.Top, flags)
				if !moved {
					debugf("corner pixel-overlap experiment: 1x1 px %s hwnd=%x move FAILED visible=%v cloaked=%v home=%v monitor=%v",
						corner, h, visibleBefore, cloakedBefore, home, monitor)
					continue
				}
				targets = append(targets, parkedVisibilityTarget{hwnd: h, spot: original})
				debugf("corner pixel-overlap experiment: 1x1 px %s hwnd=%x visible=%v cloaked=%v target=%v home=%v monitor=%v",
					corner, h, winapi.IsWindowVisible(h), winapi.IsCloaked(h), winapi.WindowRect(h), home, monitor)
			}
		}
	}
	a.finishParkedVisibilityTest(targets, "1x1 px overlap at top-left corner")
}

// moveParkedForVisibilityTest moves a source to the bottom edge of its home
// monitor with the specified vertical overlap, preserving its parked record.
func (a *App) moveParkedForVisibilityTest(h winapi.HWND, home, monitor winapi.Rect, visibleHeight int32, label string, flags uint32, targets *[]parkedVisibilityTarget) {
	if visibleHeight < 0 {
		visibleHeight = 0
	}
	if visibleHeight > home.H() {
		visibleHeight = home.H()
	}
	targetY := monitor.Bottom - visibleHeight
	current := winapi.WindowRect(h)
	original, moved := a.park.MoveParkedForDiagnostic(h,
		home.Left-current.Left, targetY-current.Top, flags)
	if !moved {
		debugf("visibility parking experiment: %s hwnd=%x move FAILED home=%v monitor=%v",
			label, h, home, monitor)
		return
	}
	*targets = append(*targets, parkedVisibilityTarget{hwnd: h, spot: original})
	debugf("visibility parking experiment: %s hwnd=%x home=%v monitor=%v target=%v",
		label, h, home, monitor, winapi.WindowRect(h))
}

// finishParkedVisibilityTest restores each source after a five-second observation.
func (a *App) finishParkedVisibilityTest(targets []parkedVisibilityTarget, label string) {
	if len(targets) == 0 {
		debugf("visibility parking experiment: %s; no parked sources moved", label)
		return
	}
	debugf("visibility parking experiment: moved %d sources to %s without activation/z-order changes for 5 seconds",
		len(targets), label)
	a.thumbnailTestTimer = after(5*time.Second, func() {
		for _, item := range targets {
			if !a.park.RestoreParkedForDiagnostic(item.hwnd, item.spot) {
				debugf("visibility parking experiment: %s restore FAILED hwnd=%x original=%v",
					label, item.hwnd, item.spot)
				continue
			}
			debugf("visibility parking experiment: %s restored hwnd=%x rect=%v",
				label, item.hwnd, winapi.WindowRect(item.hwnd))
		}
		a.thumbnailTestTimer = nil
		debugf("visibility parking experiment: %s finished; original parking spots restored", label)
		a.refreshSoon()
	})
}

// testFullyOffscreenSides compares DWM thumbnail behavior at four positions
// that are wholly outside the virtual desktop. It never exposes even one pixel
// of a source on a monitor and preserves size, z-order, activation and styles.
func (a *App) testFullyOffscreenSides() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("off-screen side experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	type target struct {
		hwnd winapi.HWND
		original winapi.Point
	}
	var targets []target
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil { continue }
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) { continue }
				seen[h] = true
				targets = append(targets, target{hwnd:h})
			}
		}
	}
	if len(targets) == 0 {
		debugf("off-screen side experiment: no parked card sources")
		return
	}
	virtual := winapi.VirtualScreen()
	const gap int32 = 160
	flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpNoOwnerZOrder)
	sides := []string{"left", "right", "top", "bottom"}
	moveSide := func(side string) {
		for i := range targets {
			item := &targets[i]
			h := item.hwnd
			if !winapi.IsWindow(h) { continue }
			r := winapi.WindowRect(h)
			x, y := r.Left, r.Top
			switch side {
			case "left":
				x = virtual.Left - r.W() - gap
			case "right":
				x = virtual.Right + gap
			case "top":
				y = virtual.Top - r.H() - gap
			case "bottom":
				y = virtual.Bottom + gap
			}
			original, ok := a.park.MoveParkedForDiagnostic(h, x-r.Left, y-r.Top, flags)
			if !ok {
				debugf("off-screen side experiment: move FAILED side=%s hwnd=%x from=%v target=(%d,%d)", side, h, r, x, y)
				continue
			}
			if item.original == (winapi.Point{}) { item.original = original }
			now := winapi.WindowRect(h)
			debugf("off-screen side experiment: side=%s hwnd=%x rect=%v on_monitor=%v visible=%v cloaked=%v",
				side, h, now, winapi.OnAnyMonitor(now), winapi.IsWindowVisible(h), winapi.IsCloaked(h))
		}
		debugf("off-screen side experiment: all sources positioned fully beyond virtual desktop %s=%v for 5 seconds", side, virtual)
	}
	moveSide(sides[0])
	var advance func(int)
	advance = func(index int) {
		a.thumbnailTestTimer = after(5*time.Second, func() {
			if index >= len(sides)-1 {
				for _, item := range targets {
					if item.original == (winapi.Point{}) { continue }
					if winapi.IsWindow(item.hwnd) && !a.park.RestoreParkedForDiagnostic(item.hwnd, item.original) {
						debugf("off-screen side experiment: restore FAILED hwnd=%x original=%v", item.hwnd, item.original)
					}
				}
				a.thumbnailTestTimer = nil
				debugf("off-screen side experiment: completed left/right/top/bottom phases; original parking positions restored")
				a.refreshSoon()
				return
			}
			moveSide(sides[index+1])
			advance(index+1)
		})
	}
	advance(0)
}

// auditFullyOffscreenVisibility samples parked thumbnail sources without
// moving, hiding, showing, cloaking, repainting, or re-registering any window.
// It verifies the actual WS_VISIBLE style separately from IsWindowVisible.
func (a *App) auditFullyOffscreenVisibility() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("off-screen visibility audit skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	var targets []winapi.HWND
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				targets = append(targets, h)
			}
		}
	}
	if len(targets) == 0 {
		debugf("off-screen visibility audit: no parked card sources found")
		return
	}
	sample := func(elapsed int) {
		for _, h := range targets {
			if !winapi.IsWindow(h) {
				debugf("off-screen visibility audit: t=%dms hwnd=%x DESTROYED", elapsed, h)
				continue
			}
			r := winapi.WindowRect(h)
			style := winapi.Style(h)
			debugf("off-screen visibility audit: t=%dms hwnd=%x WS_VISIBLE=%v IsWindowVisible=%v cloaked=%v iconic=%v on_monitor=%v rect=%v frame=%v",
				elapsed, h, style&0x10000000 != 0, winapi.IsWindowVisible(h),
				winapi.IsCloaked(h), winapi.IsIconic(h), winapi.OnAnyMonitor(r), r, winapi.FrameBounds(h))
		}
	}
	debugf("off-screen visibility audit: sampling %d parked sources; no window state or position will be changed", len(targets))
	sample(0)
	var tick func(int)
	tick = func(elapsed int) {
		if elapsed >= 5000 {
			a.thumbnailTestTimer = nil
			debugf("off-screen visibility audit: finished; no window state or position was changed")
			return
		}
		a.thumbnailTestTimer = after(500*time.Millisecond, func() {
			sample(elapsed + 500)
			tick(elapsed + 500)
		})
	}
	tick(0)
}

// testParkedVisibility hides parked card sources briefly, then shows them
// again without activation while leaving their off-screen coordinates intact.
// It restores each source's original visibility state at the end.
func (a *App) testParkedVisibility() {
	if a.quitting || a.busy || a.peek != 0 || a.thumbnailTestTimer != nil {
		debugf("parked visibility experiment skipped: quitting=%v busy=%v peek=%x active=%v",
			a.quitting, a.busy, a.peek, a.thumbnailTestTimer != nil)
		return
	}
	var targets []winapi.HWND
	seen := map[winapi.HWND]bool{}
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h == 0 || seen[h] || !winapi.IsWindow(h) || !a.park.IsParked(h) {
					continue
				}
				seen[h] = true
				if !winapi.IsWindowVisible(h) {
					debugf("parked visibility experiment: skip initially hidden hwnd=%x", h)
					continue
				}
				targets = append(targets, h)
			}
		}
	}
	if len(targets) == 0 {
		debugf("parked visibility experiment: no visible parked card sources found")
		return
	}
	for _, h := range targets {
		winapi.Hide(h)
		debugf("parked visibility experiment: hid hwnd=%x rect=%v", h, winapi.WindowRect(h))
	}
	debugf("parked visibility experiment: hid %d off-screen sources for 2.5 seconds; then will show without activation for 2.5 seconds", len(targets))
	a.thumbnailTestTimer = after(2500*time.Millisecond, func() {
		for _, h := range targets {
			if winapi.IsWindow(h) {
				winapi.ShowNoActivate(h)
				debugf("parked visibility experiment: shown without activation hwnd=%x rect=%v foreground=%x",
					h, winapi.WindowRect(h), winapi.Foreground())
			}
		}
		a.thumbnailTestTimer = after(2500*time.Millisecond, func() {
			for _, h := range targets {
				if winapi.IsWindow(h) && !winapi.IsWindowVisible(h) {
					winapi.ShowNoActivate(h)
				}
			}
			a.thumbnailTestTimer = nil
			debugf("parked visibility experiment: finished; original visible state restored for %d sources", len(targets))
			a.refreshSoon()
		})
	})
}
