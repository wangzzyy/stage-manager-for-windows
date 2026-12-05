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
type dragHandoff struct {
	moveEnded  bool
	frameReady bool
	done       bool
	cover      func()
	finish     func()
}

func (h *dragHandoff) ready(cover, finish func()) {
	if h == nil || h.frameReady {
		return
	}
	h.frameReady, h.cover, h.finish = true, cover, finish
	// The flight layer has now built a frame over the live HWND. Cloak it
	// immediately so it cannot reappear when the 420ms flight ends while
	// the user is still holding the native move loop.
	if h.cover != nil {
		h.cover()
	}
	h.run()
}

func (h *dragHandoff) end() {
	h.moveEnded = true
	h.run()
}

func (h *dragHandoff) run() {
	if h != nil && !h.done && h.moveEnded && h.frameReady && h.finish != nil {
		h.done = true
		h.finish()
	}
}

type drag struct {
	h    winapi.HWND
	from winapi.Rect // where it was as the move began
	home *display    // the display it was on then
	// at is the display it is over, since since; over the one whose stage
	// made way for it, and stage what was on that stage.
	at, over *display
	since     time.Time
	stage     []string
	dwell     *time.Timer
	converted bool          // the window has already become a strip card while still being dragged
	handoff   *dragHandoff
}

// startDrag follows window h, which the user began to move.
func (a *App) startDrag(h winapi.HWND) {
	// Excluded windows are outside Stage Manager's drag model too. Do not
	// let their move/size events make another display's stage yield.
	if a.excludedHandle(h) {
		debugf("drag %x ignored: excluded", h)
		return
	}
	if a.drag != nil && a.drag.dwell != nil {
		a.drag.dwell.Stop()
	}
	home := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
	a.drag = &drag{h: h, from: winapi.WindowRect(h), home: home, at: home}
}

// dragOver makes way for a window dragged onto another display, as macOS
// does: the stage there flies into the strip once the window comes over,
// and back out should the window leave again before it is let go.
func (a *App) dragOver() {
	g := a.drag
	if !a.ready || g == nil || g.converted || a.excludedHandle(g.h) {
		return
	}
	// By its visible frame, as displayOf goes: a switch must not take the
	// window for one of the stage it leaves, and park it under the pointer.
	// Not by its size: crossing to a display of another DPI resizes it.
	d := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(g.h)))
	if d != g.at {
		g.at, g.since = d, time.Now()
	}
	// Turn the dragged window into a real card as soon as the pointer enters
	// a visible strip. The ordinary stage switch owns the capture, flight,
	// parking and card creation; mouse-up must not run the drop a second time.
	if target := a.stripUnder(winapi.Cursor()); target != nil {
		if i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == g.h }); i >= 0 {
			w := a.windows[i]
			key := a.groupKey(w)
			if target == g.home && slices.Contains(a.heading(target), key) {
				origin := winapi.FrameBounds(g.h)
				// Keep the real window visible until the flight layer covers it.
				// Edge parking waits for the native move loop to end naturally.
				g.converted = true
				// Start the card's external drag before the native move loop
				// ends. The loop-end event may clear a.drag before the switch
				// has finished arranging the new card.
				a.beginWindowCardDrag(target, key)
				var gate *dragHandoff
				if a.settings.HideInactive && a.settings.DWMContinuousCorrection {
					gate = &dragHandoff{}
					g.handoff = gate
				}
				a.sendDraggedToStrip(target, w, slices.DeleteFunc(a.heading(target), func(app string) bool { return app == key }), g.from, origin, gate)
				return
			}
			if target != g.home && a.settings.HideInactive {
				origin := winapi.FrameBounds(g.h)
				stage := g.stage
				if target != g.over {
					stage = a.heading(target)
				}
				// Keep the real window visible until the flight layer covers it.
				// Edge parking waits for the native move loop to end naturally.
				g.converted = true
				// Preserve the pointer gesture independently of a.drag: the
				// native move-size-end event can arrive before card creation.
				a.beginWindowCardDrag(target, key)
				a.leave(g.home, w)
				x, y := w.Rect.Left+winapi.FitInto(w.Frame, target.mon.Handle).Left-w.Frame.Left, w.Rect.Top+winapi.FitInto(w.Frame, target.mon.Handle).Top-w.Frame.Top
				home := winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
				var gate *dragHandoff
				if a.settings.HideInactive && a.settings.DWMContinuousCorrection {
					gate = &dragHandoff{}
					g.handoff = gate
				}
				a.sendDraggedToStrip(target, w, slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key }), home, origin, gate)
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
	moved := g != nil && g.h == h
	if moved {
		// Where it was let go. A converted card waits for both the flight's
		// first covered frame and this natural end of the native move loop.
		a.dragOver()
		if g.handoff != nil {
			g.handoff.end()
		}
	}
	if g != nil && g.dwell != nil {
		g.dwell.Stop()
	}
	a.drag = nil
	if moved && g.converted {
		// The stage switch already owns this window and its card. The end of
		// the native move only ends the pointer gesture; it is not another drop.
		if a.settings.DWMContinuousCorrection {
			a.parkingLayoutDirty = true
		}
		a.refreshSoon()
		return
	}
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
		debugf("move-size-end %x ignored: excluded", h)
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
			// A resize that ends over the strip is no drag into it.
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
	// A stage that did not make way during the drag, as one whose windows
	// are never hidden or one let go of at once, takes the window now.
	if d != nil && a.managed(d) && !slices.Contains(a.heading(d), a.groupKey(w)) {
		a.switchStage(d, []string{a.groupKey(w)}, w.HWND, false, false)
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
	debugf("%q moved to %s", w.Title, d.mon.Device)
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

// sendDraggedToStrip prepares a card handoff. With edge parking enabled,
// the real window stays visible until the flight has covered it and the
// native move loop has ended naturally; then it is parked without cancelling
// the loop (which can restore the window to its drag-start rectangle).
func (a *App) sendDraggedToStrip(d *display, w catalog.Window, next []string, home, origin winapi.Rect, gate *dragHandoff) {
	debugf("%q prepared for direct strip-card handoff", w.Title)
	// The overlay must have a real, drawable frame before the native window
	// is handed over. In particular, Invalidate alone is only a paint request.
	var dragRect winapi.Rect
	handoff := func() {
		// The native move loop is ended as soon as the flight covers the HWND.
		// dragRect was sampled before cancellation, so parking uses the actual
		// drag position even if WM_CANCELMODE restores the starting rectangle.
		edgeParking := a.settings.HideInactive && a.settings.DWMContinuousCorrection
		parkFrom := dragRect
		if parkFrom.Empty() {
			parkFrom = winapi.WindowRect(w.HWND)
		}
		if edgeParking {
			// This callback runs only after WM_EXITSIZEMOVE. Do not send
			// WM_CANCELMODE: Windows may roll the HWND back to drag start.
			// The first covered flight frame already cloaked the HWND, so
			// it stayed out of composition for the remainder of the animation
			// without changing WS_VISIBLE or ending the native move loop.
			// Park from the final live drag rectangle, then uncloak the parked
			// HWND so DWM thumbnails can keep sampling it normally.
			defer func() {
				winapi.SetCloaked(w.HWND, false)
				winapi.DwmFlush()
			}()
			display := a.displayByHandle(winapi.MonitorFromRect(parkFrom))
			if display == nil || !a.managed(display) {
				display = d
			}
			parked := a.park.ParkImmediateFromOnEdge(w.HWND, parkFrom, display.mon.Monitor, a.right(display))
			if parked {
				a.park.Rehome(w.HWND, home)
			} else {
				// Never leave a failed handoff at a transient drag position.
				winapi.SetWindowPos(w.HWND, 0, home.Left, home.Top, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				debugf("drag into card: edge parking failed for %v; restored it at home", w.HWND)
			}
			winapi.DwmFlush()
			return
		}

		// Legacy/off mode keeps the original short hide-and-park handoff.
		// Ignore its matching WinEvents so the temporary hide is not
		// mistaken for an app closing.
		if a.handoffHidden == nil {
			a.handoffHidden = make(map[winapi.HWND]time.Time)
		}
		a.handoffHidden[w.HWND] = time.Now().Add(2 * time.Second)
		winapi.Hide(w.HWND)
		if winapi.IsWindowVisible(w.HWND) {
			winapi.SetWindowPos(w.HWND, 0, 0, 0, 0, 0,
				winapi.SwpHideWindow|winapi.SwpNoMove|winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
		}
		if winapi.IsWindowVisible(w.HWND) {
			winapi.ShowNoActivate(w.HWND)
			debugf("drag into card: could not hide real window %v; aborting handoff", w.HWND)
			return
		}
		winapi.DwmFlush()
		parkFrom = winapi.WindowRect(w.HWND)
		if !winapi.CancelMoveSize(w.HWND) {
			winapi.ShowNoActivate(w.HWND)
			winapi.DwmFlush()
			debugf("drag into card: could not end native move loop for %v; restored real window", w.HWND)
			return
		}
		parked := false
		if a.settings.HideInactive {
			if a.settings.DWMContinuousCorrection {
				if d := a.displayByHandle(winapi.MonitorFromRect(home)); d != nil && a.managed(d) {
					parked = a.park.ParkImmediateFromOnEdge(w.HWND, parkFrom, d.mon.Monitor, a.right(d))
				} else {
					parked = a.park.ParkImmediateFrom(w.HWND, parkFrom)
				}
			} else {
				// With the feature off, keep PR #96's original off-screen
				// parking path for windows handed off from a native drag.
				parked = a.park.ParkImmediateFrom(w.HWND, parkFrom)
			}
			if parked {
				a.park.Rehome(w.HWND, home)
			}
		}
		if !parked {
			// If parking is disabled or failed, put the window at its intended
			// home before making it visible again; never expose the stale
			// starting rectangle restored by the native move loop.
			winapi.SetWindowPos(w.HWND, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
		}
		// Parked windows remain WS_VISIBLE but sit beyond the desktop. This
		// keeps enumeration and later restoration working as usual.
		winapi.ShowNoActivate(w.HWND)
		winapi.DwmFlush()
		if a.settings.HideInactive && !parked {
			debugf("drag into card: could not park real window %v; restored it at its home", w.HWND)
		}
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
	card.externalLayer = true
	card.externalPresented = false
	card.externalAnimating = false
	card.externalFrom = pose{}
	card.externalStarted = time.Time{}
	a.windows = a.cat.Windows()
	a.refresh()

	flightHandoff := handoff
	if gate != nil {
		// The flight layer invokes this only after its first frame has
		// actually covered the live HWND. Do not mark the frame ready merely
		// because dragIntoCard accepted the animation request.
		flightHandoff = func() {
			gate.ready(func() {
				// The first flight frame covers the live HWND. Cloak it, sample
				// its final drag rectangle, then end the native move loop now;
				// otherwise the real window keeps following the pointer beside
				// the shrinking flight and its DWM/card representations.
				dragRect = winapi.WindowRect(w.HWND)
				a.flights.holdWindowCover(d, w.HWND)
				if !winapi.SetCloaked(w.HWND, true) {
					debugf("drag into card: could not cloak real window %v after flight cover", w.HWND)
				}
				winapi.DwmFlush()
				if winapi.CancelMoveSize(w.HWND) {
					// CancelMoveSize waits until the native loop is gone. End
					// the gate explicitly as well as accepting WM_EXITSIZEMOVE;
					// end() is idempotent if the WinEvent arrived synchronously.
					gate.end()
				} else {
					debugf("drag into card: could not end native move loop for %v after flight cover", w.HWND)
				}
			}, func() {
				handoff()
				// Clear the cover only after parking has completed and the
				// handoff has uncloaked the real window.
				a.flights.releaseWindowCover(d, w.HWND)
			})
		}
	}
	startFlight := func() bool {
		return a.flights != nil && a.flights.dragIntoCard(d, w, from, flightHandoff)
	}
	// Capture only the dragged HWND. A desktop BitBlt is not a window
	// capture: it includes whichever windows happen to overlap its rectangle.
	// Use the window's PrintWindow capture path and let its timeout keep a
	// hung application from holding up the handoff.
	a.media.capture([]winapi.HWND{w.HWND}, true, false, 300*time.Millisecond, func() {
		if !startFlight() {
			// No overlay will take over; restore the real card after a failed
			// capture so externalLayer cannot leave it permanently invisible.
			card.externalLayer = false
			card.externalPresented = false
			debugf("drag into card: capture produced no drawable animation; restored real card")
		} else if gate == nil {
			// Legacy mode performs its handoff as soon as the flight's first
			// frame covers the real HWND.
			handoff()
		}
		a.redraw()
	})
}

// sendToStrip takes the app of a window dragged into a display's strip off
// the stage, into a card of its own; the others stay. The window goes back
// to where the drag began, for when its app returns.
func (a *App) sendToStrip(d *display, w catalog.Window, from winapi.Rect) {
	debugf("%q dragged into the strip", w.Title)
	next := slices.DeleteFunc(a.heading(d), func(app string) bool { return app == a.groupKey(w) })
	if a.settings.HideInactive {
		a.dropHomes[w.HWND] = from
	} else {
		// Nothing is parked: the window goes back at once.
		winapi.SetWindowPos(w.HWND, 0, from.Left, from.Top, 0, 0,
			winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
	}
	a.switchStage(d, next, 0, true, false)
}

// sendAcross puts the app of a window dragged into the strip of another
// display into a card there, and the stage there back as it was before
// the window came over. The window moves onto that display, clear of the
// strip, for when its app comes out of the card.
func (a *App) sendAcross(d *display, w catalog.Window, stage []string) {
	debugf("%q dragged into the strip of %s", w.Title, d.mon.Device)
	f := winapi.FitInto(w.Frame, d.mon.Handle)
	x, y := w.Rect.Left+f.Left-w.Frame.Left, w.Rect.Top+f.Top-w.Frame.Top
	winapi.SetWindowPos(w.HWND, 0, x, y, 0, 0, winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
	// Record the new home before parking so the card returns to this display,
	// and make the handover use synchronous parking to prevent drag-loop races.
	a.dropHomes[w.HWND] = winapi.Rect{Left: x, Top: y, Right: x + w.Rect.W(), Bottom: y + w.Rect.H()}
	next := slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == a.groupKey(w) })
	a.switchStage(d, next, 0, false, false)
}
