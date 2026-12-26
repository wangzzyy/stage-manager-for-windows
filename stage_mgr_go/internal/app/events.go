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
func (a *App) syncHooks() {
	a.syncWinTab()
	a.syncWinDesktop()
	a.syncCBT()
}

func (a *App) hookEvents() {
	a.unhook = winapi.HookWinEvents(func(event uint32, h winapi.HWND) {
		defer tookLong(time.Now(), func() string { return fmt.Sprintf("win event %#x for %x", event, h) })
		a.onWinEvent(event, h)
	},
		[2]uint32{winapi.EventSystemForeground, winapi.EventSystemForeground},
		[2]uint32{winapi.EventSystemMoveSizeStart, winapi.EventSystemMoveSizeEnd},
		[2]uint32{winapi.EventSystemMinimizeStart, winapi.EventSystemMinimizeStart},
		[2]uint32{winapi.EventSystemMinimizeEnd, winapi.EventSystemMinimizeEnd},
		[2]uint32{winapi.EventObjectCreate, winapi.EventObjectHide},
		[2]uint32{winapi.EventObjectLocationChange, winapi.EventObjectNameChange},
		[2]uint32{winapi.EventObjectStateChange, winapi.EventObjectStateChange},
		[2]uint32{winapi.EventObjectCloaked, winapi.EventObjectUncloaked},
	)
	a.syncHooks()
}


func (a *App) wantsWinDesktop() bool {
	return a.minimizeMode()!=minimizeOff && slices.ContainsFunc(a.displays,a.managed)
}
func (a *App) syncWinDesktop() {
	want := a.wantsWinDesktop()
	if want == (a.unhookWinDesktop != nil) { return }
	if !want { a.unhookWinDesktop(); a.unhookWinDesktop = nil; return }
	unhook, err := winapi.HookWinDesktop(func() { post(a.clearStages) })
	if err != nil { log.Println("stagebar: taking Win+D/Win+M:", err) } else { a.unhookWinDesktop = unhook }
}
func (a *App) stagesToClear() []*display {
	var out []*display
	for _, d := range a.displays { if a.managed(d) && len(a.heading(d)) > 0 { out = append(out, d) } }
	return out
}
func (a *App) clearStages() {
	if !a.ready || a.minimizeMode()==minimizeOff { return }
	for _, d := range a.stagesToClear() { a.switchStage(d, nil, 0, false, false) }
}
func minimizeNext(d *display, app string) []string {
	if !d.model.OnStage(app) { return nil }
	if prev := d.model.Previous(); prev != nil { return prev }
	return []string{}
}
type minimizeMode uint8

const (
	minimizeOff minimizeMode = iota
	minimizeNative
	minimizeToStrip
)

func (a *App) minimizeMode() minimizeMode {
	if a.quitting || !a.settings.HideInactive { return minimizeOff }
	if a.settings.MinimizeToStrip { return minimizeToStrip }
	return minimizeNative
}

type minimizeStep uint8

const (
	minimizeIconic minimizeStep = iota
	minimizeRestoring
	minimizeDone
)

type minimizeTarget struct {
	d *display
	app string
	root winapi.HWND
	mode minimizeMode
	step minimizeStep
	timer *time.Timer
	watchdog *time.Timer
}

const minimizeSettle = 100 * time.Millisecond
const minimizePoll = 16 * time.Millisecond

func (t *minimizeTarget) observe(iconic bool) (restore, done bool) {
	switch t.step {
	case minimizeIconic:
		if iconic { t.step=minimizeRestoring; return true,false }
	case minimizeRestoring:
		if !iconic { t.step=minimizeDone; return false,true }
	}
	return false,t.step==minimizeDone
}
func (a *App) onMinimizeStart(h winapi.HWND) {
	// WH_CBT has already allowed Shift+minimize through. Suppress the
	// asynchronous WinEvent path as well, or it would park the window anyway.
	var root winapi.HWND
	hasRoot := false
	if a.cbtHook != nil {
		root = catalog.RootOwner(h)
		hasRoot = true
		if a.cbtHook.ConsumeNativeMinimize(root) {
			if debugOn {
				debugf("minimize %x: Shift held, keep native minimization", h)
			}
			return
		}
	}
	mode:=a.minimizeMode()
	if !a.ready || mode==minimizeOff || a.park.IsParked(h) || a.minimizing[h]!=nil { return }
	if !hasRoot {
		root = catalog.RootOwner(h)
	}
	for _,w:=range a.windows {
		if w.HWND!=root { continue }
		if d:=a.stagedOn(w);d!=nil {
			t:=&minimizeTarget{d:d,app:a.groupKey(w),root:root,mode:mode}
			a.minimizing[h]=t
			t.watchdog=after(2*time.Second,func(){
				if a.minimizing[h]==t { a.endMinimize(h,t);a.refreshSoon() }
			})
			t.timer=after(0,func(){a.finishMinimize(h)})
		}
		return
	}
}
func (a *App) calmWanted(w catalog.Window) bool {
	return a.minimizeMode()==minimizeToStrip && a.stagedOn(w)!=nil
}

func (t *minimizeTarget) stop() {
	if t.timer!=nil { t.timer.Stop();t.timer=nil }
	if t.watchdog!=nil { t.watchdog.Stop();t.watchdog=nil }
}

func (a *App) livenLater(ws []catalog.Window) {
	if len(ws)==0{return}
	after(700*time.Millisecond,func(){for _,w:=range ws{a.liven(w)}})
}
func (a *App) syncCalm() {
	if a.calm == nil { a.calm = map[winapi.HWND]bool{} }
	want := map[winapi.HWND]bool{}
	for _, w := range a.windows { if a.calmWanted(w) { want[w.HWND] = true } }
	for h := range a.calm {
		if !want[h] {
			delete(a.calm,h)
			if winapi.IsWindow(h) { winapi.SetTransitionsDisabled(h,false) }
		}
	}
	for h := range want {
		if !a.calm[h] { a.calm[h] = true; winapi.SetTransitionsDisabled(h,true) }
	}
}

func (a *App) syncCBT() {
	want := a.minimizeMode() == minimizeToStrip && a.wantsWinDesktop()
	if !want {
		if a.cbtHook != nil {
			a.cbtHook.Close()
			a.cbtHook = nil
		}
		if a.cbtNotify != nil {
			a.cbtNotify.Close()
			a.cbtNotify = nil
		}
		return
	}
	if a.cbtNotify == nil {
		notify, err := winapi.NewMessageWindow(func(msg uint32, wParam, lParam uintptr) bool {
			if msg != winapi.MessageCBTMinimize {
				return false
			}
			h := winapi.HWND(wParam)
			if !winapi.IsWindow(h) {
				return true
			}
			if a.cbtHook == nil || !a.cbtHook.Valid(h, lParam) {
				if a.cbtHook != nil {
					_ = a.cbtHook.AllowNext(h)
				}
				winapi.Minimize(h)
				return true
			}
			a.minimizeClicked(h)
			return true
		})
		if err != nil {
			log.Println("stagebar: creating CBT notification window:", err)
			return
		}
		a.cbtNotify = notify
	}
	if a.cbtHook == nil {
		hook, err := winapi.NewCBTHook(a.cbtNotify.Handle())
		if err != nil {
			log.Println("stagebar: loading CBT minimize hook:", err)
			a.cbtNotify.Close()
			a.cbtNotify = nil
			return
		}
		a.cbtHook = hook
	}
	var targets []winapi.HWND
	for _, w := range a.windows {
		if a.calmWanted(w) && !a.park.IsParked(w.HWND) {
			targets = append(targets, w.HWND)
		}
	}
	if err := a.cbtHook.SyncTargets(targets); err != nil {
		log.Println("stagebar: updating CBT minimize targets:", err)
	}
}

func (a *App) minimizeClicked(h winapi.HWND) {
	if a.ready && a.minimizeMode()==minimizeToStrip && len(a.minimizing)==0 {
		if w,ok:=a.listed(h);ok {
			if d:=a.stagedOn(w);d!=nil {
				if debugOn {
					debugf("minimize request %x: stage window to its card", h)
				}
				a.minimizeWindowToCard(d, w)
				return
			}
		}
	}
	if debugOn {
		debugf("minimize request %x: native minimize", h)
	}
	if a.cbtHook != nil {
		_ = a.cbtHook.AllowNext(h)
	}
	winapi.Minimize(h)
}
func (a *App) liven(w catalog.Window) {
	switch {
	case !winapi.IsWindow(w.HWND):
	case a.calmWanted(w):
		a.calm[w.HWND] = true
		case !a.calm[w.HWND]:
		winapi.SetTransitionsDisabled(w.HWND,false)
	}
}
// minimizeWindowToCard removes the clicked window's app group from the
// stage. switchStage then flies and parks every window in that group as one
// card, while leaving all other app groups on the stage untouched.
func (a *App) minimizeWindowToCard(d *display, w catalog.Window) {
	if d == nil || w.HWND == 0 || !winapi.IsWindow(w.HWND) || !d.model.OnStage(a.groupKey(w)) {
		return
	}
	a.fg.h = 0
	if a.fg.timer != nil {
		a.fg.timer.Stop()
		a.fg.timer = nil
	}
	next := slices.DeleteFunc(a.heading(d), func(app string) bool { return app == a.groupKey(w) })
	a.switchStage(d, next, 0, false, false)
}

func (a *App) minimizeTo(d *display,next []string) {
	a.fg.h = 0
	if a.fg.timer != nil { a.fg.timer.Stop(); a.fg.timer = nil }
	a.switchStage(d,next,0,len(next)>0,false)
}
func (a *App) finishMinimize(h winapi.HWND) {
	t:=a.minimizing[h]
	if t==nil { return }
	t.timer=nil
	if a.minimizeMode()!=t.mode || !a.live(t.d) || !winapi.IsWindow(h) || winapi.IsHung(h) {
		a.endMinimize(h,t);a.refreshSoon();return
	}
	iconic:=winapi.IsIconic(h)
	if t.mode==minimizeNative {
		if !iconic { t.timer=after(minimizePoll,func(){a.finishMinimize(h)}); return }
		t.watchdog.Stop()
		t.timer=after(minimizeSettle,func(){a.settleMinimize(h)})
		return
	}
	restore,done:=t.observe(iconic)
	if restore { winapi.ShowNoActivate(h) }
	if !done || !winapi.IsWindowVisible(h) {
		t.timer=after(minimizePoll,func(){a.finishMinimize(h)})
		return
	}
	a.endMinimize(h,t);a.refreshSoon()
	if next:=minimizeNext(t.d,t.app); next!=nil { a.minimizeTo(t.d,next) }
}
func (a *App) endMinimize(h winapi.HWND,t *minimizeTarget) {
	if a.minimizing[h]!=t { return }
	t.stop()
	delete(a.minimizing,h)
}

func (a *App) settleMinimize(h winapi.HWND) {
	t:=a.minimizing[h]
	if t==nil { return }
	t.timer=nil
	a.endMinimize(h,t)
	a.refreshSoon()
	if a.minimizeMode()!=minimizeNative || !a.live(t.d) { return }
	a.windows=a.cat.Windows()
	var left []catalog.Window
	for _,w:=range a.windows {
		if w.HWND!=t.root && !a.hidden(w) && !a.excluded(w) && a.stagedOn(w)==t.d { left=append(left,w) }
	}
	if len(left)==0 {
		prev:=t.d.model.Previous()
		if debugOn {
			debugf("minimized %x, last on the stage: back to %v",h,prev)
		}
		if prev!=nil { a.minimizeTo(t.d,prev) }
		return
	}
	fg:=catalog.RootOwner(winapi.Foreground())
	if debugOn {
		debugf("minimized %x, %d left on the stage, foreground %x parked=%v",h,len(left),fg,a.park.IsParked(fg))
	}
	if a.park.IsParked(fg) { winapi.Activate(left[0].HWND) }
}

// snapAssistStageApps appends a Snap Assist window's app to the stage it
// complements. An empty stage is not a merge target; an app already on the
// stage needs no switch.
func snapAssistStageApps(current []string, app string) []string {
	if len(current) == 0 || app == "" || slices.Contains(current, app) {
		return nil
	}
	next := slices.Clone(current)
	return append(next, app)
}

// snapAssistFollowedStageApps expands only a system-followed switch. An
// explicit card pick must remain a replacement even if its HWND is still
// waiting for Snap Assist geometry to settle.
func snapAssistFollowedStageApps(current []string, app string, followed bool) []string {
	if !followed {
		return nil
	}
	return snapAssistStageApps(current, app)
}

// joinSnapAssistWindowToStage makes the second snapped window a member of
// the first window's stage. The HWND keeps its own dragRestore snapshot, so
// the merged card still restores every window's native placement separately.
func (a *App) joinSnapAssistWindowToStage(h winapi.HWND) bool {
	if a == nil || h == 0 {
		return false
	}
	snapshot, ok := a.dragHints[h]
	if !ok || snapshot.mode != windowDragSnapped {
		if debugOn {
			debugf("Snap Assist join rejected hwnd=%x hint_present=%v mode=%d frame=%+v snap=%+v", h, ok, snapshot.mode, snapshot.frame, snapshot.snap)
		}
		return false
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if i < 0 {
		if debugOn {
			debugf("Snap Assist join rejected hwnd=%x: HWND absent from refreshed catalog windows=%d", h, len(a.windows))
		}
		return false
	}
	w := a.windows[i]
	d := a.displayOf(w)
	if d == nil || !a.managed(d) {
		if debugOn {
			debugf("Snap Assist join rejected hwnd=%x app=%q: display=%v managed=%v frame=%+v home=%+v", h, a.groupKey(w), d, d != nil && a.managed(d), w.Frame, a.home(w))
		}
		return false
	}
	current := a.heading(d)
	next := snapAssistStageApps(current, a.groupKey(w))
	if len(next) == 0 {
		if debugOn {
			debugf("Snap Assist join no-op hwnd=%x app=%q current_stage=%v", h, a.groupKey(w), current)
		}
		return false
	}
	if debugOn {
		debugf("Snap Assist joins hwnd=%x app=%q to stage=%v", h, a.groupKey(w), next)
	}
	a.switchStage(d, next, h, true, false)
	return true
}

// scheduleSnapAssistHint waits for the Shell's complementary Snap Layout to
// settle. LOCATIONCHANGE can arrive for intermediate rectangles; capturing
// the first one permanently poisons both the card origin and native restore.
// snapAssistGeometryChanged distinguishes a Shell snap-cell move from
// parking/unparking notifications. Both ordinary parking operations and
// Snap Assist temporarily retain a parking record, but only Snap Assist
// returns the HWND on-screen at geometry different from its saved home.
func snapAssistGeometryChanged(current, home winapi.Rect) bool {
	return !current.Empty() && !home.Empty() &&
		!winapi.MostlyOffscreen(current) && current != home
}

const snapAssistCandidateLifetime = 2 * time.Second

type snapAssistCandidate struct {
	home    winapi.Rect
	expires time.Time
}

func snapAssistCandidateMatches(candidate snapAssistCandidate, current winapi.Rect, now time.Time) bool {
	return !now.After(candidate.expires) && snapAssistGeometryChanged(current, candidate.home)
}

// rememberSnapAssistCandidate records only a foreground-selected parked
// window with no pre-existing native restore transaction. The selection
// provenance survives UnparkUnder deleting the parking record; the later
// LOCATIONCHANGE still has to prove a new on-desktop geometry.
func (a *App) rememberSnapAssistCandidate(h winapi.HWND) {
	if a == nil || a.park == nil || h == 0 ||
		!a.park.HasParkingRecord(h) || a.park.HasRestoreState(h) {
		return
	}
	home, ok := a.park.Home(h)
	if !ok || home.Empty() {
		return
	}
	if a.snapAssistCandidates == nil {
		a.snapAssistCandidates = make(map[winapi.HWND]snapAssistCandidate)
	}
	a.snapAssistCandidates[h] = snapAssistCandidate{
		home:    home,
		expires: time.Now().Add(snapAssistCandidateLifetime),
	}
	if debugOn {
		debugf("Snap Assist candidate armed hwnd=%x home=%+v", h, home)
	}
}

func (a *App) scheduleSnapAssistHint(h winapi.HWND) {
	if a == nil || h == 0 {
		return
	}
	// Capture the geometry from the LOCATIONCHANGE that proved Snap Assist
	// returned this parked HWND to an on-desktop snap cell. The Shell can
	// move the HWND again before the debounce expires; reading it only from
	// the timer would then sample Stage Manager's off-screen parking position.
	a.windows = a.cat.Windows()
	if !a.rememberDragHint(h) {
		if debugOn {
			debugf("Snap Assist sample rejected hwnd=%x listed=%v drag_active=%v current=%+v", h, a.isListed(h), a.drag != nil, winapi.WindowRect(h))
		}
		return
	}
	snapshot := a.dragHints[h]
	if debugOn {
		debugf("Snap Assist sample captured hwnd=%x mode=%d frame=%+v snap=%+v home=%+v work=%+v monitor=%+v", h, snapshot.mode, snapshot.frame, snapshot.snap, snapshot.home, snapshot.monitor.Work, snapshot.monitor.Monitor)
	}

	if a.snapAssistTimers == nil {
		a.snapAssistTimers = make(map[winapi.HWND]*time.Timer)
	}
	if timer := a.snapAssistTimers[h]; timer != nil {
		timer.Stop()
	}
	var timer *time.Timer
	timer = after(140*time.Millisecond, func() {
		// A later LOCATIONCHANGE may have restarted the debounce while this
		// callback was already queued. Only the newest sample may commit.
		if a.snapAssistTimers[h] != timer {
			return
		}
		if a.quitting || !winapi.IsWindow(h) {
			delete(a.snapAssistTimers, h)
			return
		}
		// Commit the geometry sampled at the qualifying on-desktop event;
		// do not recapture the HWND after Stage Manager has parked it again.
		if snapshot.mode == windowDragSnapped {
			a.dragRestore[h] = snapshot
			if a.park != nil {
				a.park.SetRestoreState(h, snapshot.parkingState())
			}
		}
		if a.settings.DWMContinuousCorrection {
			a.parkingLayoutDirty = true
		}
		// Refresh the still after the Shell transition settles, then merge.
		if a.media == nil {
			delete(a.snapAssistTimers, h)
			a.joinSnapAssistWindowToStage(h)
			a.refreshSoon()
			return
		}
		a.media.invalidate(h)
		finish := func() {
			if a.snapAssistTimers[h] == timer {
				delete(a.snapAssistTimers, h)
				a.redraw()
				a.joinSnapAssistWindowToStage(h)
				a.refreshSoon()
			}
		}
		a.media.capture([]winapi.HWND{h}, false, false, 700*time.Millisecond, func() {
			if a.media.pending[h] {
				a.media.whenReady(h, finish)
				return
			}
			finish()
		})
	})
	a.snapAssistTimers[h] = timer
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
		if debugOn {
			debugf("win+tab: overviews close")
		}
		a.closeOverviews(nil)
		return
	}
	a.openOverviews(a.displays, time.Now())
}

// forgetDestroyedWindow releases every HWND-keyed drag transaction when
// Windows reports that the native window no longer exists. In particular,
// a stale drag session must not influence the next window's move events.
func (a *App) forgetDestroyedWindow(h winapi.HWND) {
	if a == nil || h == 0 {
		return
	}
	if a.drag != nil && a.drag.h == h {
		if a.drag.dwell != nil {
			a.drag.dwell.Stop()
		}
		a.drag = nil
	}
	delete(a.dropHomes, h)
	delete(a.handoffHidden, h)
	if timer := a.snapAssistTimers[h]; timer != nil {
		timer.Stop()
		delete(a.snapAssistTimers, h)
	}
	delete(a.dragRestore, h)
	delete(a.dragHints, h)
	delete(a.snapped, h)
	delete(a.snapAssistCandidates, h)
	delete(a.activeWindowHandoffs, h)
	for _, d := range a.displays {
		if d == nil {
			continue
		}
		delete(d.zOrder, h)
		delete(d.cardZOrder, h)
		delete(d.cardZOrderPending, h)
	}
	if a.park != nil {
		a.park.ClearRestoreState(h)
	}
}

func (a *App) onWinEvent(event uint32, h winapi.HWND) {
	if a.quitting {
		return
	}
	switch event {
	case winapi.EventSystemMinimizeStart:
		a.onMinimizeStart(h)
		return
	case winapi.EventSystemMinimizeEnd:
		a.refreshSoon()
		return
	case winapi.EventSystemForeground:
		a.onForeground(h)
		return
	case winapi.EventSystemMoveSizeStart:
		a.startDrag(h)
		return
	case winapi.EventObjectCreate:
		// Root ownership is stable for this synchronous notification. Reuse
		// the result for both top-level-window checks in this event.
		root := winapi.Root(h)
		if root == h {
			// rememberZoomedWindow performs its own HWND validity check.
			a.rememberZoomedWindow(h)
		}
		if winapi.ClassName(h) == peekClass {
			a.peekStart(h)
			return
		}
		if root == h && a.settings.DWMContinuousCorrection {
			a.parkingLayoutDirty = true
			a.refreshSoon()
		}
		return
	case winapi.EventObjectDestroy:
		if h == a.peek {
			a.peekEnd()
			return
		}
		delete(a.zoomed, h)
		a.forgetDestroyedWindow(h)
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
		if a.settings.Mode == settings.Floating {
			// A native window drag can change the real HWND stacking order
			// without changing the strip's cached desired z-order. Refresh
			// coverage and invalidate that cache so the next pointer poll can
			// raise the strip over an exposed part without requiring a click.
			a.updateCovered()
			for _, d := range a.displays {
				if d.strip != nil {
					d.strip.zOrderKnown = false
					d.strip.syncZOrder()
				}
			}
		}
	case winapi.EventObjectStateChange:
		// Refresh only when the normal/maximized state actually changes;
		// Windows may emit duplicate state notifications for one transition.
		if a.settings.Mode == settings.Floating && a.zoomedStateChanged(h) {
			a.refreshStripZOrderForWindow(h)
		}
	case winapi.EventObjectLocationChange:
		// Root ownership is stable for this synchronous notification. Reuse
		// the result for both the Snap Assist branch and the floating-strip
		// coverage branch below.
		root := winapi.Root(h)
		// Some location-change paths need the same live rectangle for both
		// Snap Assist detection and parking-layout invalidation. Sample it
		// lazily so unrelated notifications do not pay for an extra query.
		var locationRect winapi.Rect
		hasLocationRect := false
		currentRect := func() winapi.Rect {
			if !hasLocationRect {
				locationRect = winapi.WindowRect(h)
				hasLocationRect = true
			}
			return locationRect
		}
		if a.drag != nil && h == a.drag.h {
			a.dragOver()
		} else if root == h {
			// Snap Assist's second window stays in its own stage/card. Its
			// location events are debounced because the Shell can report an
			// intermediate rectangle before the complementary snap cell lands.
			if a.park != nil && a.park.HasParkingRecord(h) {
				// Parking and ordinary unpark both raise LOCATIONCHANGE while
				// the return record still exists. Only treat an on-desktop
				// geometry change away from the saved home as Snap Assist;
				// otherwise a parked card can leave a capture debounce pending
				// and make the next explicit card pick wait for it.
				if home, ok := a.park.Home(h); ok {
					current := currentRect()
					changed := snapAssistGeometryChanged(current, home)
					if debugOn {
						debugf("Snap Assist location candidate hwnd=%x current=%+v saved_home=%+v escaped=%v changed=%v", h, current, home, !a.park.IsParked(h), changed)
					}
					if changed {
						a.scheduleSnapAssistHint(h)
					}
				}
			} else {
				captured, scheduled := false, false
				if candidate, ok := a.snapAssistCandidates[h]; ok {
					now := time.Now()
					if now.After(candidate.expires) {
						delete(a.snapAssistCandidates, h)
					} else {
						// Capture at this event, then require an actual snapped
						// frame. An ordinary unpark at Home only refreshes hints.
						captured = a.rememberDragHint(h)
						if captured {
							// The first successfully captured post-unpark
							// location consumes the provenance. This prevents
							// a later unrelated user snap from being mistaken
							// for the original Snap Assist selection.
							delete(a.snapAssistCandidates, h)
							candidateRect := currentRect()
							if a.dragHints[h].mode == windowDragSnapped &&
								snapAssistCandidateMatches(candidate, candidateRect, now) {
								if debugOn {
									debugf("Snap Assist candidate confirmed hwnd=%x current=%+v saved_home=%+v", h, candidateRect, candidate.home)
								}
								a.scheduleSnapAssistHint(h)
								scheduled = true
							}
						}
					}
				}
				if !scheduled {
					if !captured {
						captured = a.rememberDragHint(h)
					}
					if captured {
						a.refreshSoon()
					}
				}
			}
		}
		// A size change affects the title-bar stack; position-only moves do not.
		if a.settings.DWMContinuousCorrection {
			_, snapAssistPending := a.snapAssistTimers[h]
			sizeChanged := a.parkingSizeChanged(h, currentRect)
			displayChanged := (a.drag == nil || a.drag.h != h) && a.parkingDisplayChanged(h)
			if !snapAssistPending && (sizeChanged || displayChanged) {
				a.parkingLayoutDirty = true
				a.refreshSoon()
			}
		}
		// Snap Layout transitions are reported as LOCATIONCHANGE rather
		// than STATECHANGE. Refresh once when a window enters or leaves a
		// snapped cell; duplicate geometry notifications are ignored.
		// Parked HWNDs are moved by the app itself and cannot cover the
		// floating strip. Keep them out of the hot coverage/Snap path, as
		// in the original location-change handling.
		if a.settings.Mode == settings.Floating && root == h && !a.park.IsParked(h) {
			if changed, frame := a.snappedStateChanged(h); changed {
				// Reuse the frame already read by snappedStateChanged.
				a.refreshStripZOrderForWindowAt(h, frame)
			} else {
				a.scheduleStripCoverageRefresh()
			}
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


 // rememberZoomedWindow records a window's maximize state once. Existing
 // entries are advanced only by an actual state-change notification.
func (a *App) rememberZoomedWindow(h winapi.HWND) {
	if a.zoomed == nil {
		a.zoomed = make(map[winapi.HWND]bool)
	}
	if _, ok := a.zoomed[h]; ok {
		return
	}
	if h == 0 || !winapi.IsWindow(h) {
		return
	}
	a.zoomed[h] = winapi.IsZoomed(h)
}

func (a *App) rememberZoomedWindows() {
	for _, w := range a.windows {
		a.rememberZoomedWindow(w.HWND)
	}
}

// zoomedStateChanged consumes duplicate notifications and reports only a
// real transition between normal and maximized.
func (a *App) zoomedStateChanged(h winapi.HWND) bool {
	if h == 0 || !winapi.IsWindow(h) {
		return false
	}
	if a.zoomed == nil {
		a.zoomed = make(map[winapi.HWND]bool)
	}
	current := winapi.IsZoomed(h)
	previous, known := a.zoomed[h]
	a.zoomed[h] = current
	return known && previous != current
}

// snapZOrderStateChanged reports only transitions after a window's state
// has been observed. The initial observation establishes a baseline.
func snapZOrderStateChanged(previous, known, current bool) bool {
	return known && previous != current
}

// snapZOrderGeometryChanged excludes position-only moves such as shaking.
func snapZOrderGeometryChanged(previous, current winapi.Rect) bool {
	return previous.W() != current.W() || previous.H() != current.H()
}

type snappedWindowState struct {
	frame   winapi.Rect
	snapped bool
}

// snappedStateChanged ignores position-only movement. A Snap Layout transition
// changes the cell dimensions; ordinary window shaking must not refresh the
// strip's z-order merely because a transient rectangle happens to align to
// the Snap Layout grid.
func (a *App) snappedStateChanged(h winapi.HWND) (bool, winapi.Rect) {
	if h == 0 {
		return false, winapi.Rect{}
	}
	if a.snapped == nil {
		a.snapped = make(map[winapi.HWND]snappedWindowState)
	}
	frame := winapi.FrameBounds(h)
	if frame.Empty() {
		return false, winapi.Rect{}
	}
	previous, known := a.snapped[h]
	current := snappedWindowState{frame: frame}
	// Ordinary moves and shake gestures preserve frame dimensions. Skip
	// monitor lookup and Snap Layout classification for those notifications.
	if known && !snapZOrderGeometryChanged(previous.frame, frame) {
		current.snapped = previous.snapped
		a.snapped[h] = current
		return false, frame
	}
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(frame))
	current.snapped = snappedFrame(frame, monitor.Work)
	a.snapped[h] = current
	changed := snapZOrderStateChanged(previous.snapped, known, current.snapped) &&
		snapZOrderGeometryChanged(previous.frame, current.frame)
	return changed, frame
}

// scheduleStripCoverageRefresh coalesces the LOCATIONCHANGE burst generated
// while a window is being dragged. A non-resetting short timer keeps coverage
// responsive during continuous movement without recomputing it for every event.
func (a *App) scheduleStripCoverageRefresh() {
	if a.quitting || a.coverTimer != nil {
		return
	}
	a.coverTimer = after(50*time.Millisecond, a.updateCovered)
}

func (a *App) refreshStripZOrderForWindow(h winapi.HWND) {
	if a.quitting || h == 0 || winapi.Root(h) != h {
		return
	}
	a.refreshStripZOrderForWindowAt(h, winapi.FrameBounds(h))
}

func (a *App) refreshStripZOrderForWindowAt(h winapi.HWND, frame winapi.Rect) {
	if a.quitting || h == 0 || frame.Empty() {
		return
	}
	d := a.displayByHandle(winapi.MonitorFromRect(frame))
	if d == nil || d.strip == nil {
		return
	}
	if covered := a.covered(d); covered != d.covered {
		d.covered = covered
		d.strip.fullyCoveredAt = time.Time{}
		a.redraw()
	}
	// Re-evaluate the desired order, but let syncZOrder skip the native
	// SetWindowPos when the effective topmost state has not changed.
	d.strip.syncZOrder()
}

func (a *App) updateCovered() {
	if a.coverTimer != nil {
		a.coverTimer.Stop()
		a.coverTimer = nil
	}
	changed := false
	for _, d := range a.displays {
		if c := a.covered(d); c != d.covered {
			d.covered, changed = c, true
			if d.strip != nil {
				d.strip.fullyCoveredAt = time.Time{}
				d.strip.syncZOrder()
			}
		}
	}
	if changed {
		a.redraw()
	}
}

// onForeground follows the user to another window: its app takes the stage.
func (a *App) onForeground(h winapi.HWND) {
	if !a.ready {
		return
	}
	if len(a.minimizing) > 0 { return }
	// Ignore excluded windows before changing foreground history or starting
	// the debounce timer. Waiting until settleForeground is too late: another
	// queued foreground/refresh event can otherwise act on the intermediate
	// foreground and disturb the stage.
	rootOwner := winapi.HWND(0)
	if h != 0 {
		rootOwner = catalog.RootOwner(h)
	}
	if a.excludedHandleWithRootOwner(h, rootOwner) {
		// An excluded foreground window must also invalidate any older
		// foreground event still waiting in the debounce timer. Otherwise
		// settleForeground may follow that stale event after the user has
		// already focused an excluded window.
		if a.fg.timer != nil {
			a.fg.timer.Stop()
			a.fg.timer = nil
		}
		a.fg.h, a.fg.tries = 0, 0
		a.fg.prev = rootOwner
		if debugOn {
			debugf("foreground %x ignored: excluded; pending switch cancelled", h)
		}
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
	a.fg.prev = rootOwner
	if a.settings.StageList {
		// The list of the stage's windows rings the one the user is in.
		a.redraw()
	}
	if debugOn {
		debugf("foreground %x %q at %v iconic=%v parked=%v", h, winapi.ClassName(h), winapi.WindowRect(h), winapi.IsIconic(h), a.park.IsParked(rootOwner))
	}
	if catalog.IsDesktop(h) {
		// Clicking the wallpaper sends the stage to the strip, as on macOS.
		// The button check keeps Win+D and the like out of it.
		d := a.desktopClick()
		if debugOn {
			debugf("desktop clicked, clears %v", d != nil)
		}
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
	return a.excludedHandleWithRootOwner(h, catalog.RootOwner(h))
}

// excludedHandleWithRootOwner checks exclusions using the owner-chain result
// already sampled by the foreground event handler.
func (a *App) excludedHandleWithRootOwner(h, owner winapi.HWND) bool {
	if h == 0 {
		return false
	}
	// Foreground notifications may identify an owned popup rather than the
	// top-level window listed by Catalog. Check the event HWND, its root,
	// and its visible owner separately: RootOwner alone can resolve a popup
	// to a different executable and hide the excluded process identity.
	root := winapi.Root(h)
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
		if debugOn {
			debugf("foreground %x is %x now", h, fg)
		}
		h, a.fg.h = fg, fg
	}
	if h == 0 || a.busy {
		if debugOn {
			debugf("foreground %x waits: busy=%v", h, a.busy)
		}
		return
	}
	root := catalog.RootOwner(h)
	a.windows = a.cat.Windows()
	// The system foreground may have changed while the debounce timer was
	// pending. Re-check against the fresh catalog, not just the event HWND
	// that originally scheduled this callback. The root-owner result above
	// is still the same sample for this synchronous settle callback.
	if a.excludedHandleWithRootOwner(h, root) {
		if debugOn {
			debugf("foreground %x (root %x) ignored at settle: excluded", h, root)
		}
		a.fg.h, a.fg.tries = 0, 0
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
	if debugOn {
		debugf("foreground settled on %q (%s) busy=%v", w.Title, func() string {
		if d == nil {
			return "no display"
		}
		return d.mon.Device
	}(), a.busy)
	}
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
	// The foreground-selected window may be unparked by the switch handoff
	// before Shell posts its final Snap Assist LOCATIONCHANGE. Preserve its
	// selection provenance and original home across that record deletion.
	a.rememberSnapAssistCandidate(w.HWND)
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
		if debugOn {
			debugf("closed %x on %s: the stage keeps %q", c.h, c.d.mon.Device, w.Title)
		}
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
				if debugOn {
					t0 := time.Now()
					mygo.RunOnMain(poll)
					pollStats.add(time.Since(t0))
				} else {
					mygo.RunOnMain(poll)
				}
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
		if debugOn {
			debugf("poll: %.1f/s, wait avg %v, peak %v", float64(ps.n)/el.Seconds(), ps.sum/time.Duration(ps.n), ps.peak)
		}
		*ps = pollRate{since: time.Now()}
	}
}
