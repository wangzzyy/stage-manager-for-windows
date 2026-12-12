package app

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
)

// hookEvents listens to the system's window events, so that the stage
// follows Alt+Tab, taskbar clicks and new windows at once rather than on a
// polling tick. The hooks deliver on the main thread.
func (a *App) hookEvents() {
	a.unhook = winapi.HookWinEvents(func(event uint32, h winapi.HWND) {
		defer tookLong(time.Now(), func() string { return fmt.Sprintf("win event %#x for %x", event, h) })
		a.onWinEvent(event, h)
	},
		[2]uint32{winapi.EventSystemForeground, winapi.EventSystemForeground},
		[2]uint32{winapi.EventSystemMoveSizeStart, winapi.EventSystemMoveSizeEnd},
		[2]uint32{winapi.EventSystemMinimizeEnd, winapi.EventSystemMinimizeEnd},
		[2]uint32{winapi.EventObjectCreate, winapi.EventObjectHide},
		[2]uint32{winapi.EventObjectLocationChange, winapi.EventObjectNameChange},
		[2]uint32{winapi.EventObjectCloaked, winapi.EventObjectUncloaked},
	)
}

// snapAssistStageApps adds a newly selected Snap Assist app to the current
// stage. Returning nil means there is no stage to join or the app is already
// part of it.
func snapAssistStageApps(current []string, app string) []string {
	if len(current) == 0 || app == "" || slices.Contains(current, app) {
		return nil
	}
	return append(slices.Clone(current), app)
}

// joinSnapAssistWindowToStage adopts the second snapped window into the
// existing stage. It is deliberately limited to windows with a captured
// snapped hint: ordinary location changes must not silently change stages.
func (a *App) joinSnapAssistWindowToStage(h winapi.HWND) {
	if a == nil || a.quitting || a.drag != nil {
		return
	}
	snapshot, ok := a.dragHints[h]
	if !ok || snapshot.mode != windowDragSnapped {
		debugf("snap assist: skip stage join hwnd=%x fresh_hint=%v mode=%d", h, ok, snapshot.mode)
		return
	}
	wi := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if wi < 0 {
		return
	}
	d := a.displayByHandle(winapi.MonitorFromRect(snapshot.frame))
	if d == nil || !a.managed(d) {
		return
	}
	app := a.groupKey(a.windows[wi])
	next := snapAssistStageApps(d.model.Stage(), app)
	if len(next) == 0 {
		return
	}
	debugf("snap assist: join hwnd=%x app=%q to stage=%v on %s", h, app, next, d.mon.Device)
	a.switchStage(d, next, h, false, false)
}

// syncWinTab takes Win+Tab from Task View for the overview while the
// settings ask for it and a display has a strip to open it on, and gives
// it back otherwise, and as Stage Manager quits. Task View spreads out
// every window, as the overview does, but knows nothing of the stages and
// strips; the overview is what Mission Control's key is on macOS.
func (a *App) syncWinTab() {
	want := a.settings.WinTab && !a.quitting && slices.ContainsFunc(a.displays, func(d *display) bool { return d.strip != nil })
	if want == (a.unhookWinTab != nil) {
		return
	}
	if !want {
		a.unhookWinTab()
		a.unhookWinTab = nil
		return
	}
	// The hook calls on its own thread; the press comes here.
	unhook, err := winapi.HookWinTab(func() { post(a.winTab) })
	if err != nil {
		log.Println("stagebar: taking Win+Tab:", err)
		return
	}
	a.unhookWinTab = unhook
}

// winTab spreads out the windows of every display at once, as Windows' Task
// View does, or puts them back if they are out, as a second Win+Tab closes
// Task View.
func (a *App) winTab() {
	if a.anyOverview() {
		debugf("win+tab: overviews close")
		a.closeOverviews(nil)
		return
	}
	a.openOverviews(a.displays, time.Now())
}

func (a *App) onWinEvent(event uint32, h winapi.HWND) {
	if a.quitting {
		return
	}
	switch event {
	case winapi.EventSystemForeground:
		a.onForeground(h)
		return
	case winapi.EventSystemMoveSizeStart:
		a.startDrag(h)
		return
	case winapi.EventObjectCreate:
		if winapi.ClassName(h) == peekClass {
			a.peekStart(h)
			return
		}
		if winapi.Root(h) == h && a.settings.DWMContinuousCorrection {
			a.parkingLayoutDirty = true
			a.refreshSoon()
		}
		return
	case winapi.EventObjectDestroy:
		if h == a.peek {
			a.peekEnd()
			return
		}
		delete(a.handoffHidden, h)
		delete(a.dragRestore, h)
		delete(a.dragHints, h)
		delete(a.windowHomes, h)
		delete(a.snapAssistPending, h)
		delete(a.activeWindowHandoffs, h)
		if a.park != nil {
			a.park.ClearRestoreState(h)
		}
		a.noteClosed(h)
	case winapi.EventObjectHide:
		if until, ok := a.handoffHidden[h]; ok {
			if time.Now().Before(until) {
				// Keep suppressing any already-queued visibility notifications
				// throughout the handoff grace period; a late HIDE must not
				// make a cloaked window look like a genuine close.
				return
			}
			delete(a.handoffHidden, h)
		}
		a.noteClosed(h)
	case winapi.EventObjectShow:
		if until, ok := a.handoffHidden[h]; ok {
			if time.Now().Before(until) {
				return
			}
			delete(a.handoffHidden, h)
		}
	case winapi.EventSystemMoveSizeEnd:
		a.windowMoved(h)
	case winapi.EventObjectLocationChange:
		if a.drag != nil && h == a.drag.h {
			a.dragOver()
		} else if winapi.Root(h) == h {
			// Snap Assist applies the complementary layout to the clicked
			// window without starting a native move loop for that HWND.
			// Capture its snapped geometry now so a later drag uses the same
			// stateful card handoff and original-home restoration as the first one.
			wasParked := a.park != nil && a.park.HasParkingRecord(h)
			var parkingHome winapi.Rect
			hasParkingHome := false
			if wasParked {
				// Snapshot the immutable return geometry before any capture or
				// switch can unpark/repark this HWND during the handoff.
				parkingHome, hasParkingHome = a.park.Home(h)
			}
			if wasParked {
				// Parking itself generates LOCATIONCHANGE events. Ignore those
				// while the HWND remains wholly in its off-screen parking slot;
				// only a real on-monitor Snap Assist candidate starts a settle.
				if a.snapAssistCandidate(h) {
					a.scheduleSnapAssistHandoff(h, parkingHome, hasParkingHome, 0)
				}
			} else if a.rememberDragHint(h) {
				a.refreshSoon()
			}
		}
		// A size change affects the title-bar stack; position-only moves do not.
		if a.settings.DWMContinuousCorrection {
			sizeChanged := a.parkingSizeChanged(h)
			displayChanged := (a.drag == nil || a.drag.h != h) && a.parkingDisplayChanged(h)
			if sizeChanged || displayChanged {
				a.parkingLayoutDirty = true
				a.refreshSoon()
			}
		}
		// Moves of parked windows are ours. Others only matter for whether
		// a floating strip is covered.
		if !a.park.IsParked(h) && a.settings.Mode == settings.Floating && a.coverTimer == nil && winapi.Root(h) == h {
			a.coverTimer = after(50*time.Millisecond, a.updateCovered)
		}
		return
	}
	// Destroyed windows can no longer be asked anything: let them through.
	if event != winapi.EventObjectDestroy && winapi.Root(h) != h {
		return
	}
	if a.settings.DWMContinuousCorrection {
		switch event {
		case winapi.EventObjectDestroy, winapi.EventObjectHide, winapi.EventObjectShow,
			winapi.EventObjectNameChange, winapi.EventSystemMinimizeEnd, winapi.EventObjectCloaked, winapi.EventObjectUncloaked:
			a.parkingLayoutDirty = true
		}
	}
	a.refreshSoon()
}

func (a *App) isListed(h winapi.HWND) bool {
	return slices.ContainsFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
}

func (a *App) updateCovered() {
	a.coverTimer = nil
	changed := false
	for _, d := range a.displays {
		if c := a.covered(d); c != d.covered {
			d.covered, changed = c, true
			if d.strip != nil {
				d.strip.syncZOrder()
			}
		}
	}
	if changed {
		a.redraw()
	}
}

// onForeground follows the user to another window: its app takes the stage.
func (a *App) snapAssistCandidate(h winapi.HWND) bool {
	if a == nil || a.park == nil || !a.park.HasParkingRecord(h) || !winapi.IsWindow(h) {
		return false
	}
	frame := winapi.FrameBounds(h)
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(frame))
	work := monitor.Work
	if frame.Empty() || work.Empty() || frame.Right <= work.Left || frame.Left >= work.Right ||
		frame.Bottom <= work.Top || frame.Top >= work.Bottom {
		return false
	}
	return snappedFrame(frame, work)
}

func (a *App) onForeground(h winapi.HWND) {
	if !a.ready {
		return
	}
	// Ignore excluded windows before changing foreground history or starting
	// the debounce timer. Waiting until settleForeground is too late: another
	// queued foreground/refresh event can otherwise act on the intermediate
	// foreground and disturb the stage.
	if a.excludedHandle(h) {
		// An excluded foreground window must also invalidate any older
		// foreground event still waiting in the debounce timer. Otherwise
		// settleForeground may follow that stale event after the user has
		// already focused an excluded window.
		if a.fg.timer != nil {
			a.fg.timer.Stop()
			a.fg.timer = nil
		}
		a.fg.h, a.fg.tries = 0, 0
		a.fg.prev = catalog.RootOwner(h)
		debugf("foreground %x ignored: excluded; pending switch cancelled", h)
		return
	}
	// Snap Assist activates the parked companion before its geometry and
	// stage membership have settled. Following that foreground immediately
	// would replace the current stage with the companion; the settled
	// handoff below instead appends it to the existing stage.
	root := catalog.RootOwner(h)
	if a.park != nil && a.park.HasParkingRecord(root) {
		if a.snapAssistCandidate(root) {
			var home winapi.Rect
			hasHome := false
			home, hasHome = a.park.Home(root)
			if a.fg.timer != nil {
				a.fg.timer.Stop()
				a.fg.timer = nil
			}
			a.fg.h, a.fg.tries = 0, 0
			a.scheduleSnapAssistHandoff(root, home, hasHome, 0)
			debugf("foreground %x deferred: parked Snap Assist candidate hwnd=%x", h, root)
			return
		}
		// The shell can foreground the parked HWND hundreds of milliseconds
		// before it moves it into the Snap cell. Do not follow it as an ordinary
		// foreground switch yet. settleForeground rechecks the parking record
		// and Snap geometry after this grace period.
		if a.fg.h == h && a.fg.timer != nil {
			return
		}
		if a.fg.timer != nil {
			a.fg.timer.Stop()
		}
		a.fg.h, a.fg.tries = h, 0
		a.fg.timer = after(500*time.Millisecond, a.settleForeground)
		debugf("foreground %x deferred: parked HWND %x awaiting shell placement", h, root)
		return
	}
	// The window the user left gets a fresh still, for when its app goes.
	// Not when the focus only moves to a popup or dialog of the same app:
	// the app stays, and some apps flash when asked to draw themselves, as
	// JetBrains IDEs do on every Find Usages popup. Should the app go after
	// all, the switch takes the still.
	if prev := a.fg.prev; prev != 0 && prev != h && a.isListed(prev) && !a.park.IsParked(prev) && !sameProcess(prev, h) {
		if s := a.media.still(prev); s == nil || time.Since(s.at) > 1500*time.Millisecond {
			a.media.capture([]winapi.HWND{prev}, false, false, time.Second, a.redraw)
		}
	}
	a.fg.prev = catalog.RootOwner(h)
	if a.settings.StageList {
		// The list of the stage's windows rings the one the user is in.
		a.redraw()
	}
	debugf("foreground %x %q at %v iconic=%v parked=%v", h, winapi.ClassName(h), winapi.WindowRect(h), winapi.IsIconic(h), a.park.IsParked(catalog.RootOwner(h)))
	if catalog.IsDesktop(h) {
		// Clicking the wallpaper sends the stage to the strip, as on macOS.
		// The button check keeps Win+D and the like out of it.
		d := a.desktopClick()
		debugf("desktop clicked, clears %v", d != nil)
		if d != nil {
			a.switchStage(d, nil, 0, false, false)
		}
		return
	}
	a.fg.h, a.fg.tries = h, 0
	if a.fg.timer != nil {
		a.fg.timer.Stop()
	}
	a.fg.timer = after(70*time.Millisecond, a.settleForeground)
}

// excludedHandle resolves a foreground event to its catalog window and
// checks both permanent executable exclusions and session HWND exclusions.
// The catalog is refreshed by the normal refresh path; settleForeground
// still performs the authoritative fresh lookup as a race-safe fallback.
func (a *App) excludedHandle(h winapi.HWND) bool {
	if h == 0 {
		return false
	}
	// Foreground notifications may identify an owned popup rather than the
	// top-level window listed by Catalog. Check the event HWND, its root,
	// and its visible owner separately: RootOwner alone can resolve a popup
	// to a different executable and hide the excluded process identity.
	root := winapi.Root(h)
	owner := catalog.RootOwner(h)
	for _, candidate := range []winapi.HWND{h, root, owner} {
		if candidate != 0 && a.excludedWindows[candidate] {
			return true
		}
	}
	// The catalog can lag a foreground event (and does not list owned
	// dialogs). Resolve the event window's own process as a fallback.
	if pid, _ := winapi.ProcessID(h); pid != 0 && a.settings.ExcludedExe(winapi.ProcessPath(pid)) {
		return true
	}
	return slices.ContainsFunc(a.windows, func(w catalog.Window) bool {
		return (w.HWND == h || w.HWND == root || w.HWND == owner) && a.excluded(w)
	})
}

func sameProcess(a, b winapi.HWND) bool {
	pa, _ := winapi.ProcessID(a)
	pb, _ := winapi.ProcessID(b)
	return pa != 0 && pa == pb
}

// desktopClick returns the display whose wallpaper was just clicked, if
// that should clear its stage.
func (a *App) desktopClick() *display {
	if !a.settings.ClickDesktopClears || !a.settings.HideInactive || a.busy || !winapi.LeftButtonDown() {
		return nil
	}
	cur := winapi.Cursor()
	d := a.displayByHandle(winapi.MonitorFromPoint(cur))
	if d == nil || !a.managed(d) || d.model.Empty() {
		return nil
	}
	// The strip lets clicks through wherever no card is: those reach the
	// wallpaper and count.
	if d.strip != nil && d.strip.visible && d.strip.rect.Contains(cur) && d.strip.over(cur) {
		return nil
	}
	return d
}

func (a *App) settleForeground() {
	a.fg.timer = nil
	h := a.fg.h
	// The events come late and out of order: Alt+Tab's switcher reports
	// itself in front once more after the window it switched to. The window
	// in front now is the one to follow.
	if fg := winapi.Foreground(); h != 0 && fg != 0 && fg != h {
		debugf("foreground %x is %x now", h, fg)
		h, a.fg.h = fg, fg
	}
	if h == 0 || a.busy {
		debugf("foreground %x waits: busy=%v", h, a.busy)
		return
	}
	root := catalog.RootOwner(h)
	a.windows = a.cat.Windows()
	// The system foreground may have changed while the debounce timer was
	// pending. Re-check against the fresh catalog, not just the event HWND
	// that originally scheduled this callback.
	if a.excludedHandle(h) {
		debugf("foreground %x (root %x) ignored at settle: excluded", h, root)
		a.fg.h, a.fg.tries = 0, 0
		return
	}
	if a.snapAssistCandidate(root) {
		var home winapi.Rect
		hasHome := false
		if a.park != nil {
			home, hasHome = a.park.Home(root)
		}
		a.fg.h, a.fg.tries = 0, 0
		a.scheduleSnapAssistHandoff(root, home, hasHome, 0)
		debugf("foreground %x became Snap Assist candidate during settle; stage switch deferred", root)
		return
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == root })
	if i < 0 {
		// New windows often get their title, or show, a moment after
		// they are activated.
		if a.fg.tries++; a.fg.tries < 6 && winapi.IsWindow(h) {
			a.fg.timer = after(70*time.Millisecond, a.settleForeground)
		} else {
			a.fg.h = 0
		}
		return
	}
	a.fg.h = 0
	w := a.windows[i]
	// Excluded windows are outside Stage Manager's focus model too.
	// Let them take the foreground without replacing the current stage.
	if a.excluded(w) {
		return
	}
	d := a.displayOf(w)
	debugf("foreground settled on %q (%s) busy=%v", w.Title, func() string {
		if d == nil {
			return "no display"
		}
		return d.mon.Device
	}(), a.busy)
	if d == nil || !a.managed(d) {
		return
	}
	if d.model.OnStage(a.groupKey(w)) {
		// The foreground stayed on the stage: whatever closed is over.
		a.closed.d = nil
		if a.park.IsParked(w.HWND) {
			a.park.Unpark(w.HWND)
			a.refreshSoon()
		}
		return
	}
	if a.keepStage() {
		return
	}
	// The app comes with the apps of its set, as on macOS. The system
	// already brought its window up: the stage it leaves fades under it.
	// A companion, as a TortoiseSVN dialog opened from the file manager,
	// comes beside the stage instead and leaves it with its windows.
	a.switchStage(d, d.model.Coming(a.groupKey(w), a.settings.Companion(w.Exe)), w.HWND, false, true)
}

// noteClosed remembers a window that closed or hid while on a stage, for
// keepStage.
func (a *App) noteClosed(h winapi.HWND) {
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if i < 0 || a.park.IsParked(h) {
		return
	}
	w := a.windows[i]
	if d := a.displayOf(w); d != nil && d.model.OnStage(a.groupKey(w)) {
		a.closed.h, a.closed.d, a.closed.at = h, d, time.Now()
	}
}

// keepStage keeps the apps on a stage a window just closed on, should
// any of their windows be left there. Windows hands the foreground of a
// closed window to the window activated before it, which may well be one
// parked in the strip, as the windows of the previous stage are; following
// it would send the apps still on the stage away. On macOS closing a
// window leaves the stage to the others on it: the front one of them
// gets the foreground instead.
func (a *App) keepStage() bool {
	c := a.closed
	if c.d == nil || time.Since(c.at) > closeGrace || !slices.Contains(a.displays, c.d) || !a.managed(c.d) {
		return false
	}
	// The windows are listed front first.
	for _, w := range a.windows {
		if w.HWND == c.h || a.hidden(w) || !c.d.model.OnStage(a.groupKey(w)) || a.displayOf(w) != c.d {
			continue
		}
		a.closed.d = nil
		debugf("closed %x on %s: the stage keeps %q", c.h, c.d.mon.Device, w.Title)
		winapi.Activate(w.HWND)
		a.refreshSoon()
		return true
	}
	return false
}

// closeGrace is how long after a window closes the foreground is taken to
// have moved because of it: the system activates another at once, and
// settleForeground follows within a few hundred milliseconds.
const closeGrace = time.Second

// startPolling follows the pointer for the strips: revealing a floating
// strip at the screen's edge, and letting clicks through where no card is.
func (a *App) startPolling() {
	a.stopPoll = make(chan struct{})
	poll := timed(a.poll)
	go func() {
		t := time.NewTicker(16 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-a.stopPoll:
				return
			case <-t.C:
				t0 := time.Now()
				mygo.RunOnMain(poll)
				pollStats.add(time.Since(t0))
			}
		}
	}()
}

func (a *App) poll() {
	if a.quitting {
		return
	}
	cur := winapi.Cursor()
	now := time.Now()
	a.watchTaskbar(cur)
	for _, d := range a.displays {
		if d.strip != nil {
			d.strip.poll(cur, now)
		}
	}
	// After the strips: a corner button joined to a strip's panel comes in
	// as the panel does.
	a.watchCorner(cur, now)
}

// pollRate measures how long the pointer poll waits for the main thread,
// in debug runs.
type pollRate struct {
	n         int
	sum, peak time.Duration
	since     time.Time
}

var pollStats pollRate

func (ps *pollRate) add(d time.Duration) {
	if !debugOn {
		return
	}
	ps.n++
	ps.sum += d
	ps.peak = max(ps.peak, d)
	if ps.since.IsZero() {
		ps.since = time.Now()
	}
	if el := time.Since(ps.since); el > 5*time.Second {
		debugf("poll: %.1f/s, wait avg %v, peak %v", float64(ps.n)/el.Seconds(), ps.sum/time.Duration(ps.n), ps.peak)
		*ps = pollRate{since: time.Now()}
	}
}


// scheduleSnapAssistHandoff waits until Snap Assist has finished applying
// its geometry. LOCATIONCHANGE is not a transaction boundary: Windows may
// report a snapped-looking intermediate rectangle before the final frame.
// Three matching samples are required before Stage Manager adopts the window.
func (a *App) scheduleSnapAssistHandoff(h winapi.HWND, parkingHome winapi.Rect, hasParkingHome bool, attempt int) {
	if a == nil || a.quitting || a.drag != nil || h == 0 || !winapi.IsWindow(h) {
		if a != nil { delete(a.snapAssistPending, h) }
		return
	}
	if a.snapAssistPending == nil { a.snapAssistPending = make(map[winapi.HWND]bool) }
	if a.snapAssistPending[h] && attempt == 0 { return }
	a.snapAssistPending[h] = true
	// Snap Assist can report an apparently valid half-screen rectangle while
	// the shell is still finishing the operation. A short two-sample check
	// accepted that transient in practice; require three matching samples
	// spanning 130ms before treating LOCATIONCHANGE as a commit signal.
	after(45*time.Millisecond, func() {
		if a.quitting || !winapi.IsWindow(h) || !a.isListed(h) {
			delete(a.snapAssistPending, h)
			return
		}
		first := winapi.FrameBounds(h)
		monitor := winapi.MonitorInfo(winapi.MonitorFromRect(first))
		if !snappedFrame(first, monitor.Work) {
			debugf("snap assist candidate hwnd=%x sample=1 frame=%+v not-snapped", h, first)
			if attempt < 8 { a.scheduleSnapAssistHandoff(h, parkingHome, hasParkingHome, attempt+1) } else { delete(a.snapAssistPending, h) }
			return
		}
		after(65*time.Millisecond, func() {
			second := winapi.FrameBounds(h)
			if !sameSnapFrame(first, second) {
				debugf("snap assist candidate hwnd=%x sample=2 changed first=%+v second=%+v", h, first, second)
				if attempt < 8 { a.scheduleSnapAssistHandoff(h, parkingHome, hasParkingHome, attempt+1) } else { delete(a.snapAssistPending, h) }
				return
			}
			after(65*time.Millisecond, func() {
				third := winapi.FrameBounds(h)
				if !sameSnapFrame(second, third) {
					debugf("snap assist candidate hwnd=%x sample=3 changed second=%+v third=%+v", h, second, third)
					if attempt < 8 { a.scheduleSnapAssistHandoff(h, parkingHome, hasParkingHome, attempt+1) } else { delete(a.snapAssistPending, h) }
					return
				}
				delete(a.snapAssistPending, h)
				if a.rememberSnapAssistHint(h, parkingHome, hasParkingHome) {
					debugf("snap assist settled hwnd=%x frame=%+v samples=3 span=130ms retries=%d", h, third, attempt)
					a.joinSnapAssistWindowToStage(h)
					a.refreshSoon()
				}
			})
		})
	})
}

func sameSnapFrame(a, b winapi.Rect) bool {
	const tolerance int32 = 1
	near := func(x, y int32) bool { d := x-y; if d < 0 { d = -d }; return d <= tolerance }
	return !a.Empty() && !b.Empty() && near(a.Left,b.Left) && near(a.Top,b.Top) &&
		near(a.Right,b.Right) && near(a.Bottom,b.Bottom)
}
