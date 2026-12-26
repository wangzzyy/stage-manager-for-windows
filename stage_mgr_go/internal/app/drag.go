package app

import (
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// dwell is how long a window dragged onto another display rests there
// before the stage there makes way, so that one only passing over, on to
// a third display or back, does not set it flying.
const dwell = 150 * time.Millisecond

// drag is a window the user is moving, from the start of the move to its
// end.
type drag struct {
	h    winapi.HWND
	started time.Time
	from winapi.Rect // saved card home; the live frame is sampled separately
	home *display
	state *windowDragSnapshot
	at, over *display
	since time.Time
	stage []string
	dwell *time.Timer
	toStrip bool
	restartPending bool
	handoffPending bool
	nativeEnded bool
	fullscreenRestarted bool
	legacyOrdinary bool // use the pre-stateful drag transaction only for ordinary windows with live correction off
	legacyConverted bool
}

// retireDragDisplay clears session references to a display that no longer
// exists. A live replacement is the monitor Windows moved the dragged HWND
// onto; without one, the source becomes unset rather than retaining a stale
// display pointer.
func retireDragDisplay(g *drag, retired, replacement *display) {
	if g == nil || retired == nil {
		return
	}
	touched := g.home == retired || g.at == retired || g.over == retired
	if !touched {
		return
	}
	if g.dwell != nil {
		g.dwell.Stop()
		g.dwell = nil
	}
	if g.home == retired {
		g.home = replacement
		if replacement != nil && g.state != nil && g.state.stateful() {
			adapted := g.state.onDisplay(replacement.mon)
			g.state = &adapted
			g.from = adapted.home
		}
	}
	if g.at == retired {
		g.at = replacement
		g.since = time.Now()
	}
	if g.over == retired {
		g.over = nil
		g.stage = nil
	}
}

// retireDragForDisplay rebases a native window drag after Windows has
// reassigned its window from a disconnected monitor to a surviving one.
func (a *App) retireDragForDisplay(retired *display) {
	if a == nil || a.drag == nil || retired == nil {
		return
	}
	var replacement *display
	if winapi.IsWindow(a.drag.h) {
		replacement = a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(a.drag.h)))
	}
	if replacement == retired {
		replacement = nil
	}
	retireDragDisplay(a.drag, retired, replacement)
}

// clearWindowHandoff removes temporary state only while token still owns the
// HWND. A delayed callback from an older handoff must not clear a newer one
// if Windows has reused the numeric handle in the meantime.
func (a *App) clearWindowHandoff(h winapi.HWND, token time.Time) {
	if a == nil || a.activeWindowHandoffs[h] != token {
		return
	}
	delete(a.activeWindowHandoffs, h)
	delete(a.handoffHidden, h)
}

// startDrag follows window h, which the user began to move.
func (a *App) startDrag(h winapi.HWND) {
	started := time.Now()
	logWindowDragState("movesize-start/event-entry", h, started, nil)
	// Excluded windows are outside Stage Manager's drag model too. Do not
	// let their move/size events make another display's stage yield.
	if a.excludedHandle(h) {
		if debugOn {
			debugf("drag %x ignored: excluded", h)
		}
		return
	}
	if previous := a.drag; previous != nil && previous.h == h && previous.state != nil && previous.state.stateful() {
		if previous.restartPending {
			previous.restartPending = false
			previous.at = a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
			previous.since = time.Now()
			after(35*time.Millisecond, func() {
				if a.drag == previous && !previous.toStrip {
					a.dragOver()
				}
			})
		}
		// A second MOVE-SIZE-START for the same native gesture must never
		// replace the immutable snapshot that owns its restoration.
		return
	}
	if a.drag != nil && a.drag.dwell != nil {
		a.drag.dwell.Stop()
	}
	snapshot := captureWindowDragSnapshot(h)
	logWindowDragState("movesize-start/snapshot-captured", h, started, &snapshot)
	if hint, ok := a.dragHints[h]; ok {
		// Prefer the stable snapshot captured before the native caption loop.
		// The first MOVE-SIZE-START notification can arrive after Windows has
		// already rewritten NormalPosition for the drag-restored window; the
		// live HWND may still report IsZoomed/ShowCmd as maximized, so testing
		// only snapshot.stateful() is not a safe way to choose the source.
		snapshot = preferCachedDragSnapshot(snapshot, hint, ok)
		if snapshot.stateful() {
			if debugOn {
				debugf("drag %x: using cached pre-drag state mode=%d placement_valid=%v show=%d normal=%+v frame=%+v home=%+v",
				h, snapshot.mode, snapshot.placementValid, snapshot.placement.ShowCmd,
				snapshot.placement.NormalPosition, snapshot.frame, snapshot.home)
			}
		}
		delete(a.dragHints, h)
	}
	// Capture the original visible mode through the same asynchronous
	// PrintWindow pipeline before the native move loop can normalize it.
	if snapshot.stateful() && a.media != nil && snapshot.frame.H() > 0 {
		if snapshot.mode == windowDragMaximized {
			// The full-size still is normally prewarmed while the window is
			// stationary. Do not supersede an in-flight or recently validated
			// capture after Windows has already restored the live drag HWND.
			if !a.media.pending[h] {
				st := a.media.still(h)
				if !maximizedStillMatches(st, snapshot.frame) || time.Since(st.at) >= 1500*time.Millisecond {
					a.media.captureMaximizedFrame(h, snapshot.frame, 700*time.Millisecond, nil)
				}
			}
		} else {
			a.media.captureAtHeight(h, int(snapshot.frame.H()), 700*time.Millisecond)
		}
	}
	home := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
	from := winapi.WindowRect(h)
	if snapshot.stateful() {
		from = snapshot.home
	}
	a.drag = &drag{h: h, started: started, from: from, home: home, at: home, state: &snapshot,
		legacyOrdinary: usesLegacyOrdinaryDrag(&snapshot, a.settings.DWMContinuousCorrection)}
	logWindowDragState("movesize-start/session-owned", h, started, &snapshot)
}

// usesLegacyOrdinaryDrag isolates the exact pre-rewrite ordinary-window
// drag path. Stateful windows always remain on the snapshot-based path.
func usesLegacyOrdinaryDrag(state *windowDragSnapshot, continuousCorrection bool) bool {
	return !continuousCorrection && (state == nil || !state.stateful())
}

// dragOverLegacyOrdinary is the ordinary-window drag path from the
// 7dce9df Actions build. Keep its in-drag conversion and native-loop
// handoff ordering separate from the stateful window transaction.
func (a *App) dragOverLegacyOrdinary() {
	g := a.drag
	if !a.ready || g == nil || g.legacyConverted || a.excludedHandle(g.h) {
		return
	}
	frame := winapi.FrameBounds(g.h)
	d := a.displayByHandle(winapi.MonitorFromRect(frame))
	if d != g.at {
		g.at, g.since = d, time.Now()
	}
	if target := a.stripUnder(winapi.Cursor()); target != nil {
		if i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == g.h }); i >= 0 {
			w := a.windows[i]
			key := a.groupKey(w)
			if target == g.home && slices.Contains(a.heading(target), key) {
				origin := frame
				g.legacyConverted = true
				a.beginWindowCardDrag(target, key)
				a.sendDraggedToStripLegacy(target, w, slices.DeleteFunc(a.heading(target), func(app string) bool { return app == key }), g.from, origin)
				return
			}
			if target != g.home && a.settings.HideInactive {
				origin := frame
				stage := g.stage
				if target != g.over {
					stage = a.heading(target)
				}
				g.legacyConverted = true
				a.beginWindowCardDrag(target, key)
				a.leave(g.home, w)
				fit := winapi.FitInto(w.Frame, target.mon.Handle)
				x, y := w.Rect.Left+fit.Left-w.Frame.Left, w.Rect.Top+fit.Top-w.Frame.Top
				home := winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
				a.sendDraggedToStripLegacy(target, w, slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key }), home, origin)
				return
			}
		}
	}
	if d == g.over {
		return
	}
	if o := g.over; o != nil {
		g.over = nil
		a.switchStage(o, g.stage, g.h, false, false)
	}
	if d == nil || d == g.home || !a.managed(d) || !a.settings.HideInactive {
		return
	}
	if wait := dwell - time.Since(g.since); wait > 0 {
		if g.dwell == nil {
			g.dwell = after(wait, func() {
				g.dwell = nil
				if a.drag == g {
					a.dragOverLegacyOrdinary()
				}
			})
		}
		return
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == g.h })
	if i < 0 {
		return
	}
	w := a.windows[i]
	stage := a.heading(d)
	if slices.Contains(stage, a.groupKey(w)) {
		return
	}
	g.over, g.stage = d, stage
	a.switchStage(d, []string{a.groupKey(w)}, g.h, false, false)
}

// windowMovedLegacyOrdinary retains the Actions build's release handling.
func (a *App) windowMovedLegacyOrdinary(h winapi.HWND) {
	g := a.drag
	moved := g != nil && g.h == h
	if moved {
		a.dragOverLegacyOrdinary()
	}
	if g != nil && g.dwell != nil {
		g.dwell.Stop()
	}
	a.drag = nil
	if moved && g.legacyConverted {
		a.refreshSoon()
		return
	}
	if !moved {
		g = &drag{}
	}
	if !a.ready || a.park.IsParked(h) {
		return
	}
	a.windows = a.cat.Windows()
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if i < 0 {
		return
	}
	w := a.windows[i]
	if a.excluded(w) {
		if debugOn {
			debugf("move-size-end %x ignored: excluded", h)
		}
		return
	}
	if d := a.stripUnder(winapi.Cursor()); moved && d != nil {
		switch {
		case d != g.home && a.settings.HideInactive:
			stage := g.stage
			if d != g.over {
				stage = a.heading(d)
			}
			a.leave(g.home, w)
			a.sendAcross(d, w, stage)
			return
		case d == g.home && slices.Contains(a.heading(d), a.groupKey(w)):
			if r := winapi.WindowRect(h); r.W() == g.from.W() && r.H() == g.from.H() {
				a.sendToStrip(d, w, g.from)
				return
			}
		}
	}
	d := a.displayOf(w)
	if d != g.home {
		a.leave(g.home, w)
	}
	if d != nil && a.managed(d) && !slices.Contains(a.heading(d), a.groupKey(w)) {
		a.switchStage(d, []string{a.groupKey(w)}, w.HWND, false, false)
	}
}

// sendDraggedToStripLegacy preserves the Actions build's ordinary-window
// handoff: hide the live HWND, end the native move loop, park from the
// sampled rectangle, then reveal it. The card flight starts from a single
// active-window capture and owns the visible transition.
func (a *App) sendDraggedToStripLegacy(d *display, w catalog.Window, next []string, home, origin winapi.Rect) {
	// This legacy entry point bypasses sendDraggedToStrip, so capture the
	// live order here before any member of the app group is parked.
	a.captureStageZOrder(d)
	if debugOn {
		debugf("%q prepared for legacy ordinary-window card handoff", w.Title)
	}
	handoff := func(done func(bool)) {
		// Keep the native HWND continuously visible to DWM. SW_HIDE/SW_SHOW
		// around the drag-loop cancellation can invalidate the compositor's
		// cached surface; Task View and Alt+Tab may then show a white preview
		// for this parked window. The flight layer already covers the source
		// before this callback runs, so cancel and park without hiding it.
		liveWindow := winapi.WindowRect(w.HWND)
		if !winapi.CancelMoveSize(w.HWND) {
			if debugOn {
				debugf("drag into card: could not end native move loop for %v; leaving real window untouched", w.HWND)
			}
			done(false)
			return
		}
		if !liveWindow.Empty() {
			if now := winapi.WindowRect(w.HWND); now != liveWindow {
				winapi.Position(w.HWND, 0, liveWindow.Left, liveWindow.Top, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			}
		}
		parkFrom := liveWindow
		parked := false
		if a.settings.HideInactive {
			parked = a.park.ParkImmediateFrom(w.HWND, parkFrom)
			if parked {
				a.park.Rehome(w.HWND, home)
			}
		}
		if !parked {
			winapi.Position(w.HWND, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
		} else {
			a.parkCardGroupSiblings(d, w)
		}
		if a.settings.HideInactive && !parked {
			if debugOn {
				debugf("drag into card: could not park real window %v; restored it at its home", w.HWND)
			}
		}
		done(true)
	}

	from := poseOf(origin)
	previousStage := a.heading(d)
	d.model.Switch(next, time.Now())
	key := a.groupKey(w)
	card := d.card(key)
	rollback := func() {
		d.model.Switch(previousStage, time.Now())
		card.externalLayer = false
		card.externalPresented = false
		card.externalAnimating = false
		if d.strip != nil {
			d.strip.setDragging(false)
			d.strip.win.Invalidate()
		}
		a.setCardDrag(nil)
		if a.flights != nil {
			a.flights.endDrag(d, 0)
		}
		a.windows = a.cat.Windows()
		a.refresh()
		a.redraw()
	}
	card.externalLayer = true
	card.externalPresented = false
	card.externalAnimating = false
	card.externalFrom = pose{}
	card.externalStarted = time.Time{}
	a.windows = a.cat.Windows()
	a.refresh()
	startFlight := func() bool {
		return a.flights != nil && a.flights.dragIntoCard(d, w, from, handoff, rollback)
	}
	a.media.captureActive([]winapi.HWND{w.HWND}, true, false, 300*time.Millisecond, func() {
		if !startFlight() {
			card.externalLayer = false
			card.externalPresented = false
			if d.strip != nil {
				d.strip.win.Invalidate()
			}
			if debugOn {
				debugf("drag into card: capture produced no drawable animation; restored real card")
			}
		}
		a.redraw()
	})
}

// dragOver makes way for a window dragged onto another display, as macOS
// does: the stage there flies into the strip once the window comes over,
// and back out should the window leave again before it is let go.
func (a *App) dragOver() {
	g := a.drag
	if g != nil && g.legacyOrdinary {
		a.dragOverLegacyOrdinary()
		return
	}
	if !a.ready || g == nil || g.toStrip || a.excludedHandle(g.h) {
		return
	}
	// By its visible frame, as displayOf goes: a switch must not take the
	// window for one of the stage it leaves, and park it under the pointer.
	// Not by its size: crossing to a display of another DPI resizes it.
	d := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(g.h)))
	if d != g.at {
		g.at, g.since = d, time.Now()
	}
	// Preserve the native drag gesture, but begin the card handoff as soon
	// as the pointer reaches a visible strip. The flight covers the live HWND
	// before its handoff callback ends the native move loop and parks it.
	if strip := a.stripUnder(winapi.Cursor()); strip != nil && !g.toStrip {
		logWindowDragState("strip-hit/before-flight", g.h, g.started, g.state)
		if g.state != nil && g.state.mode == windowDragFullscreen && !g.fullscreenRestarted {
			a.restartFullscreenDrag(g)
			return
		}
		if a.beginDraggedStripDrop(g, strip) {
			return
		}
	}
	if d == g.over {
		return
	}
	if o := g.over; o != nil {
		g.over = nil
		a.switchStage(o, g.stage, g.h, false, false)
	}
	if d == nil || d == g.home || !a.managed(d) || !a.settings.HideInactive {
		return
	}
	if wait := dwell - time.Since(g.since); wait > 0 {
		if g.dwell == nil {
			g.dwell = after(wait, func() {
				g.dwell = nil
				if a.drag == g {
					a.dragOver()
				}
			})
		}
		return
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == g.h })
	if i < 0 {
		return
	}
	w := a.windows[i]
	stage := a.heading(d)
	if slices.Contains(stage, a.groupKey(w)) {
		return
	}
	g.over, g.stage = d, stage
	a.switchStage(d, []string{a.groupKey(w)}, g.h, false, false)
}

// windowMoved puts the app of a window moved to another display on that
// display's stage: the user put it there to use it, so it must not be taken
// for a stray and parked. A window dragged into a strip takes its app off
// the stage instead.
func (a *App) windowMoved(h winapi.HWND) {
	g := a.drag
	if g != nil && g.h == h && g.legacyOrdinary {
		a.windowMovedLegacyOrdinary(h)
		return
	}
	if g != nil && g.h == h { logWindowDragState("movesize-end/event-entry", h, g.started, g.state) } else { logWindowDragState("movesize-end/untracked", h, time.Now(), nil) }
	moved := g != nil && g.h == h
	if moved && g.handoffPending {
		g.nativeEnded = true
		return
	}
	if moved && g.restartPending {
		// The first fullscreen native loop is intentionally ended before
		// its replacement caption loop posts the next MOVE-SIZE-START.
		return
	}
	if moved {
		g.nativeEnded = true
	}
	if moved && g.toStrip {
		// The handoff may cancel the native move loop, or the user may
		// release while the captured flight is being prepared.
		if g.dwell != nil {
			g.dwell.Stop()
		}
		a.drag = nil
		return
	}
	if moved {
		// Where it was let go.
		a.dragOver()
	}
	if g != nil && g.dwell != nil {
		g.dwell.Stop()
	}
	a.drag = nil
	if !moved {
		// A move whose start went unseen.
		g = &drag{}
	}
	if !a.ready || a.park.IsParked(h) {
		return
	}
	a.windows = a.cat.Windows()
	if a.settings.DWMContinuousCorrection {
		a.parkingLayoutDirty = true
		a.updateParkingLayout()
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if i < 0 {
		return
	}
	w := a.windows[i]
	// A move/size-end can arrive even when its start was not tracked (or
	// after the window became excluded). Never stage an excluded window.
	if a.excluded(w) {
		if debugOn {
			debugf("move-size-end %x ignored: excluded", h)
		}
		return
	}
	// A strip drop not already handed off during the drag is converted here,
	// after EVENT_SYSTEM_MOVESIZEEND has ended the native modal move loop.
	if d := a.stripUnder(winapi.Cursor()); moved && d != nil {
		key := a.groupKey(w)
		origin := winapi.FrameBounds(h)
		if d == g.home && slices.Contains(a.heading(d), key) {
			// A resize that ends over the strip is not a drag into it.
			state := g.state
			if state != nil && state.stateful() {
				adapted := state.onDisplay(d.mon)
				state = &adapted
			}
			if (state != nil && state.stateful()) || func() bool { r := winapi.WindowRect(h); return r.W() == g.from.W() && r.H() == g.from.H() }() {
				home := g.from
				if state != nil && state.stateful() { home = state.home }
				a.sendDraggedToStrip(d, w, slices.DeleteFunc(a.heading(d), func(app string) bool { return app == key }), home, origin, false, state, g)
				return
			}
		}
		if d != g.home && a.settings.HideInactive {
			stage := g.stage
			if d != g.over {
				stage = a.heading(d)
			}
			a.leave(g.home, w)
			fit := winapi.FitInto(w.Frame, d.mon.Handle)
			x, y := w.Rect.Left+fit.Left-w.Frame.Left, w.Rect.Top+fit.Top-w.Frame.Top
			home := winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
			state := g.state
			if state != nil && state.stateful() {
				adapted := state.onDisplay(d.mon)
				state = &adapted
				home = state.home
			}
			a.sendDraggedToStrip(d, w, slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key }), home, origin, false, state, g)
			return
		}
	}
	d := a.displayOf(w)
	if d != g.home {
		a.leave(g.home, w)
	}
	// A stage that did not make way during the drag, as one whose windows
	// are never hidden or one let go of at once, takes the window now.
	if d != nil && a.managed(d) && !slices.Contains(a.heading(d), a.groupKey(w)) {
		a.switchStage(d, []string{a.groupKey(w)}, w.HWND, false, false)
	}
}


// restartFullscreenDrag converts a borderless fullscreen gesture into a
// normal caption drag once, then returns to the common card handoff path.
func (a *App) restartFullscreenDrag(g *drag) bool {
	if g == nil || g.state == nil || g.state.mode != windowDragFullscreen ||
		g.fullscreenRestarted || g.restartPending || g.state.home.Empty() {
		return false
	}
	// The native move loop can take hundreds of milliseconds to unwind.
	// Own the wait on a worker while the app keeps pumping frames and input.
	g.restartPending = true
	go func() {
		cancelled := winapi.CancelMoveSize(g.h)
		post(func() {
			if a.drag != g {
				return
			}
			if !cancelled {
				g.restartPending = false
				if debugOn {
					debugf("fullscreen drag %x: native move loop did not end", g.h)
				}
				return
			}
			if !winapi.Position(g.h, 0, g.state.home.Left, g.state.home.Top,
				g.state.home.W(), g.state.home.H(),
				winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged|winapi.SwpShowWindow) {
				g.restartPending = false
				if debugOn {
					debugf("fullscreen drag %x: could not normalize the window", g.h)
				}
				return
			}
			winapi.DwmFlush()
			if !winapi.StartCaptionDrag(g.h, winapi.Cursor()) {
				g.restartPending = false
				winapi.Position(g.h, 0, g.state.frame.Left, g.state.frame.Top,
					g.state.frame.W(), g.state.frame.H(),
					winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged)
				return
			}
			g.fullscreenRestarted = true
			// If Windows does not report the replacement start promptly, do
			// not leave the session locked forever. The retry remains owned
			// by this drag, not a second independent event handler.
			after(250*time.Millisecond, func() {
				if a.drag == g && g.restartPending {
					g.restartPending = false
					a.dragOver()
				}
			})
		})
	}()
	return true
}

// beginDraggedStripDrop starts the same strip-card flight used at the end
// of a drag, without changing the native drag gesture. The real HWND remains
// under the pointer until the flight has presented its first covering frame.
func (a *App) beginDraggedStripDrop(g *drag, d *display) bool {
	if g == nil || d == nil || g.toStrip || !a.ready {
		return false
	}
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == g.h })
	if i < 0 {
		return false
	}
	w := a.windows[i]
	key := a.groupKey(w)
	origin := winapi.FrameBounds(g.h)
	var home winapi.Rect
	var stage []string
	if d == g.home {
		// A same-display strip drop is a move, not a resize, and only applies
		// to a window belonging to that strip.
		if !slices.Contains(a.heading(d), key) {
			return false
		}
		if (g.state == nil || !g.state.stateful()) {
			if r := winapi.WindowRect(g.h); r.W() != g.from.W() || r.H() != g.from.H() {
				return false
			}
		}
		home = g.from
		if g.state != nil && g.state.stateful() {
			home = g.state.home
		}
		stage = slices.DeleteFunc(a.heading(d), func(app string) bool { return app == key })
	} else {
		if !a.settings.HideInactive {
			return false
		}
		stage = g.stage
		if d != g.over {
			stage = a.heading(d)
		}
		a.leave(g.home, w)
		fit := winapi.FitInto(w.Frame, d.mon.Handle)
		x, y := w.Rect.Left+fit.Left-w.Frame.Left, w.Rect.Top+fit.Top-w.Frame.Top
		home = winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
		stage = slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key })
		if g.state != nil && g.state.stateful() {
			state := g.state.onDisplay(d.mon)
			home = state.home
			g.state = &state
		}
	}
	g.toStrip = true
	if g.dwell != nil {
		g.dwell.Stop()
		g.dwell = nil
	}
	// Restore the original window-to-card drag continuation: once the
	// native window move loop is handed off, the new card keeps following
	// the pointer and can still be sorted, moved, joined, or merged before
	// the user releases the mouse.
	a.beginWindowCardDrag(d, key)
	state := g.state
	if state != nil && state.stateful() {
		adapted := state.onDisplay(d.mon)
		state = &adapted
		home = adapted.home
		g.state = state
	}
	a.sendDraggedToStrip(d, w, stage, home, origin, true, state, g)
	return true
}

// parkCardGroupSiblings hides the other live windows represented by the
// same card. The dragged HWND alone owns the landing animation; siblings
// keep their own parking homes and the z-order captured before the handoff.
func (a *App) parkCardGroupSiblings(d *display, dragged catalog.Window) {
	if a == nil || d == nil || a.park == nil || !a.settings.HideInactive {
		return
	}
	key := a.groupKey(dragged)
	for _, sibling := range a.windows {
		if sibling.HWND == dragged.HWND || sibling.HWND == 0 ||
			a.groupKey(sibling) != key || !winapi.IsWindow(sibling.HWND) ||
			a.park.IsParked(sibling.HWND) || a.displayOf(sibling) != d {
			continue
		}
		home := a.home(sibling)
		if !a.parkWindow(sibling.HWND, true) {
			if debugOn {
				debugf("drag into card: could not park sibling HWND %v in app group %q", sibling.HWND, key)
			}
			continue
		}
		a.park.Rehome(sibling.HWND, home)
	}
}

// leave lets display d go of the app of window w, just moved off it, at
// once rather than once its stage settles, unless a window of the app
// stays there: should the stage be left empty, the one before comes back.
func (a *App) leave(d *display, w catalog.Window) {
	key := a.groupKey(w)
	if d == nil || !d.model.OnStage(key) || slices.ContainsFunc(a.windows, func(o catalog.Window) bool {
		return a.groupKey(o) == key && o.HWND != w.HWND && a.displayOf(o) == d
	}) {
		return
	}
	d.model.Leave(key)
	if d.model.Empty() {
		d.refill = true
	}
}

// followMoved puts the app of the window in front on the stage of its
// display, should it have moved there without a drag, as with
// Win+Shift+Arrow or by itself: it takes the stage as a dropped window
// does, rather than be parked for a stray once it loses the focus. It
// reports whether it started a switch.
func (a *App) followMoved() bool {
	if !a.settings.HideInactive || a.drag != nil || a.fg.h != 0 || a.fg.timer != nil {
		return false
	}
	fg := catalog.RootOwner(winapi.Foreground())
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == fg })
	if i < 0 || a.park.IsParked(fg) {
		return false
	}
	w := a.windows[i]
	// Excluded windows are deliberately outside the stage model. In
	// particular, do not let a refresh triggered by another window's move
	// follow an excluded foreground window: groupsOf omits it, so switching
	// to its key would make every current stage window depart.
	if a.excluded(w) {
		return false
	}
	d := a.displayOf(w)
	if d == nil || !a.managed(d) || d.model.OnStage(a.groupKey(w)) || d.model.Settling(time.Now()) {
		return false
	}
	if debugOn {
		debugf("%q moved to %s", w.Title, d.mon.Device)
	}
	a.switchStage(d, []string{a.groupKey(w)}, w.HWND, false, false)
	return true
}

// stripUnder returns the display whose strip shows under a point.
func (a *App) stripUnder(p winapi.Point) *display {
	d := a.displayByHandle(winapi.MonitorFromPoint(p))
	if d == nil || !a.managed(d) || d.strip == nil || !d.strip.shown || !d.strip.rect.Contains(p) {
		return nil
	}
	return d
}

// sendDraggedToStrip prepares a card handoff. For an ordinary release the
// native move loop has already ended; for an in-drag handoff it is cancelled
// only after the flight layer has drawn its first frame over the real window.
func usesStatefulCardHandoff(state *windowDragSnapshot, continuousCorrection bool) bool {
	return continuousCorrection || state != nil && state.stateful()
}

func (a *App) sendDraggedToStrip(d *display, w catalog.Window, next []string, home, origin winapi.Rect, cancelMove bool, state *windowDragSnapshot, session *drag) {
	// This handoff bypasses switchStage, so snapshot the live desktop order
	// before parking the dragged HWND. Keep the same ordering history as a
	// normal stage departure, including ordinary-window card merges.
	a.captureStageZOrder(d)
	// Snapped/maximized/fullscreen windows always become stateful cards,
	// independently of the live-thumbnail setting. Their HWND-owned restore
	// snapshot is committed with the card and replayed when that card is picked.
	if !usesStatefulCardHandoff(state, a.settings.DWMContinuousCorrection) {
		a.sendDraggedToStripPreRewrite(d, w, next, home, origin, cancelMove)
		return
	}
	if debugOn {
		debugf("%q prepared for direct strip-card handoff", w.Title)
	}
	started := time.Now()
	if session != nil && !session.started.IsZero() { started = session.started }
	logWindowDragState("handoff/prepared", w.HWND, started, state)
	if a.activeWindowHandoffs == nil {
		a.activeWindowHandoffs = make(map[winapi.HWND]time.Time)
	}
	handoffToken := time.Now()
	a.activeWindowHandoffs[w.HWND] = handoffToken
	if cancelMove && session != nil {
		session.handoffPending = true
	}
	previousStage := a.heading(d)
	// The overlay must have a real, drawable frame before the native window
	// is hidden. Invalidate alone is only a paint request.
	alphaHidden := false
	handoff := func(done func(bool)) {
		finish := func(liveWindow, liveFrame winapi.Rect) {
			// The HWND may be destroyed while CancelMoveSize is running on
			// the worker. Never park, restore, or re-register state for a dead
			// handle; fail the landing so its model transaction rolls back.
			if !winapi.IsWindow(w.HWND) {
				a.forgetDestroyedWindow(w.HWND)
				done(false)
				return
			}
			logWindowDragState("handoff/cancel-complete-before-park", w.HWND, started, state)
			// WM_CANCELMODE may restore the drag-start rectangle. Put the
			// HWND back under the already-present flight layer before parking.
			if cancelMove && !liveWindow.Empty() {
				if now := winapi.WindowRect(w.HWND); now != liveWindow {
					winapi.Position(w.HWND, 0, liveWindow.Left, liveWindow.Top, 0, 0,
						winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				}
			}
			// Recompose a complete DWM surface if the live frame was clipped
			// by the display edge during the native drag.
			if cancelMove && !liveFrame.Empty() && d != nil {
				fit := winapi.FitInto(liveFrame, d.mon.Handle)
				dx, dy := fit.Left-liveFrame.Left, fit.Top-liveFrame.Top
				if dx != 0 || dy != 0 {
					winapi.Position(w.HWND, 0, liveWindow.Left+dx, liveWindow.Top+dy, 0, 0,
						winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
					winapi.DwmFlush()
					if d.strip != nil {
						d.strip.dropCardThumbnails(a.groupKey(w))
					}
				}
			}
			logWindowDragState("handoff/before-park", w.HWND, started, state)
			parked := false
			if a.settings.HideInactive {
				// This is a visual handoff barrier: an async SetWindowPos can return
				// before the HWND has left the desktop, so restoring alpha here
				// would expose the maximized source for a few compositor frames.
				parked = a.parkWindow(w.HWND, true)
				if parked {
					if state != nil && state.stateful() {
						a.park.SetRestoreState(w.HWND, state.parkingState())
					}
					a.park.Rehome(w.HWND, home)
				}
			}
			if !parked {
				flags := uint32(winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate)
				winapi.Position(w.HWND, 0, home.Left, home.Top, 0, 0, flags)
				if a.settings.HideInactive {
					if debugOn {
						debugf("drag into card: could not park real window %v; restored it at its home", w.HWND)
					}
				}
			} else {
				a.parkCardGroupSiblings(d, w)
			}
			if state != nil && state.stateful() && !parked && a.park != nil {
				a.park.RememberRestoreState(w.HWND, home, state.parkingState())
			}
			// Restore the temporary layered-window fallback only after the
			// HWND is parked (or returned home if parking failed).
			if alphaHidden {
				// Flush the completed synchronous park before making the HWND visible
				// to DWM again. The flight overlay remains responsible for the card.
				winapi.DwmFlush()
				winapi.RestoreTemporaryWindowAlpha(w.HWND)
				alphaHidden = false
				if debugOn {
					debugf("drag into card: restored temporary layered alpha for HWND %v", w.HWND)
				}
			}
			// Reveal only after the HWND is safely at its off-screen parking
			// spot (or back at home if parking failed). DWM cloak leaves Win32
			// visibility untouched, so it cannot be mistaken for a close.
			if a.handoffHidden[w.HWND] != (time.Time{}) {
				if !winapi.SetCloaked(w.HWND, false) {
					if debugOn {
						debugf("drag into card: could not uncloak HWND %v after parking", w.HWND)
					}
				} else {
					logWindowDragState("handoff/uncloaked-after-park", w.HWND, started, state)
				}
			}
			// Do not poll for a card thumbnail here. The landing flight still
			// covers the card, so its DWM registration is intentionally deferred
			// until the strip presents the real card. showCardThumbnails reads
			// WindowRect and FrameBounds at that point, after parking, and thus
			// registers the correct post-handoff source rectangle on first use.
			logWindowDragState("handoff/after-park", w.HWND, started, state)
			if state != nil && state.stateful() {
				if a.dragRestore == nil {
					a.dragRestore = make(map[winapi.HWND]windowDragSnapshot)
				}
				a.dragRestore[w.HWND] = *state
			}
			after(1200*time.Millisecond, func() {
				a.clearWindowHandoff(w.HWND, handoffToken)
			})
			if cancelMove && session != nil {
				session.handoffPending = false
				if !winapi.IsWindow(w.HWND) {
					if a.drag == session {
						a.drag = nil
					}
				} else if session.nativeEnded && a.drag == session {
					a.drag = nil
				}
			}
			logWindowDragState("handoff/committed", w.HWND, started, state)
			done(true)
		}
		liveWindow := winapi.WindowRect(w.HWND)
		liveFrame := winapi.FrameBounds(w.HWND)
		// Stateful windows need protection while Windows unwinds their native
		// move loop. With live card-content correction enabled, ordinary
		// windows use the same protected parking transaction as well: keep the
		// real HWND out of the compositor while it is moved to its parking spot.
		protectWindowDuringHandoff := a.settings.HideInactive &&
			(a.settings.DWMContinuousCorrection || state != nil && state.stateful())
		cloakedForHandoff := false
		suppressLiveWindow := func(phase string) {
			if !protectWindowDuringHandoff {
				return
			}
			if a.handoffHidden == nil {
				a.handoffHidden = make(map[winapi.HWND]time.Time)
			}
			a.handoffHidden[w.HWND] = time.Now()
			if !winapi.SetCloaked(w.HWND, true) {
				// Some top-level windows reject DWM cloak. Fall back to a
				// temporary layered alpha of zero without changing Win32
				// visibility or sending an accessibility hide event.
				delete(a.handoffHidden, w.HWND)
				if winapi.SetTemporaryWindowAlpha(w.HWND, 0) {
					alphaHidden = true
					if debugOn {
						debugf("drag into card: DWM-cloak failed; using temporary layered alpha for HWND %v", w.HWND)
					}
				} else {
					if debugOn {
						debugf("drag into card: DWM-cloak and layered-alpha fallback failed for HWND %v; continuing handoff without visual suppression", w.HWND)
					}
				}
				return
			}
			cloakedForHandoff = true
			logWindowDragState(phase, w.HWND, started, state)
		}
		if cancelMove {
			// The flight has already drawn over the source HWND. Suppress the
			// live surface before asking Windows to unwind its modal move loop.
			suppressLiveWindow("handoff/cloaked-before-cancel")
			logWindowDragState("handoff/cancel-request", w.HWND, started, state)
			// CancelMoveSize polls the owning GUI thread for up to 700 ms.
			// Keep that wait off the UI thread; the flight holds its final
			// frame until this worker returns and the HWND is safely parked.
			go func() {
				if !winapi.CancelMoveSize(w.HWND) {
					if !winapi.IsWindow(w.HWND) {
						post(func() {
							a.forgetDestroyedWindow(w.HWND)
							done(false)
						})
						return
					}
					logWindowDragState("handoff/cancel-failed", w.HWND, started, state)
					post(func() {
						// Recheck on the UI thread: the window can be destroyed
						// after the worker's check but before this callback runs.
						if !winapi.IsWindow(w.HWND) {
							a.forgetDestroyedWindow(w.HWND)
							done(false)
							return
						}
						if cloakedForHandoff {
							winapi.SetCloaked(w.HWND, false)
							delete(a.handoffHidden, w.HWND)
							cloakedForHandoff = false
						}
						if alphaHidden {
							winapi.RestoreTemporaryWindowAlpha(w.HWND)
							alphaHidden = false
						}
						done(false)
					})
					return
				}
				// The HWND can disappear while the native modal loop unwinds.
				// Do not queue finish against a handle that no longer exists.
				if !winapi.IsWindow(w.HWND) {
					post(func() {
						a.forgetDestroyedWindow(w.HWND)
						done(false)
					})
					return
				}
				// Keep the DWM surface cloaked through modal-loop unwind and parking.
				// Unlike SW_HIDE, DWM cloak is not reversed by the move loop and
				// does not generate EVENT_OBJECT_HIDE.
				if cloakedForHandoff {
					logWindowDragState("handoff/cancel-complete-cloaked", w.HWND, started, state)
				}
				post(func() { finish(liveWindow, liveFrame) })
			}()
			return
		}
		// A release after the native move loop has ended still follows the
		// same protected parking sequence when live card correction is on.
		// The flight owns the source visually, so cloak only at this handoff
		// boundary and reveal again after parking has completed.
		suppressLiveWindow("handoff/cloaked-before-park")
		finish(liveWindow, liveFrame)
	}
	// Switch the model first so refresh lays out the destination card. The
	// window's last stage still is already available in the common case; use
	// it immediately rather than waiting for a fresh capture before showing
	// the handoff animation.
	from := poseOf(origin)
	d.model.Switch(next, time.Now())
	// Suppress the destination's real strip card before refresh can draw it.
	// Previously refresh presented the resting card before the async capture
	// completed and dragIntoCard enabled externalLayer, causing a visible
	// final-card flash before the window-to-card animation began.
	key := a.groupKey(w)
	card := d.card(key)
	rollback := func() {
		d.model.Switch(previousStage, time.Now())
		card.externalLayer, card.externalPresented, card.externalAnimating = false, false, false
		if d.strip != nil {
			d.strip.setDragging(false)
			d.strip.win.Invalidate()
		}
		a.setCardDrag(nil)
		if a.flights != nil {
			a.flights.endDrag(d, 0)
		}
		if a.activeWindowHandoffs[w.HWND] == handoffToken {
			delete(a.activeWindowHandoffs, w.HWND)
		}
		if session != nil {
			session.toStrip = false
			session.handoffPending = false
			// A failed handoff normally resumes the user's native drag. If
			// its HWND was destroyed meanwhile, the session must stay retired.
			if !winapi.IsWindow(w.HWND) {
				if a.drag == session {
					a.drag = nil
				}
			} else if session.nativeEnded {
				if a.drag == session {
					a.drag = nil
				}
			} else {
				a.drag = session
			}
		}
		a.windows = a.cat.Windows()
		a.refresh()
		a.redraw()
	}
	card.externalLayer = true
	card.externalPresented = false
	card.externalAnimating = false
	card.externalFrom = pose{}
	card.externalStarted = time.Time{}
	a.windows = a.cat.Windows()
	a.refresh()

	startFlight := func() bool {
		return a.flights != nil && a.flights.dragIntoCard(d, w, from, handoff, rollback)
	}
	fallbackStarted := false
	flightStarted := false
	cancelled := false
	launchFromCapture := func() {
		if cancelled || flightStarted {
			return
		}
		if st := a.media.still(w.HWND); st != nil && st.fly != nil && !a.media.pending[w.HWND] &&
			(state == nil || state.mode != windowDragMaximized || maximizedStillMatches(st, state.frame)) {
			flightStarted = true
			if !startFlight() {
				rollback()
			}
			a.redraw()
			return
		}
		// Never start a second PrintWindow while the pre-drag capture is
		// still operating on this HWND. Wait for it, or roll the transaction
		// back if it does not finish promptly.
		if a.media.pending[w.HWND] || fallbackStarted {
			return
		}
		fallbackStarted = true
		captureDone := func() {
			if cancelled || flightStarted {
				return
			}
			if a.media.pending[w.HWND] {
				cancelled = true
				rollback()
				return
			}
			st := a.media.still(w.HWND)
			if st == nil || st.fly == nil ||
				(state != nil && state.mode == windowDragMaximized && !maximizedStillMatches(st, state.frame)) {
				cancelled = true
				rollback()
				if debugOn {
					debugf("drag into card: no validated drawable still; rolled back the handoff")
				}
				return
			}
			flightStarted = true
			if !startFlight() {
				rollback()
				if debugOn {
					debugf("drag into card: capture produced no drawable animation; rolled back the card handoff")
				}
			}
			a.redraw()
		}
		if state != nil && state.mode == windowDragMaximized {
			// Never fall back to an unvalidated normal-sized PrintWindow for
			// a maximized drag. A rejected frame must leave the prior still
			// intact or roll the handoff back.
			a.media.captureMaximizedFrame(w.HWND, state.frame, 500*time.Millisecond, captureDone)
		} else {
			a.media.captureActive([]winapi.HWND{w.HWND}, true, false, 500*time.Millisecond, captureDone)
		}
	}
	if state != nil && state.stateful() && a.media.pending[w.HWND] {
		a.media.whenReady(w.HWND, launchFromCapture)
		// Do not race a hung capture with a second operation on the same HWND.
		after(900*time.Millisecond, func() {
			if !cancelled && !flightStarted && a.media.pending[w.HWND] {
				cancelled = true
				rollback()
			} else {
				launchFromCapture()
			}
		})
	} else {
		launchFromCapture()
	}
}

// sendDraggedToStripPreRewrite keeps the original ordinary-window handoff
// used before the stateful handoff rewrite. It intentionally preserves the
// original capture, native-loop cancellation, parking and animation order.
func (a *App) sendDraggedToStripPreRewrite(d *display, w catalog.Window, next []string, home, origin winapi.Rect, cancelMove bool) {
	if debugOn {
		debugf("%q prepared for pre-rewrite strip-card handoff", w.Title)
	}
	handoff := func(done func(bool)) {
		liveWindow := winapi.WindowRect(w.HWND)
		liveFrame := winapi.FrameBounds(w.HWND)
		if cancelMove && !winapi.CancelMoveSize(w.HWND) {
			if debugOn {
				debugf("drag into card: could not end native move loop for %v; leaving HWND untouched", w.HWND)
			}
			done(false)
			return
		}
		if cancelMove && !liveWindow.Empty() {
			if now := winapi.WindowRect(w.HWND); now != liveWindow {
				winapi.Position(w.HWND, 0, liveWindow.Left, liveWindow.Top, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			}
		}
		if cancelMove && !liveFrame.Empty() && d != nil {
			fit := winapi.FitInto(liveFrame, d.mon.Handle)
			dx, dy := fit.Left-liveFrame.Left, fit.Top-liveFrame.Top
			if dx != 0 || dy != 0 {
				winapi.Position(w.HWND, 0, liveWindow.Left+dx, liveWindow.Top+dy, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				winapi.DwmFlush()
				if d.strip != nil {
					d.strip.dropCardThumbnails(a.groupKey(w))
				}
			}
		}
		parked := false
		if a.settings.HideInactive {
			parked = a.parkWindow(w.HWND, false)
			if parked {
				a.park.Rehome(w.HWND, home)
			}
		}
		if !parked {
			winapi.Position(w.HWND, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			if a.settings.HideInactive {
				if debugOn {
					debugf("drag into card: could not park real window %v; restored it at its home", w.HWND)
				}
			}
		} else {
			a.parkCardGroupSiblings(d, w)
		}
		done(true)
	}

	from := poseOf(origin)
	d.model.Switch(next, time.Now())
	key := a.groupKey(w)
	card := d.card(key)
	card.externalLayer = true
	card.externalPresented = false
	card.externalAnimating = false
	card.externalFrom = pose{}
	card.externalStarted = time.Time{}
	a.windows = a.cat.Windows()
	a.refresh()

	startFlight := func() bool {
		return a.flights != nil && a.flights.dragIntoCard(d, w, from, handoff, nil)
	}
	// The pre-rewrite path made one full-window capture attempt and did not
	// filter an HWND merely because its native move loop was still active.
	// captureActive preserves that behavior with the current media pipeline.
	a.media.captureActive([]winapi.HWND{w.HWND}, true, false, 300*time.Millisecond, func() {
		if !startFlight() {
			card.externalLayer = false
			card.externalPresented = false
			if d.strip != nil {
				d.strip.win.Invalidate()
			}
			if debugOn {
				debugf("drag into card: capture produced no drawable animation; restored real card")
			}
		}
		a.redraw()
	})
}

// sendToStrip takes the app of a window dragged into a display's strip off
// the stage, into a card of its own; the others stay. The window goes back
// to where the drag began, for when its app returns.
func (a *App) sendToStrip(d *display, w catalog.Window, from winapi.Rect) {
	if debugOn {
		debugf("%q dragged into the strip", w.Title)
	}
	next := slices.DeleteFunc(a.heading(d), func(app string) bool { return app == a.groupKey(w) })
	if a.settings.HideInactive {
		a.dropHomes[w.HWND] = from
	} else {
		// Nothing is parked: the window goes back at once.
		winapi.Position(w.HWND, 0, from.Left, from.Top, 0, 0,
			winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
	}
	a.switchStage(d, next, 0, true, false)
}

// sendAcross puts the app of a window dragged into the strip of another
// display into a card there, and the stage there back as it was before
// the window came over. The window moves onto that display, clear of the
// strip, for when its app comes out of the card.
func (a *App) sendAcross(d *display, w catalog.Window, stage []string) {
	if debugOn {
		debugf("%q dragged into the strip of %s", w.Title, d.mon.Device)
	}
	f := winapi.FitInto(w.Frame, d.mon.Handle)
	x, y := w.Rect.Left+f.Left-w.Frame.Left, w.Rect.Top+f.Top-w.Frame.Top
	winapi.Position(w.HWND, 0, x, y, 0, 0, winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
	// Record the new home before parking so the card returns to this display,
	// and make the handover use synchronous parking to prevent drag-loop races.
	a.dropHomes[w.HWND] = winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
	next := slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == a.groupKey(w) })
	a.switchStage(d, next, 0, false, false)
}
