package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// switchStage makes next the apps on a display's stage. The windows
// leaving shrink into their cards while the arriving ones grow out of
// theirs; then the real windows take over. A switch that follows the user
// elsewhere (followed), as the taskbar, Alt+Tab or a new app take them,
// has the system already showing the window they went to, often with an
// animation of its own: the leaving windows fade where they are, under
// it, rather than fly over it, and their cards slide into the strip.
func (a *App) switchStage(d *display, next []string, focus winapi.HWND, activate, followed bool) {
	if d != nil {
		debugf("switchStage call display=%s requested_next=%v focus=%x activate=%v followed=%v current_stage=%v heading=%v busy=%v",
			d.mon.Device, slices.Clone(next), focus, activate, followed, d.model.Stage(), a.heading(d), a.busy)
	}
	a.start(&switchRequest{d: d, next: next, focus: focus, activate: activate, followed: followed})
}

// start carries out a switch request, or, while another switch runs, has it
// take over from that one.
func (a *App) start(r *switchRequest) {
	d, next, focus, activate, followed := r.d, r.next, r.focus, r.activate, r.followed
	if d != nil {
		var runningNext, previousQueued []string
		if a.running != nil && a.running.d == d {
			runningNext = slices.Clone(a.running.next)
		}
		if previous := a.queued[d]; previous != nil {
			previousQueued = slices.Clone(previous.next)
		}
		debugf("switch request begin id=%p display=%s next=%v focus=%x activate=%v followed=%v restore_handles=%v current_stage=%v heading=%v busy=%v running_id=%p running_next=%v previous_queued=%v",
			r, d.mon.Device, slices.Clone(next), focus, activate, followed, r.restoreHandles,
			d.model.Stage(), a.heading(d), a.busy, a.running, runningNext, previousQueued)
	}
	if !a.live(d) {
		debugf("switch request ignored id=%p: display is not managed", r)
		return
	}
	// A fresh request supersedes any older request that was merely waiting
	// for Snap Assist to settle. A timer retry is the sole exception: it
	// must still own the deferred slot for this display.
	if pending := a.deferredSwitches[d]; pending != nil {
		if pending != r {
			if timer := a.deferredSwitchTimers[d]; timer != nil {
				timer.Stop()
			}
			delete(a.deferredSwitches, d)
			delete(a.deferredSwitchTimers, d)
			debugf("switch deferred request superseded display=%s old_id=%p new_id=%p", d.mon.Device, pending, r)
		} else {
			delete(a.deferredSwitches, d)
			delete(a.deferredSwitchTimers, d)
		}
	}
	if a.busy {
		// Keep only the latest request and immediately hand the in-air
		// windows to it. Card picks must remain interruptible during flight.
		previous := a.queued[d]
		debugf("switch request queued id=%p display=%s replacing_queued_id=%p replacing_next=%v running_id=%p running_next=%v requested_next=%v interrupt=true",
			r, d.mon.Device, previous, func() []string { if previous != nil { return slices.Clone(previous.next) }; return nil }(),
			a.running, func() []string { if a.running != nil { return slices.Clone(a.running.next) }; return nil }(), slices.Clone(next))
		a.queued[d] = r
		a.flights.interrupt(d)
		return
	}
	sw := newStopwatch()
	a.windows = a.cat.Windows()
	// Do not build a card flight from a Snap Assist HWND while the Shell is
	// still changing its snap cell. The debounced handler will refresh its
	// frame and still, then this request can calculate its poses from final
	// geometry instead of animating from a transient rectangle or old image.
	for _, w := range a.windows {
		app := a.groupKey(w)
		if !slices.Contains(next, app) || a.snapAssistTimers[w.HWND] == nil {
			continue
		}
		// Foreground follows Snap Assist before its still/geometry debounce
		// completes. Expand the pending singleton request against the stage
		// that was active before this window arrived; otherwise the delayed
		// retry would commit the second window as a standalone stage, and the
		// later join callback would see only that already-replaced stage.
		if merged := snapAssistFollowedStageApps(a.heading(d), app, followed); len(merged) > 0 {
			debugf("switch includes Snap Assist HWND=%x app=%q in stage=%v", w.HWND, app, merged)
			r.next = merged
			next = merged
		}
		debugf("switch waits for Snap Assist HWND=%x app=%q", w.HWND, app)
		var timer *time.Timer
		timer = after(170*time.Millisecond, func() {
			if a.deferredSwitches[d] != r || a.deferredSwitchTimers[d] != timer {
				return
			}
			delete(a.deferredSwitches, d)
			delete(a.deferredSwitchTimers, d)
			if !a.quitting {
				a.start(r)
			}
		})
		if a.deferredSwitches == nil {
			a.deferredSwitches = make(map[*display]*switchRequest)
		}
		if a.deferredSwitchTimers == nil {
			a.deferredSwitchTimers = make(map[*display]*time.Timer)
		}
		a.deferredSwitches[d] = r
		a.deferredSwitchTimers[d] = timer
		return
	}
	// Capture the live desktop Z order before any departing HWND is parked.
	// The snapshot is also the ordering authority for cards rebuilt later;
	// parked EnumWindows order is not a reliable substitute.
	a.captureStageZOrder(d)
	a.updateParkingLayout()
	sw.lap("list windows")
	groups := a.groupsOf(d)
	// The windows of a switch that was taken over are parked, and show on
	// the flight layer on their way.
	air := a.flights.airborne(d)
	var leaving []string
	var departing, arriving, restoreOnPick []catalog.Window
	if r.restoreHandles != nil {
		// A card-originated switch carries the exact HWND membership rendered by that card.
		// Do not infer restore ownership from app/group names: after a merge,
		// multiple real windows may share an app identity while only one owns
		// the saved pre-drag snap placement.
		restoreOnPick = restoreWindowsForHandles(r.restoreHandles, a.windows, a.dragRestore)
	}
	for _, g := range groups {
		in := slices.Contains(next, g.app)
		stays := in || !a.settings.HideInactive
		for _, w := range g.windows {
			_, aloft := air[w.HWND]
			switch {
			// A rapid successor can select a window that is still represented
			// by an airborne flight while its live HWND has not yet been parked.
			// It is logically arriving even though hidden() is still false; use
			// the inherited flight pose to reverse it smoothly toward the stage.
			case in && aloft:
				arriving = append(arriving, w)
			case a.hidden(w) && (in || aloft && stays):
				arriving = append(arriving, w)
			case !stays && (aloft || !a.hidden(w)):
				departing = append(departing, w)
				if !slices.Contains(leaving, g.app) {
					leaving = append(leaving, g.app)
				}
			}
		}
	}
	if activate && focus == 0 {
		// The front-most window of the apps coming in.
		for _, g := range groups {
			if slices.Contains(next, g.app) {
				focus = g.front().HWND
				break
			}
		}
	}
	// The windows fly and land overlapping as they did on the desktop, and
	// the one activated comes in front of the others, as it does on landing.
	slices.SortStableFunc(departing, frontFirst)
	if r.restoreHandles != nil {
		orderArrivingForCard(arriving, r.restoreHandles, focus, activate)
	} else {
		sortArrivingForOrdinarySwitch(arriving, focus, activate)
	}
	if len(departing)+len(arriving) == 0 {
		// A queued request can supersede a stopped trip but need no new
		// flights. In that case no successor handover will own its temporary
		// foreground suppression, so release it before returning.
		if visuals := a.deferredFlightVisuals[d]; len(visuals) > 0 {
			pending := handover{a: a, d: d, deferredVisuals: slices.Clone(visuals)}
			pending.restoreDeferredForegroundVisuals()
			delete(a.deferredFlightVisuals, d)
		}
		// A switch with no flights supersedes any interrupted landing state.
		// Stateful cards can remain visible when HideInactive is disabled (or
		// parking failed); restore their native mode even without a flight.
		clear(d.landing)
		r.commit(time.Now())
		if len(restoreOnPick) > 0 {
			var restoreParked []winapi.HWND
			for _, w := range restoreOnPick {
				winapi.SetTransitionsDisabled(w.HWND, true)
				if a.park.IsParked(w.HWND) {
					restoreParked = append(restoreParked, w.HWND)
				}
			}
			preserveStripForCardRestore(d.strip, restoreOnPick, a.dragRestore)
			restored := a.park.UnparkUnder(focus, restoreParked...)
			for _, w := range restoreOnPick {
				if state, ok := a.dragRestore[w.HWND]; ok {
					a.restoreCardWindowMode(w.HWND, state, restored[w.HWND], 0)
				}
			}
			returning := append([]catalog.Window(nil), restoreOnPick...)
			after(700*time.Millisecond, func() {
				for _, w := range returning {
					if winapi.IsWindow(w.HWND) {
						a.liven(w)
					}
				}
			})
		}
		if activate && focus != 0 {
			winapi.Activate(focus)
		}
		// This switch finishes without a handover landing callback. Apply
		// the complete order after any optional unpark, native-mode restore,
		// and activation, including when the card was already visible.
		if len(r.restoreHandles) > 0 && a.park != nil {
			a.applyCardZOrder(d, r.restoreHandles)
		}
		a.refresh()
		if d.strip != nil {
			d.strip.setSwitching(false)
		}
		return
	}
	a.busy = true
	debugf("switch %s to %v: departing %v arriving %v focus %x activate=%v followed=%v",
		d.mon.Device, next, hwnds(departing), hwnds(arriving), focus, activate, followed)
	r.focus = focus
	a.running = r
	// Stills taken as the pointer came to the strip are fresh enough, and
	// the windows in the air have theirs; the rest make do with what they
	// have rather than hold the flights still, unless they have no still.
	var hs []winapi.HWND
	for _, w := range departing {
		// An interrupted flight already owns the still it is showing.
		// Keep it for the next flight rather than recapturing mid-animation.
		if _, aloft := air[w.HWND]; aloft {
			continue
		}
		if a.settings.DWMContinuousCorrection {
			// Match the incoming-flight path: refresh every valid departing
			// window before its still is used to fly into its card.
			if winapi.IsWindow(w.HWND) {
				// This is an explicit switch capture, not a background refresh:
				// supersede any hover preview so the leaving flight uses the
				// newest frame requested for the transition.
				hs = append(hs, w.HWND)
			}
			continue
		}
		// Preserve the existing capture policy when continuous correction
		// is disabled.
		if st := a.media.still(w.HWND); st == nil || len(air) == 0 && (time.Since(st.at) > 2*time.Second || a.media.pending[w.HWND]) {
			hs = append(hs, w.HWND)
		}
	}
	sw.lap("sort")
	sw.report("switch: starting")
	// A card may have stayed under the pointer long enough to show a live
	// DWM preview while its still remains deliberately preserved underneath.
	// When that card is picked, refresh its still before cardPoses builds the
	// incoming flight, so the animation starts from the image just captured,
	// not the one from before the live preview appeared.
	if a.settings.DWMContinuousCorrection {
		for _, w := range arriving {
			// An interrupted flight already owns the still it is showing.
			// Keep using that image when the next switch takes over rather
			// than recapturing it in the middle of the animation.
			if _, aloft := air[w.HWND]; aloft {
				continue
			}
			if winapi.IsWindow(w.HWND) {
				// Supersede a still hover-preview capture if it is still
				// pending; the newest capture must be the one used to fly.
				hs = append(hs, w.HWND)
			}
		}
	}
	// A live-preview card needs its click-time still before the flight
	// starts. Keep the bounded wait short: while a click-time capture is
	// pending, every interrupted flight holds its last presented frame.
	// Late captures still refresh the card after the switch has begun.
	captureWait := 150 * time.Millisecond
	// Each leaving window gets a fresh still to fly into its card with.
	t0 := time.Now()
	a.media.capture(hs, false, false, captureWait, func() {
		debugf("switch: captured %d in %v", len(hs), time.Since(t0))
		sw := newStopwatch()
		defer sw.report("switch: setting the flights off")
		// The arriving windows grow out of the cards as they show now,
		// still turned and lifted by the pointer over them.
		from := a.flights.cardPoses(d, arriving, true)
		sw.lap("card poses")
		r.commit(time.Now())
		// Replace the previous switch's landing state only when the new
		// layout is ready. Until this point the old cards must stay hidden
		// behind the flights that are still being handed over.
		clear(d.landing)
		// Fading where they are, the windows land in no card: theirs
		// come in as new cards do.
		for _, app := range leaving {
			d.landing[app] = !followed
		}
		a.arrange(d, groups, time.Now())
		if len(leaving) > 0 {
			a.reveal(d, leaving[0])
		}
		if d.strip != nil && len(departing) > 0 {
			// Hold a floating strip open so the windows visibly land, and
			// a moment longer.
			d.strip.holdOpen(a.flightSpan() + 700*time.Millisecond)
		}
		a.redraw()
		sw.lap("arrange")
		// The windows fade under the one the user went to, unless that
		// one has yet to come in from its card itself. They fly as if
		// under one the user holds in a drag: the layer stays above all,
		// as one under a window being dragged gets few frames, and they
		// show nowhere over it.
		var below, hole winapi.HWND
		if focus != 0 && !a.park.IsParked(focus) {
			switch {
			case followed:
				below = focus
			case !activate:
				hole = focus
			}
		}
		front := below
		if hole != 0 {
			front = hole
		}
		h := handover{a: a, d: d, departing: departing, arriving: arriving, restoreOnPick: restoreOnPick, restoreHandles: slices.Clone(r.restoreHandles), deferredVisuals: slices.Clone(a.deferredFlightVisuals[d]), focus: focus, activate: activate, front: front}
		delete(a.deferredFlightVisuals, d)
		// Raise the strip only when the flight layer is about to start.
		// Doing this before window enumeration and still capture needlessly
		// adds a synchronous z-order change to the click-to-animation path.
		if d.strip != nil {
			d.strip.setSwitching(true)
		}
		a.flights.runWithAir(d, departing, arriving, from, air, followed, below, hole, h.takeOff, h.land, h.stop, h.done)
		sw.lap("flights")
	})
}

func hwnds(ws []catalog.Window) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = fmt.Sprintf("%x", w.HWND)
	}
	return out
}

func hwndStrings(hs []winapi.HWND) []string {
	out := make([]string, len(hs))
	for i, h := range hs {
		out[i] = fmt.Sprintf("%x", h)
	}
	return out
}

// cardRestoreMayCoverStrip identifies native restore modes whose returned
// frame can cover the strip and trigger covered-sidebar auto-hide.
func cardRestoreMayCoverStrip(mode windowDragMode) bool {
	return mode == windowDragMaximized || mode == windowDragSnapped
}

// preserveStripForCardRestore keeps a pointer-hovered strip revealed before
// restoring a native frame that may cover its card band. A snapped cell can
// span the full display height just like a maximized frame, so it needs the
// same protection when a merged card is picked.
func preserveStripForCardRestore(s *strip, windows []catalog.Window, snapshots map[winapi.HWND]windowDragSnapshot) {
	if s == nil {
		return
	}
	for _, w := range windows {
		if state, ok := snapshots[w.HWND]; ok && cardRestoreMayCoverStrip(state.mode) {
			s.keepVisibleForCardRestore()
			return
		}
	}
}

// handover swaps the real windows in under the flights.
type deferredForegroundVisual struct {
	hwnd    winapi.HWND
	cloaked bool
	alpha   bool
}

type handover struct {
	a                   *App
	d                   *display
	departing, arriving []catalog.Window
	restoreOnPick       []catalog.Window
	restoreHandles      []winapi.HWND // complete logical card order, including already-visible members
	deferredPark        []catalog.Window // foreground HWNDs stay foreground until the arriving focus takes over
	deferredVisuals     []deferredForegroundVisual // temporarily suppress their live surfaces while flights shrink
	focus               winapi.HWND
	activate            bool
	early               bool
	front               winapi.HWND // the window the others stay under
}

// takeOff runs once the flights cover the windows: the leaving windows go,
// and, as Windows does, the arriving window is activated before it flies
// rather than after it lands, so its title bar does not change color on
// arrival.
func (h *handover) takeOff() {
	logZOrderSnapshot("handover/takeoff-before", h.focus, winapi.Foreground())
	h.a.park.BeginEdgeZOrderBatch()
	defer h.a.park.EndEdgeZOrderBatch()
	foregroundRoot := catalog.RootOwner(winapi.Foreground())
	for _, w := range h.departing {
		// Moving the foreground HWND off-screen leaves Explorer with no
		// foreground window covering the auto-hide taskbar. Keep that HWND
		// on-screen until the arriving window has actually taken foreground.
		if h.activate && h.focus != 0 && w.HWND == foregroundRoot {
			h.deferredPark = append(h.deferredPark, w)
			h.suppressDeferredForeground(w.HWND)
			var layer winapi.HWND
			if h.a.flights != nil {
				if l := h.a.flights.layers[h.d.mon.Device]; l != nil {
					layer = l.hwnd
				}
			}
			var order []string
			winapi.EnumWindows(func(hwnd winapi.HWND) bool {
				order = append(order, fmt.Sprintf("%x:%08x:%q", hwnd, winapi.ExStyle(hwnd), winapi.Title(hwnd)))
				return len(order) < 16
			})
			verboseDebugf("stage park deferred foreground hwnd=%x focus=%x exstyle=%08x previous=%x previous_exstyle=%08x layer=%x layer_previous=%x zorder_top=%v",
				w.HWND, h.focus, winapi.ExStyle(w.HWND), winapi.PreviousWindow(w.HWND),
				winapi.ExStyle(winapi.PreviousWindow(w.HWND)), layer, winapi.PreviousWindow(layer), order)
			continue
		}
		before := winapi.WindowRect(w.HWND)
		cursor := winapi.Cursor()
		foreground := winapi.Foreground()
		immediate := false
		if _, draggedHome := h.a.dropHomes[w.HWND]; draggedHome {
			immediate = true
		}
		parked := h.a.parkWindow(w.HWND, immediate)
		taskbarTop, hasTaskbar := winapi.BottomTaskbarTop(winapi.MonitorInfo(h.d.mon.Handle))
		debugf("stage park request hwnd=%x title=%q immediate=%v parked=%v before=%+v after=%+v cursor=%+v foreground=%x taskbar_top=%d taskbar_known=%v",
			w.HWND, w.Title, immediate, parked, before, winapi.WindowRect(w.HWND), cursor, foreground, taskbarTop, hasTaskbar)
		// Edge parking uses SWP_ASYNCWINDOWPOS. Sample after the target GUI
		// thread has had time to process it, and correlate any Shell/taskbar
		// foreground transition with the pointer and the actual parked frame.
		for _, delay := range []time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1500 * time.Millisecond, 4 * time.Second} {
			delay := delay
			hwnd := w.HWND
			title := w.Title
			after(delay, func() {
				cur := winapi.Cursor()
				fg := winapi.Foreground()
				top, known := winapi.BottomTaskbarTop(winapi.MonitorInfo(h.d.mon.Handle))
				verboseDebugf("stage park sample hwnd=%x title=%q delay=%s valid=%v rect=%+v cursor=%+v foreground=%x taskbar_top=%d taskbar_known=%v",
					hwnd, title, delay, winapi.IsWindow(hwnd), winapi.WindowRect(hwnd), cur, fg, top, known)
			})
		}
		// A window dragged into the strip comes back where the drag began.
		if r, ok := h.a.dropHomes[w.HWND]; ok {
			h.a.park.Rehome(w.HWND, r)
			delete(h.a.dropHomes, w.HWND)
		}
	}
	logZOrderSnapshot("handover/takeoff-after", h.focus, winapi.Foreground())
	if h.activate && h.focus != 0 && !winapi.IsIconic(h.focus) {
		// Do not foreground a window while it is still parked off-screen.
		// The late activation in land() runs after UnparkUnder has restored
		// its native frame. This also avoids asking Explorer to reveal the
		// auto-hidden taskbar for an off-screen foreground window.
		top, known := winapi.BottomTaskbarTop(winapi.MonitorInfo(h.d.mon.Handle))
		debugf("activate deferred %x rect=%+v fg=%x taskbar_top=%d taskbar_known=%v",
			h.focus, winapi.WindowRect(h.focus), winapi.Foreground(), top, known)
	}
}

// land brings the arriving windows home under the flights, and shows the
// cards the departing ones flew into under theirs.
func (h *handover) land() {
	if !h.a.live(h.d) { return }
	clear(h.d.landing)
	h.a.redraw()
	var parked []winapi.HWND
	returning := append([]catalog.Window(nil), h.arriving...)
	for _, w := range h.restoreOnPick {
		winapi.SetTransitionsDisabled(w.HWND, true)
		if !slices.ContainsFunc(returning, func(x catalog.Window) bool { return x.HWND == w.HWND }) {
			returning = append(returning, w)
		}
		if h.a.park.IsParked(w.HWND) && !slices.Contains(parked, w.HWND) {
			parked = append(parked, w.HWND)
		}
	}
	for _, w := range h.arriving {
		// Coming back from outside the desktop, a window is faded in by
		// DWM; the flight already showed it arrive.
		winapi.SetTransitionsDisabled(w.HWND, true)
		switch {
		case h.a.park.IsParked(w.HWND):
			if !slices.Contains(parked, w.HWND) {
				parked = append(parked, w.HWND)
			}
		case winapi.IsIconic(w.HWND) && !(h.activate && !h.early && w.HWND == h.focus):
			winapi.ShowNoActivate(w.HWND)
		}
	}
	// A restored native frame can cover the strip before its hover
	// dismissal has run. Preserve the pointer-owned reveal for both
	// maximized frames and snapped cells that overlap the card band.
	preserveStripForCardRestore(h.d.strip, h.restoreOnPick, h.a.dragRestore)
	// Return all HWNDs to their saved homes in one z-order operation. The
	// parking service is the sole native-mode restore executor; it also
	// keeps a durable retry record if a native call fails.
	tracked := slices.Clone(parked)
	if h.front != 0 {
		tracked = append(tracked, h.front)
	}
	logZOrderSnapshot("handover/land-before-unpark", tracked...)
	restoredByParking := h.a.park.UnparkUnder(h.front, parked...)
	logZOrderSnapshot("handover/land-after-unpark-request", tracked...)
	for _, w := range h.restoreOnPick {
		if state, ok := h.a.dragRestore[w.HWND]; ok {
			// A rapid successor switch can inherit the previous trip's
			// temporary alpha suppression for this HWND. Remove that temporary
			// layered style and replace it with a DWM cloak before applying the
			// native snapped placement; otherwise the cloak request can fail
			// specifically because our own alpha fallback made the HWND layered.
			h.cloakDeferredForegroundForRestore(w.HWND)
			h.a.restoreCardWindowMode(w.HWND, state, restoredByParking[w.HWND], 0)
		}
	}
	if h.activate && !h.early && h.focus != 0 {
		ok := winapi.Activate(h.focus)
		debugf("activate late %x ok=%v fg=%x", h.focus, ok, winapi.Foreground())
		logZOrderSnapshot(fmt.Sprintf("handover/land-after-activate-ok-%v", ok), h.focus)
	}
	// Unpark and native-mode restoration may each affect the real stack.
	// Reapply the complete saved card order after the selected window has
	// taken foreground, including members that were already visible.
	if len(h.restoreHandles) > 0 && h.a.park != nil {
		h.a.applyCardZOrder(h.d, h.restoreHandles)
	}
	if len(h.deferredPark) > 0 {
		after(50*time.Millisecond, func() { h.parkDeferredForeground(0) })
	}
	h.a.livenLater(returning)
}

// parkDeferredForeground parks the former foreground window only after
// the newly selected HWND has taken foreground. Parking the old foreground
// first can leave the desktop without a foreground frame over an auto-hide
// taskbar, causing Explorer to reveal it during the flight handoff.
func (h *handover) suppressDeferredForeground(hwnd winapi.HWND) {
	if !winapi.IsWindow(hwnd) || winapi.IsCloaked(hwnd) {
		return // preserve a cloak owned by Windows or another handoff
	}
	// An interrupted successor can list the same foreground HWND as
	// departing while inheriting the previous trip's still-active alpha
	// suppression. Keep the original ownership record instead of trying to
	// layer an already-layered HWND a second time and reporting a false failure.
	for _, visual := range h.deferredVisuals {
		if visual.hwnd == hwnd && (visual.cloaked || visual.alpha) {
			return
		}
	}
	visual := deferredForegroundVisual{hwnd: hwnd}
	if winapi.SetCloaked(hwnd, true) {
		visual.cloaked = true
	} else if winapi.ExStyle(hwnd)&winapi.WsExLayered == 0 && winapi.SetTemporaryWindowAlpha(hwnd, 0) {
		// Do not touch an app's existing layered alpha: it cannot be read
		// back safely. The fallback is only for a window we can layer anew.
		visual.alpha = true
	} else {
		debugf("stage park deferred foreground visual suppression unavailable hwnd=%x", hwnd)
		return
	}
	h.deferredVisuals = append(h.deferredVisuals, visual)
	// The first flight frame is already covering the HWND. Wait for DWM to
	// apply suppression before the transparent layer starts shrinking.
	winapi.DwmFlush()
	debugf("stage park deferred foreground visually suppressed hwnd=%x cloak=%v alpha=%v",
		hwnd, visual.cloaked, visual.alpha)
}

// cloakDeferredForegroundForRestore converts an inherited temporary-alpha
// suppression into a DWM cloak before native restore. The temporary alpha
// fallback adds WS_EX_LAYERED; leaving that style in place can make the
// snapped restore's DWM cloak request fail, while its layered-alpha fallback
// correctly refuses to overwrite an HWND's existing layered state.
func (h *handover) cloakDeferredForegroundForRestore(hwnd winapi.HWND) {
	for i, visual := range h.deferredVisuals {
		if visual.hwnd != hwnd || !visual.alpha || visual.cloaked || !winapi.IsWindow(hwnd) {
			continue
		}
		winapi.RestoreTemporaryWindowAlpha(hwnd)
		if winapi.SetCloaked(hwnd, true) {
			visual.alpha = false
			visual.cloaked = true
			h.deferredVisuals[i] = visual
			winapi.DwmFlush()
			debugf("stage park deferred foreground suppression converted hwnd=%x alpha=false cloak=true", hwnd)
			return
		}
		// Leave the HWND non-layered so restoreWindowState can make its
		// own cloak attempt and, if needed, install its temporary-alpha fallback.
		// No DWM flush occurs between removing our alpha style and that attempt.
		visual.alpha = false
		h.deferredVisuals[i] = visual
		debugf("stage park deferred foreground suppression conversion unavailable hwnd=%x; native restore will retry suppression", hwnd)
		return
	}
}

func (h *handover) restoreDeferredForegroundVisual(hwnd winapi.HWND) bool {
	for i, visual := range h.deferredVisuals {
		if visual.hwnd != hwnd {
			continue
		}
		if winapi.IsWindow(hwnd) {
			if visual.cloaked && !winapi.SetCloaked(hwnd, false) {
				debugf("stage park deferred foreground uncloak failed hwnd=%x", hwnd)
				return false
			}
			if visual.alpha {
				winapi.RestoreTemporaryWindowAlpha(hwnd)
			}
			winapi.DwmFlush()
		}
		h.deferredVisuals = append(h.deferredVisuals[:i], h.deferredVisuals[i+1:]...)
		return true
	}
	return true
}

// releaseDeferredForegroundVisual waits until the old foreground HWND has
// physically left the display before revealing it. Parking may use async
// SetWindowPos, so a successful request alone is not a presentation barrier.
func (h *handover) releaseDeferredForegroundVisual(hwnd winapi.HWND, attempt int) {
	if !winapi.IsWindow(hwnd) {
		h.restoreDeferredForegroundVisual(hwnd)
		return
	}
	winapi.DwmFlush()
	frame := winapi.FrameBounds(hwnd)
	if frame.Intersects(winapi.MonitorInfo(h.d.mon.Handle).Monitor) && attempt < 20 {
		after(25*time.Millisecond, func() { h.releaseDeferredForegroundVisual(hwnd, attempt+1) })
		return
	}
	if frame.Intersects(winapi.MonitorInfo(h.d.mon.Handle).Monitor) {
		debugf("stage park deferred foreground remained on display hwnd=%x frame=%+v; restoring visual state", hwnd, frame)
	}
	if !h.restoreDeferredForegroundVisual(hwnd) && attempt < 20 {
		after(25*time.Millisecond, func() { h.releaseDeferredForegroundVisual(hwnd, attempt+1) })
	}
}

func (h *handover) restoreDeferredForegroundVisuals() {
	for _, visual := range slices.Clone(h.deferredVisuals) {
		h.restoreDeferredForegroundVisual(visual.hwnd)
	}
}

func (h *handover) parkDeferredForeground(attempt int) {
	if len(h.deferredPark) == 0 {
		return
	}
	foreground := catalog.RootOwner(winapi.Foreground())
	if foreground != h.focus {
		if attempt < 20 {
			after(25*time.Millisecond, func() { h.parkDeferredForeground(attempt + 1) })
			return
		}
		debugf("stage park deferred foreground abandoned focus=%x foreground=%x windows=%v",
			h.focus, foreground, hwnds(h.deferredPark))
		h.restoreDeferredForegroundVisuals()
		h.deferredPark = nil
		return
	}
	h.a.park.BeginEdgeZOrderBatch()
	defer h.a.park.EndEdgeZOrderBatch()
	for _, w := range h.deferredPark {
		if !winapi.IsWindow(w.HWND) {
			h.restoreDeferredForegroundVisual(w.HWND)
			continue
		}
		parked := h.a.park.IsParked(w.HWND)
		if !parked {
			immediate := false
			if _, draggedHome := h.a.dropHomes[w.HWND]; draggedHome {
				immediate = true
			}
			parked = h.a.parkWindow(w.HWND, immediate)
		}
		if r, ok := h.a.dropHomes[w.HWND]; ok {
			h.a.park.Rehome(w.HWND, r)
			delete(h.a.dropHomes, w.HWND)
		}
		debugf("stage park deferred foreground hwnd=%x parked=%v rect=%+v foreground=%x",
			w.HWND, parked, winapi.WindowRect(w.HWND), foreground)
		if parked {
			hwnd := w.HWND
			after(25*time.Millisecond, func() { h.releaseDeferredForegroundVisual(hwnd, 0) })
		} else {
			h.restoreDeferredForegroundVisual(w.HWND)
		}
	}
	h.deferredPark = nil
}

// restoreCardWindowMode completes the single native-mode restore transaction
// for a window returning from a card. Parking owns the Win32 calls and durable
// journal; the app owns the immutable snapshot and retries until that restore
// succeeds or the HWND is destroyed.
func (a *App) restoreCardWindowMode(h winapi.HWND, state windowDragSnapshot, alreadyRestored bool, attempt int) {
	if !winapi.IsWindow(h) {
		delete(a.dragRestore, h)
		delete(a.dragHints, h)
		if a.park != nil {
			a.park.ClearRestoreState(h)
		}
		return
	}
	if a.drag != nil && a.drag.h == h {
		return
	}
	debugf("card restore: attempt hwnd=%x mode=%d attempt=%d already_restored=%v", h, state.mode, attempt+1, alreadyRestored)
	// If the original display disappeared while the card was parked, adapt
	// the saved normal placement and visible mode to the nearest live monitor.
	target := winapi.MonitorInfo(winapi.MonitorFromRect(state.home))
	state = state.onDisplay(target)
	a.dragRestore[h] = state

	restored := alreadyRestored
	if !restored && a.park != nil {
		restored = a.park.RestoreRemembered(h)
	}
	if restored {
		if a.park != nil {
			a.park.ClearRestoreState(h)
		}
		delete(a.dragRestore, h)
		if a.dragHints == nil {
			a.dragHints = make(map[winapi.HWND]windowDragSnapshot)
		}
		a.dragHints[h] = state
		debugf("card restore: native mode %d restored for %x", state.mode, h)
		return
	}

	// Recreate the journal if it was missing, then retry after Windows has
	// processed the first return-to-desktop position change.
	if attempt == 0 && a.park != nil {
		a.park.RememberRestoreState(h, state.home, state.parkingState())
	}
	if attempt < 3 {
		debugf("card restore: retry scheduled hwnd=%x mode=%d next_attempt=%d delay=90ms", h, state.mode, attempt+2)
		after(90*time.Millisecond, func() {
			current, ok := a.dragRestore[h]
			if !ok || current.mode != state.mode || current.home != state.home {
				return
			}
			a.restoreCardWindowMode(h, current, false, attempt+1)
		})
		return
	}
	debugf("card restore: native mode %d remains pending for %x after retries", state.mode, h)
}

// stop hands the switch over to the one asked for meanwhile, mid-flight:
// the windows stay parked, for it to fly on.
func (h *handover) stop() {
	// The next trip inherits these visual suppressions. Releasing them here
	// exposes the old foreground HWND during the capture gap, directly
	// beneath the stopped flight image, and makes rapid switches look static.
	if len(h.deferredVisuals) > 0 {
		h.a.deferredFlightVisuals[h.d] = slices.Clone(h.deferredVisuals)
	}
	h.a.busy, h.a.running = false, nil
	queued := h.a.runQueued(h.d)
	// Keep the old cards hidden only when this display is immediately
	// handed to another switch. That switch replaces the state together
	// with its new layout after capture; otherwise there is no landing
	// animation left to own the hidden cards.
	if !queued || h.a.running == nil || h.a.running.d != h.d {
		clear(h.d.landing)
		h.a.redraw()
		if h.d.strip != nil {
			h.d.strip.setSwitching(false)
		}
	}
}

// done ends the switch once the flights are gone.
func (h *handover) done() {
	// A successor can inherit a temporary suppression for a window that is
	// now arriving rather than departing. Such a handover has no deferredPark
	// entry, but must still release its inherited visual state after landing.
	if len(h.deferredVisuals) > 0 {
		h.restoreDeferredForegroundVisuals()
	}
	h.deferredPark = nil
	delete(h.a.deferredFlightVisuals, h.d)
	clear(h.d.landing)
	h.a.busy, h.a.running = false, nil
	h.a.ended(h.d)
}

// ended takes up, once a switch or the overview on display d is over, what
// waited for it: a switch asked for meanwhile, else a foreground change
// that came in.
func (a *App) ended(d *display) {
	a.refresh()
	if a.runQueued(d) {
		return
	}
	if d.strip != nil {
		d.strip.setSwitching(false)
	}
	if a.fg.h != 0 && a.fg.timer == nil {
		a.fg.timer = after(10*time.Millisecond, a.settleForeground)
	}
}

// switchRequest is a switch asked for while another ran, one per display.
type switchRequest struct {
	d        *display
	next     []string
	focus    winapi.HWND
	activate bool
	followed bool
	// restoreHandles is non-nil for a card-originated switch and records that card's
	// exact HWND membership. It survives queued switches and card merges.
	restoreHandles []winapi.HWND
	// split is the app whose set breaks into sets of one app each as the
	// stage changes (App.split), or "".
	split string
}

// commit makes the model of the request's display what the switch asks for.
// A set of the stage breaks up only now, together with the switch that takes
// some of its apps off, so that no switch dropped or taken over leaves the
// stage in pieces, each a card of the stage.
func (r *switchRequest) commit(now time.Time) {
	if r.split != "" {
		r.d.model.Split(r.split)
	}
	r.d.model.Switch(r.next, now)
}

// runQueued starts a switch asked for while one ran, if any: first that of
// display first, whose windows may hold in the air for it.
func (a *App) runQueued(first *display) bool {
	q := a.queued[first]
	for i := 0; q == nil && i < len(a.displays); i++ {
		q = a.queued[a.displays[i]]
	}
	if q == nil {
		// Those of displays since gone.
		clear(a.queued)
		return false
	}
	delete(a.queued, q.d)
	a.start(q)
	return true
}

// heading is the stage a display is on its way to: that of the switch
// asked for meanwhile, else that of the switch running, which may not
// have changed the model yet.
func (a *App) heading(d *display) []string {
	for _, r := range []*switchRequest{a.queued[d], a.running} {
		if r != nil && r.d == d {
			return slices.Clone(r.next)
		}
	}
	return d.model.Stage()
}

// freshenStage takes new stills of the windows on a display's stage.
func (a *App) freshenStage(d *display) {
	var hs []winapi.HWND
	for _, g := range d.onStage {
		for _, w := range g.windows {
			if a.hidden(w) || a.media.pending[w.HWND] {
				continue
			}
			if st := a.media.still(w.HWND); st == nil || time.Since(st.at) > time.Second {
				hs = append(hs, w.HWND)
			}
		}
	}
	// The strip that lists the stage's own card shows the new stills in it.
	var shown func()
	if a.settings.AllStages {
		shown = a.redraw
	}
	a.media.capture(hs, false, false, time.Second, shown)
}

// What a card asks for.
type action int

const (
	actPick action = iota
	actJoin
	actSplit
	actClose
	actOverview // asked for by the strip's button rather than a card
	actMove     // the card was dropped in the strip of another display
	actReorder  // the card was dragged up or down its strip
	actMerge    // the card rested on another card before being let go
	// A window of the list of the stage's windows (lineup.go), as a set
	// of its own, asks for these.
	actFront   // to come in front of the others on the stage
	actUnstage // for its app to leave the stage for the strip
	actKeepTogether
)

// request carries out what a card asks for once the frame is built. Tests
// set App.act to see the requests instead.
func (a *App) request(act action, d *display, s *set) {
	debugf("card request %d for %q", act, s.title())
	if a.act != nil {
		a.act(act, d, s)
		return
	}
	post(func() {
		switch act {
		case actPick:
			a.pick(d, s)
		case actJoin:
			a.join(d, s)
		case actSplit:
			a.split(d, s)
		case actClose:
			a.closeApps(s)
		case actFront:
			a.bringForward(s.front())
		case actUnstage:
			a.unstage(d, s)
		case actKeepTogether:
			a.toggleKeepTogether(s)
		}
	})
}

func (a *App) toggleKeepTogether(s *set) {
	exe := s.front().Exe
	a.applySettings(a.settings.WithKeepTogether(exe, !a.settings.KeptTogether(exe)))
	if sw := a.settingsUI; sw != nil { sw.win.Update(sw.load) }
}

// captureStageZOrder remembers the live desktop stacking order for every
// window currently shown on d. It must run before parking: EnumWindows order
// after parking describes the parking operations, not the user's stage.
// captureStageZOrder remembers the live desktop stacking order for every
// visible window on d. It must run before parking: EnumWindows order after
// parking describes the parking operations, not the user's stage.
func (a *App) captureStageZOrder(d *display) {
	if a == nil || d == nil {
		return
	}
	if d.zOrder == nil {
		d.zOrder = make(map[winapi.HWND]int)
	}
	var captured []catalog.Window
	live := make(map[winapi.HWND]int)
	for _, w := range a.windows {
		if a.hidden(w) || a.displayOf(w) != d {
			continue
		}
		d.zOrder[w.HWND] = w.Z
		live[w.HWND] = w.Z
		captured = append(captured, w)
	}
	// A merged card's saved order must follow the user's latest native
	// stacking order, not the order from the original merge. Only HWNDs in
	// this capture are eligible; d.zOrder also retains historical parked ranks.
	refreshCardZOrderFromLive(d, live)
	debugf("stage z-order snapshot %s front-to-back=%v", d.mon.Device, hwnds(captured))
	tracked := make([]winapi.HWND, 0, len(captured))
	for _, w := range captured {
		tracked = append(tracked, w.HWND)
	}
	logZOrderSnapshot("stage-capture/"+d.mon.Device, tracked...)
}

// refreshCardZOrderFromLive updates each fully visible card's saved order
// from the native Z-order snapshot taken immediately before parking. Cards
// that are not wholly on the stage retain their last known order.
func refreshCardZOrderFromLive(d *display, live map[winapi.HWND]int) {
	if d == nil || len(live) == 0 {
		return
	}
	if d.cardZOrder == nil {
		d.cardZOrder = make(map[winapi.HWND]int)
	}
	cards := slices.Clone(d.sets)
	// The stage is not normally in d.sets: arrange() builds that slice from
	// the strip model, which excludes the active stage in ordinary mode.
	// It is nevertheless about to become a card when this switch parks it,
	// so capture its current native order now, before parking changes it.
	if len(d.onStage) > 0 {
		stageCard := &set{key: "stage"}
		for _, group := range d.onStage {
			if group != nil {
				stageCard.windows = append(stageCard.windows, group.windows...)
			}
		}
		if len(stageCard.windows) > 0 {
			cards = append(cards, stageCard)
		}
	}
	for _, card := range cards {
		if card == nil || len(card.windows) == 0 {
			continue
		}
		// Do not infer a complete card order from a partial stage snapshot:
		// its parked members have no current native rank.
		complete := true
		for _, w := range card.windows {
			if d.cardZOrderPending[w.HWND] > 0 {
				complete = false
				break
			}
			if _, ok := live[w.HWND]; !ok {
				complete = false
				break
			}
		}
		if !complete {
			continue
		}
		liveOrder := cardWindowOrder(card, live, nil)
		debugf("card z-order refresh key=%q previous=%v live=%v", card.key, hwndStrings(cardWindowOrder(card, nil, d.cardZOrder)), hwndStrings(liveOrder))
		for rank, h := range liveOrder {
			d.cardZOrder[h] = rank
		}
	}
}

// rememberMergedCardZOrder records the explicit source-then-target order
// chosen by the merge transaction. The ranks are local to this card; every
// member is updated together so later card sorting never compares mixed epochs.
func rememberMergedCardZOrder(d *display, source, target *set) {
	if d == nil || source == nil || target == nil {
		return
	}
	if d.cardZOrder == nil {
		d.cardZOrder = make(map[winapi.HWND]int)
	}
	for rank, h := range mergedCardWindowOrder(d, source, target) {
		d.cardZOrder[h] = rank
	}
}

// mergedCardWindowOrder is the single source of truth for both the native
// merge operation and its saved logical order: source first, then target,
// preserving each card's captured live front-to-back order.
func mergedCardWindowOrder(d *display, source, target *set) []winapi.HWND {
	if d == nil || source == nil || target == nil {
		return nil
	}
	ordered := make([]winapi.HWND, 0, len(source.windows)+len(target.windows))
	seen := make(map[winapi.HWND]bool, cap(ordered))
	for _, card := range []*set{source, target} {
		for _, h := range cardWindowOrder(card, d.zOrder, d.cardZOrder) {
			if h == 0 || seen[h] {
				continue
			}
			seen[h] = true
			ordered = append(ordered, h)
		}
	}
	return ordered
}

// cardWindowOrder returns a card's HWNDs in the last captured live desktop
// order. The card list supplies membership only; it is not a stacking-order
// authority because it may have been rebuilt while its windows were parked.
func cardWindowOrder(s *set, live, stable map[winapi.HWND]int) []winapi.HWND {
	if s == nil {
		return nil
	}
	windows := slices.Clone(s.windows)
	sortWindowsByCardZOrder(windows, live, stable)
	out := make([]winapi.HWND, 0, len(windows))
	seen := make(map[winapi.HWND]bool, len(windows))
	for _, w := range windows {
		if w.HWND != 0 && !seen[w.HWND] {
			seen[w.HWND] = true
			out = append(out, w.HWND)
		}
	}
	return out
}

// sortArrivingForOrdinarySwitch preserves the pre-rewrite ordering:
// activation target first, otherwise the catalog's live front-to-back order.
func sortArrivingForOrdinarySwitch(arriving []catalog.Window, focus winapi.HWND, activate bool) {
	slices.SortStableFunc(arriving, func(x, y catalog.Window) int {
		switch {
		case x.HWND == y.HWND:
			return 0
		case activate && x.HWND == focus:
			return -1
		case activate && y.HWND == focus:
			return 1
		}
		return frontFirst(x, y)
	})
}

// orderArrivingForCard uses the order captured before the card's windows
// were parked. Focus is promoted only when activation is requested.
func orderArrivingForCard(arriving []catalog.Window, order []winapi.HWND, focus winapi.HWND, activate bool) {
	rank := make(map[winapi.HWND]int, len(order))
	for i, h := range order {
		rank[h] = i
	}
	slices.SortStableFunc(arriving, func(x, y catalog.Window) int {
		if x.HWND == y.HWND {
			return 0
		}
		if activate && x.HWND == focus {
			return -1
		}
		if activate && y.HWND == focus {
			return 1
		}
		rx, okx := rank[x.HWND]
		ry, oky := rank[y.HWND]
		switch {
		case okx && oky:
			return rx - ry
		case okx:
			return -1
		case oky:
			return 1
		default:
			return frontFirst(x, y)
		}
	})
}

// cardHasDragRestore reports whether a card owns a native restore
// transaction created by an actual window-to-card drag. Stationary mode
// hints alone must never opt an ordinary card pick into the drag restore path.
func cardHasDragRestore(s *set, committed, _hints map[winapi.HWND]windowDragSnapshot) bool {
	if s == nil || len(committed) == 0 {
		return false
	}
	for _, w := range s.windows {
		// A cached mode hint is only evidence for still capture. It must
		// never opt a stationary card into the native drag restore path.
		if _, ownsRestore := committed[w.HWND]; !ownsRestore {
			continue
		}
		return true
	}
	return false
}

// pick puts the apps of a card on the stage, in place of those there.
func (a *App) pick(d *display, s *set) {
	if s == nil || len(s.windows) == 0 {
		return
	}
	// Capture the stage before choosing this card's focus/order. start() also
	// captures before parking, but doing it there is too late for this request:
	// focus activation would already have been selected from the old card order.
	a.windows = a.cat.Windows()
	a.captureStageZOrder(d)

	// The picked card is normally parked, so use its last complete saved order,
	// not d.zOrder: that map also contains historical ranks for parked HWNDs.
	// Only the currently visible card was refreshed by the capture above.
	handles := cardWindowOrder(s, nil, d.cardZOrder)
	debugf("card pick z-order key=%q saved=%v", s.key, hwndStrings(handles))
	if len(handles) == 0 {
		return
	}
	a.start(&switchRequest{
		d: d, next: s.names(), focus: handles[0], activate: true,
		restoreHandles: handles,
	})
}

// restoreWindowsForHandles resolves native restore ownership from a card's
// exact HWND membership, never from an app key that may have absorbed other
// windows during a merge. The returned order follows the card's window list.
func restoreWindowsForHandles(handles []winapi.HWND, windows []catalog.Window, snapshots map[winapi.HWND]windowDragSnapshot) []catalog.Window {
	if len(handles) == 0 || len(snapshots) == 0 {
		return nil
	}
	byHandle := make(map[winapi.HWND]catalog.Window, len(windows))
	for _, w := range windows {
		byHandle[w.HWND] = w
	}
	out := make([]catalog.Window, 0, len(handles))
	seen := make(map[winapi.HWND]bool, len(handles))
	for _, h := range handles {
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		if _, ownsRestore := snapshots[h]; !ownsRestore {
			continue
		}
		if w, exists := byHandle[h]; exists {
			out = append(out, w)
		}
	}
	return out
}

// requestOverview opens the overview of a display once the frame is
// built. Tests set App.act to see the request instead, with no set.
func (a *App) requestOverview(d *display) {
	if a.act != nil {
		a.act(actOverview, d, nil)
		return
	}
	post(func() { a.openOverview(d, time.Now()) })
}

// join adds the apps of a card to the stage, as dragging it there or
// Shift-clicking it does, to the stage as it will be once the switch
// running is done.
func (a *App) join(d *display, s *set) {
	if s == nil || len(s.windows) == 0 {
		return
	}
	// A joined card may have been parked for a long time. Restore it from
	// the card's saved HWND order, not from the catalog's parked Z values.
	handles := cardWindowOrder(s, nil, d.cardZOrder)
	if len(handles) == 0 {
		return
	}
	next := append(a.heading(d), s.names()...)
	a.start(&switchRequest{
		d: d, next: next, focus: handles[0], activate: true,
		restoreHandles: handles,
	})
}

// applyCardZOrder keeps the saved logical order authoritative until the
// parking service has completed its native pass. Foreground/switch snapshots
// taken during that interval must not capture an intermediate stack.
func (a *App) applyCardZOrder(d *display, handles []winapi.HWND) {
	if a == nil || d == nil || a.park == nil {
		return
	}
	ordered := appendUniqueWindowOrder(handles)
	if len(ordered) == 0 {
		return
	}
	if d.cardZOrderPending == nil {
		d.cardZOrderPending = make(map[winapi.HWND]int)
	}
	for _, h := range ordered {
		d.cardZOrderPending[h]++
	}
	a.park.ApplyCardZOrder(ordered, func() {
		post(func() {
			for _, h := range ordered {
				if pending := d.cardZOrderPending[h]; pending > 1 {
					d.cardZOrderPending[h] = pending - 1
				} else {
					delete(d.cardZOrderPending, h)
				}
			}
		})
	})
}

// appendUniqueWindowOrder concatenates front-to-back HWND sequences without
// allowing a window present in both snapshots to appear twice.
func appendUniqueWindowOrder(orders ...[]winapi.HWND) []winapi.HWND {
	var out []winapi.HWND
	seen := make(map[winapi.HWND]bool)
	for _, order := range orders {
		for _, h := range order {
			if h == 0 || seen[h] {
				continue
			}
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// closeApps asks every window of a card's apps to close.
func (a *App) closeApps(s *set) {
	for _, w := range s.windows {
		winapi.Close(w.HWND)
	}
	a.refreshSoon()
}

// split breaks a card into cards of one app each. The stage's own card, in a
// strip that lists every stage (settings.AllStages), keeps its front app on
// the stage, and the others leave it for cards of their own: they leave the
// stage as it will be once the switch running is done, as join and unstage
// see it, so that an app joining it meanwhile still does, and the set breaks
// up as they go (switchRequest.commit).
func (a *App) split(d *display, s *set) {
	if !s.staged {
		d.model.Split(s.key)
		a.refresh()
		return
	}
	front := slices.MinFunc(s.apps, func(x, y *group) int { return x.z - y.z })
	next := slices.DeleteFunc(a.heading(d), func(app string) bool {
		return app != front.app && slices.ContainsFunc(s.apps, func(g *group) bool { return g.app == app })
	})
	a.start(&switchRequest{d: d, next: next, activate: len(next) > 0, split: s.key})
}

// reveal scrolls the strip of display d, should its cards run past it, to
// show the card of app. A strip that lists every stage (settings.AllStages)
// sends the windows leaving the stage back to their own slots rather than to
// the one the card coming in leaves, and that may be out of sight: the strip
// scrolls to it as it does by hand, for the windows to fly into.
func (a *App) reveal(d *display, app string) {
	s := d.strip
	if s == nil || d.viewW == 0 || !a.settings.AllStages {
		return
	}
	i := slices.IndexFunc(d.sets, func(g *set) bool {
		return slices.ContainsFunc(g.apps, func(x *group) bool { return x.app == app })
	})
	if i < 0 {
		return
	}
	head := s.lineupFor(d.viewW, d.viewH).extent
	l := layoutStrip(len(d.sets), d.viewW, d.viewH, d.scroll, float32(a.settings.Spacing), a.panel(), head, float32(a.settings.CardsAt), s.right())
	d.scroll = l.scrollTo(i, d.scroll, d.viewH, a.panel(), head)
}

// arrange brings a display's strip and stage lists up to date with the
// model, for windows already listed.
func (a *App) arrange(d *display, groups []*group, now time.Time) {
	var present []string
	by := map[string]*group{}
	for _, g := range groups {
		present = append(present, g.app)
		by[g.app] = g
	}
	d.model.Keep(a.settings.AllStages)
	d.sets = d.sets[:0]
	for _, names := range d.model.Strip(present) {
		apps := make([]*group, len(names))
		for i, app := range names {
			apps[i] = by[app]
		}
		s := newSet(apps)
		// newSet's fallback sort uses catalog Z values. Replace that order
		// with the stable live snapshot while these HWNDs are parked.
		sortWindowsByCardZOrder(s.windows, d.zOrder, d.cardZOrder)
		// A strip that lists every stage has the stage's own set in it.
		s.staged = d.model.OnStage(names[0])
		d.sets = append(d.sets, s)
		// A card that has been split no longer owns the empty slots kept
		// for its absorbed cards. Leaving that history on the surviving
		// card makes layoutStrip count phantom cards and shrink the whole
		// strip again on every later split/merge cycle.
		if len(apps) == 1 {
			if st := d.cards[s.key]; st != nil {
				st.mergeLayoutSlots = 0
			}
		}
	}
	d.onStage = d.onStage[:0]
	for _, app := range d.model.Stage() {
		if g := by[app]; g != nil {
			d.onStage = append(d.onStage, g)
		}
	}
}
