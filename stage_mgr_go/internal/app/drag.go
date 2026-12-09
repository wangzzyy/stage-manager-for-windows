package app

import (
	"fmt"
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
	from winapi.Rect // card home rectangle, not necessarily the live drag rectangle
	home *display
	state windowDragState

	at, over *display
	since time.Time
	stage []string
	dwell *time.Timer
	toStrip bool

	captureAtDragStart bool
	dragStartCaptureOK bool
	transitionsDisabled bool
	restartPending bool
	originStage []string
	traceState string
}

// startDrag follows window h, which the user began to move.
func (a *App) startDrag(h winapi.HWND) {
	// Excluded windows are outside Stage Manager's drag model too. Do not
	// let their move/size events make another display's stage yield.
	if a.excludedHandle(h) {
		debugf("drag %x ignored: excluded", h)
		return
	}
	// Windows can deliver another MOVE-SIZE-START after it has normalized
	// the HWND during the same caption gesture. Do not let that second event
	// replace the stateful snapshot with the ordinary fast-path session.
	if previous := a.drag; previous != nil && previous.h == h && previous.state.isStateful() {
		// Once a stateful session has entered strip handoff, it remains the
		// owner of this HWND until sendStatefulDraggedToStrip reaches cleanup.
		// Windows can still deliver a queued MOVE-SIZE-START during that
		// interval; never let the ordinary fast path replace the handoff
		// session and route its MOVE-SIZE-END through ordinary handling.
		if previous.toStrip {
			debugf("drag-session-start ignored during stateful handoff h=%x session=%p mode=%d", h, previous, previous.state.mode)
			return
		}
		// A fullscreen restart deliberately starts a replacement native
		// caption loop and must rejoin the existing session below.
		if !previous.restartPending {
			debugf("drag-session-start ignored duplicate h=%x session=%p mode=%d stateful=true currentZoomed=%t currentSnapped=%t",
				h, previous, previous.state.mode, winapi.IsZoomed(h), winapi.IsSnapped(h))
			return
		}
	}
	// A successful card restore leaves a one-shot native-state hint. Read it
	// before the ordinary fast path: Windows may already have normalized a
	// maximized/snapped HWND by the time MOVE-SIZE-START is delivered.
	restoreHint, hasRestoreHint := a.park.TakeDragRestoreHint(h)
	// Keep the original ordinary-window start path independent from stateful
	// window snapshots and drag bookkeeping when no prior stateful restore exists.
	if !hasRestoreHint && !winapi.IsZoomed(h) && !winapi.IsSnapped(h) {
		normal, _, fullscreen := winapi.FullscreenRestoreRect(h)
		if !fullscreen && normal.Empty() {
			if a.drag != nil && a.drag.state.isStateful() {
				if a.drag.dwell != nil { a.drag.dwell.Stop() }
				if a.drag.transitionsDisabled { winapi.SetTransitionsDisabled(a.drag.h, false) }
				a.media.setDragging(a.drag.h, false)
			} else if a.drag != nil && a.drag.dwell != nil {
				a.drag.dwell.Stop()
			}
			home := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
			a.drag = &drag{h: h, from: winapi.WindowRect(h), home: home, at: home}
			return
		}
	}
	// A fullscreen gesture still needs a fresh caption loop after its
	// borderless frame is normalized. Rejoin that same session here.
	if previous := a.drag; previous != nil && previous.h == h && previous.restartPending {
		previous.restartPending = false
		previous.state.NativeRestarted = true
		previous.at = a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
		previous.since = time.Now()
		debugf("fullscreen drag resumed through shared session %x", h)
		return
	}
	if a.drag != nil {
		if a.drag.dwell != nil { a.drag.dwell.Stop() }
		if a.drag.transitionsDisabled { winapi.SetTransitionsDisabled(a.drag.h, false) }
		if a.drag.state.isStateful() { a.media.setDragging(a.drag.h, false) }
	}
	state := captureWindowDragState(h)
	if hasRestoreHint {
		state.applyDragRestoreHint(restoreHint)
		debugf("drag %x recovered prior card state hint mode=%d frame=%v normal=%v", h, restoreHint.Mode, restoreHint.Frame, restoreHint.NormalRect)
	}
	if state.isStateful() {
		// A new title-bar gesture owns a new immutable snapshot. Discard any
		// restore metadata left by an earlier handoff; it must never become
		// the baseline for this drag or affect the card's home geometry.
		a.park.ClearRestoreStateForDrag(h)
		a.media.setDragging(h, true)
	}
	home := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(h)))
	from := winapi.WindowRect(h)
	if state.isStateful() { from = state.homeRect() }
	g := &drag{h:h, from:from, home:home, at:home, state:state}
	if debugOn && state.isStateful() {
		g.traceState = windowStateTraceKey(h)
	}
	if state.needsTransitionSuppression() {
		winapi.SetTransitionsDisabled(h, true)
		g.transitionsDisabled = true
	}
	a.drag = g
	debugf("drag-session-start h=%x session=%p mode=%d stateful=%t from=%v home=%v", h, g, g.state.mode, g.state.isStateful(), g.from, g.home)
	if state.isMaximizedOrSnapped() || state.mode == dragWindowFullscreen {
		g.captureAtDragStart = true
		// Capture the HWND itself, like an ordinary window. This runs
		// asynchronously with a bounded wait, so it cannot stall the native
		// caption-drag loop and cannot include unrelated floating UI.
		g.dragStartCaptureOK = a.media.still(h) != nil
		captureFrame := g.state.OriginalFrame
		switch g.state.mode {
		case dragWindowMaximized:
			// MOVE-SIZE-START may arrive after Windows has already restored
			// the HWND. The monitor frame is the stable pre-drag capture size.
			if monitor := winapi.MonitorInfo(winapi.MonitorFromRect(g.state.OriginalFrame)); !monitor.Monitor.Empty() {
				captureFrame = monitor.Monitor
			}
		case dragWindowSnapped:
			if !g.state.SnapRect.Empty() {
				captureFrame = g.state.SnapRect
			}
		case dragWindowFullscreen:
			if !g.state.FullscreenFrame.Empty() {
				captureFrame = g.state.FullscreenFrame
			}
		}
		a.media.captureDragStart(h, captureFrame, func() {
			// A capture may finish after this drag was cancelled or replaced.
			// Only attach its result to the session that requested it.
			if a.drag == g && a.media.still(h) != nil {
				g.dragStartCaptureOK = true
			}
		})
	}
	traceWindowState("move-size-start", h, &g.state)
}

// dragOver makes way for a window dragged onto another display, as macOS
// does: the stage there flies into the strip once the window comes over,
// and back out should the window leave again before it is let go.
func (a *App) dragOver() {
	g := a.drag
	if g == nil || !g.state.isStateful() {
		a.dragOverOrdinary()
		return
	}
	a.dragOverStateful()
}

func (a *App) dragOverOrdinary() {
	g := a.drag
	if !a.ready || g == nil || g.toStrip || a.excludedHandle(g.h) {
		return
	}
	d := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(g.h)))
	if d != g.at {
		g.at, g.since = d, time.Now()
	}
	if strip := a.stripUnder(winapi.Cursor()); strip != nil && !g.toStrip {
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

func (a *App) dragOverStateful() {
	g := a.drag
	// Observe every native drag callback, but write only when the actual
	// window state changes. This catches short-lived transitions without
	// producing a line for every mouse movement.
	if debugOn && g != nil {
		key := windowStateTraceKey(g.h)
		if key != g.traceState {
			g.traceState = key
			traceWindowState("drag-state-change", g.h, &g.state)
		}
	}
	if !a.ready || g == nil || g.toStrip || a.excludedHandle(g.h) {
		return
	}
	// By its visible frame, as displayOf goes: a switch must not take the
	// window for one of the stage it leaves, and park it under the pointer.
	// Not by its size: crossing to a display of another DPI resizes it.
	d := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(g.h)))
	if d != g.at { g.at, g.since = d, time.Now() }
	// Windows automatically converts a maximized or snapped caption drag
	// into a normal window. Capture that first restored rectangle, then
	// restart the native caption loop once so both states rejoin one gesture.
	// Preserve the native drag gesture, but begin the card handoff as soon
	// as the pointer reaches a visible strip. The flight covers the live HWND
	// before its handoff callback ends the native move loop and parks it.
	if strip := a.stripUnder(winapi.Cursor()); strip != nil && !g.toStrip {
		if g.state.mode == dragWindowFullscreen && !g.state.NativeRestarted && winapi.LeftButtonDown() {
			// Normalize the native gesture only. The restarted loop re-enters
			// this same dragOver and common window-to-card handoff.
			if a.restartFullscreenDrag(g,g.state.FullscreenNormal) { return }
			return
		}
		if a.beginStatefulDraggedStripDrop(g, strip) { return }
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
	if g == nil {
		debugf("move-size-end dispatch h=%x session=nil route=ordinary", h)
	} else {
		debugf("move-size-end dispatch h=%x session=%p sessionHWND=%x mode=%d stateful=%t toStrip=%t", h, g, g.h, g.state.mode, g.state.isStateful(), g.toStrip)
	}
	if g == nil || !g.state.isStateful() {
		a.windowMovedOrdinary(h)
		return
	}
	a.windowMovedStateful(h)
}

func (a *App) windowMovedOrdinary(h winapi.HWND) {
	g := a.drag
	moved := g != nil && g.h == h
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
		debugf("move-size-end %x ignored: excluded", h)
		return
	}
	// A strip drop not already handed off during the drag is converted here,
	// after EVENT_SYSTEM_MOVESIZEEND has ended the native modal move loop.
	if d := a.stripUnder(winapi.Cursor()); moved && d != nil {
		key := a.groupKey(w)
		origin := winapi.FrameBounds(h)
		if d == g.home && slices.Contains(a.heading(d), key) {
			// A resize that ends over the strip is not a drag into it.
			if r := winapi.WindowRect(h); r.W() == g.from.W() && r.H() == g.from.H() {
				a.sendDraggedToStrip(d, w, slices.DeleteFunc(a.heading(d), func(app string) bool { return app == key }), g.from, origin, false)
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
			a.sendDraggedToStrip(d, w, slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key }), home, origin, false)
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

// preserveStatefulRestorePlacement carries the original normal rectangle
// across native maximize/snap transitions in either direction. Windows can
// replace rcNormalPosition with the transient restored drag rectangle while
// its modal move loop changes the visible window state.
func (a *App) preserveStatefulRestorePlacement(g *drag) {
	if g == nil || !g.state.isMaximizedOrSnapped() || !g.state.PlacementValid ||
		!winapi.IsWindow(g.h) {
		return
	}
	target := a.displayByHandle(winapi.MonitorFromRect(winapi.FrameBounds(g.h)))
	placement := g.state.placementFor(g.h, target)
	live, liveOK := winapi.CaptureWindowPlacement(g.h)
	switch {
	case winapi.IsZoomed(g.h):
		debugf("stateful-restore-placement-preserve begin h=%x fromMode=%d final=max savedNormal=%v livePlacement=%t/%#x/%d/%v",
			g.h, g.state.mode, placement.NormalPosition, liveOK, live.Flags, live.ShowCmd, live.NormalPosition)
		if !winapi.ShowMaximizedPlacementNoActivate(g.h, placement) {
			traceWindowState("stateful-restore-placement-preserve-failed", g.h, &g.state)
			debugf("stateful-restore-placement-preserve failed h=%x final=max wantNormal=%v", g.h, placement.NormalPosition)
			return
		}
	case winapi.IsSnapped(g.h):
		snapRect := winapi.WindowRect(g.h)
		if snapRect.Empty() {
			return
		}
		debugf("stateful-restore-placement-preserve begin h=%x fromMode=%d final=snap rect=%v savedNormal=%v livePlacement=%t/%#x/%d/%v",
			g.h, g.state.mode, snapRect, placement.NormalPosition, liveOK, live.Flags, live.ShowCmd, live.NormalPosition)
		if !winapi.ShowSnappedPlacementNoActivate(g.h, placement, snapRect) {
			traceWindowState("stateful-restore-placement-preserve-failed", g.h, &g.state)
			debugf("stateful-restore-placement-preserve failed h=%x final=snap rect=%v wantNormal=%v", g.h, snapRect, placement.NormalPosition)
			return
		}
	default:
		return
	}
	traceWindowState("stateful-restore-placement-preserved", g.h, &g.state)
	debugf("stateful-restore-placement-preserve success h=%x fromMode=%d finalZoomed=%t finalSnapped=%t normal=%v",
		g.h, g.state.mode, winapi.IsZoomed(g.h), winapi.IsSnapped(g.h), placement.NormalPosition)
}

func (a *App) windowMovedStateful(h winapi.HWND) {
	g := a.drag
	moved := g != nil && g.h == h
	if moved {
		traceWindowState("move-size-end", h, &g.state)
		defer traceWindowState("move-size-end-final", h, &g.state)
	}
	if moved && g.restartPending {
		// The first native move loop ends before the replacement fullscreen
		// caption loop posts its own MOVE-SIZE-START notification.
		return
	}
	if moved && g.toStrip {
		if g.dwell != nil { g.dwell.Stop() }
		if g.transitionsDisabled { winapi.SetTransitionsDisabled(h, false) }
		if g.state.isStateful() { a.media.setDragging(h, false) }
		a.drag = nil
		return
	}
	if moved {
		// Where it was let go. dragOver may already have started the common
		// strip handoff or restarted the native gesture.
		a.dragOver()
		if g.toStrip || g.restartPending { return }
	}
	if moved {
		a.preserveStatefulRestorePlacement(g)
	}
	if g != nil && g.dwell != nil { g.dwell.Stop() }
	if g != nil && g.transitionsDisabled { winapi.SetTransitionsDisabled(g.h, false) }
	if g != nil && g.state.isStateful() { a.media.setDragging(g.h, false) }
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
		debugf("move-size-end %x ignored: excluded", h)
		return
	}
	// A strip drop not already handed off during the drag is converted here,
	// after EVENT_SYSTEM_MOVESIZEEND has ended the native modal move loop.
	if d := a.stripUnder(winapi.Cursor()); moved && d != nil {
		key := a.groupKey(w)
		origin := winapi.FrameBounds(h)
		if d == g.home && slices.Contains(a.heading(d), key) {
			// A resize that ends over the strip is not a drag into it.
			home := g.from
			if g.state.isStateful() { home = g.state.homeRect() }
			if r := winapi.WindowRect(h); r.W() == home.W() && r.H() == home.H() {
				a.sendStatefulDraggedToStrip(d, w, slices.DeleteFunc(a.heading(d), func(app string) bool { return app == key }), home, origin, false, g)
				return
			}
		}
		if d != g.home && a.settings.HideInactive {
			stage := g.stage
			if d != g.over {
				stage = a.heading(d)
			}
			g.originStage = slices.Clone(a.heading(g.home))
			a.leave(g.home, w)
			var home winapi.Rect
			if g.state.isStateful() {
				home = winapi.FitInto(g.state.homeRect(), d.mon.Handle)
			} else {
				fit := winapi.FitInto(w.Frame, d.mon.Handle)
				x, y := w.Rect.Left+fit.Left-w.Frame.Left, w.Rect.Top+fit.Top-w.Frame.Top
				home = winapi.Rect{Left:x,Top:y,Right:x+w.Rect.W(),Bottom:y+w.Rect.H()}
			}
			a.sendStatefulDraggedToStrip(d, w, slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key }), home, origin, false, g)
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

// beginDraggedStripDrop starts the same strip-card flight used at the end
// of a drag, without changing the native drag gesture. The real HWND remains
// under the pointer until the flight has presented its first covering frame.
func (a *App) beginDraggedStripDrop(g *drag, d *display) bool {
	if g == nil || !g.state.isStateful() {
		return a.beginOrdinaryDraggedStripDrop(g, d)
	}
	return a.beginStatefulDraggedStripDrop(g, d)
}

func (a *App) beginOrdinaryDraggedStripDrop(g *drag, d *display) bool {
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
		if r := winapi.WindowRect(g.h); r.W() != g.from.W() || r.H() != g.from.H() {
			return false
		}
		home = g.from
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
	a.sendDraggedToStrip(d, w, stage, home, origin, true)
	return true
}

func (a *App) beginStatefulDraggedStripDrop(g *drag, d *display) bool {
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
		if !slices.Contains(a.heading(d), key) { return false }
		if !g.state.isStateful() {
			if r := winapi.WindowRect(g.h); r.W() != g.from.W() || r.H() != g.from.H() { return false }
		}
		home = g.from
		if g.state.isStateful() { home = g.state.homeRect() }
		stage = slices.DeleteFunc(a.heading(d), func(app string) bool { return app == key })
	} else {
		if !a.settings.HideInactive {
			return false
		}
		stage = g.stage
		if d != g.over { stage = a.heading(d) }
		g.originStage = slices.Clone(a.heading(g.home))
		a.leave(g.home, w)
		if g.state.isStateful() {
			home = winapi.FitInto(g.state.homeRect(), d.mon.Handle)
		} else {
			fit := winapi.FitInto(w.Frame, d.mon.Handle)
			x, y := w.Rect.Left+fit.Left-w.Frame.Left, w.Rect.Top+fit.Top-w.Frame.Top
			home = winapi.Rect{Left:x,Top:y,Right:x+w.Rect.W(),Bottom:y+w.Rect.H()}
		}
		stage = slices.DeleteFunc(slices.Clone(stage), func(app string) bool { return app == key })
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
	a.sendStatefulDraggedToStrip(d, w, stage, home, origin, true, g)
	return true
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

// sendDraggedToStrip prepares a card handoff. For an ordinary release the
// native move loop has already ended; for an in-drag handoff it is cancelled
// only after the flight layer has drawn its first frame over the real window.
func (a *App) sendDraggedToStrip(d *display, w catalog.Window, next []string, home, origin winapi.Rect, cancelMove bool) {
	session := a.drag
	if session == nil {
		debugf("drag handoff dispatch h=%x session=nil route=ordinary cancelMove=%t", w.HWND, cancelMove)
	} else {
		debugf("drag handoff dispatch h=%x session=%p sessionHWND=%x mode=%d stateful=%t toStrip=%t cancelMove=%t", w.HWND, session, session.h, session.state.mode, session.state.isStateful(), session.toStrip, cancelMove)
	}
	if session == nil || !session.state.isStateful() {
		a.sendOrdinaryDraggedToStrip(d, w, next, home, origin, cancelMove)
		return
	}
	a.sendStatefulDraggedToStrip(d, w, next, home, origin, cancelMove, session)
}

func (a *App) sendOrdinaryDraggedToStrip(d *display, w catalog.Window, next []string, home, origin winapi.Rect, cancelMove bool) {
	debugf("%q prepared for direct strip-card handoff", w.Title)
	// The overlay must have a real, drawable frame before the native window
	// is hidden. In particular, Invalidate alone is only a paint request.
	handoff := func() {
			// The first flight frame now covers the live window. End an active
		// native move loop only after that frame exists, so Windows cannot
		// snap the HWND back before the overlay takes over.
		// Remember the live drag rectangle before cancelling the native
		// move loop. WM_CANCELMODE can restore the rectangle from the start
		// of the drag; put the HWND straight back under the full-screen
		// flight layer so that this rollback is never presented.
		liveWindow := winapi.WindowRect(w.HWND)
		liveFrame := winapi.FrameBounds(w.HWND)
		if cancelMove && !winapi.CancelMoveSize(w.HWND) {
			debugf("drag into card: could not end native move loop for %v; leaving HWND untouched", w.HWND)
			return
		}
		if cancelMove && !liveWindow.Empty() {
			if now := winapi.WindowRect(w.HWND); now != liveWindow {
				winapi.SetWindowPos(w.HWND, 0, liveWindow.Left, liveWindow.Top, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			}
		}
		// DWM thumbnails can contain an unpainted client region when the
		// source HWND was dragged partly beyond the monitor. While the
		// full-display flight layer hides it, bring the complete frame back
		// inside the destination monitor once so DWM composes the whole
		// surface. The parked home remains the original drop position.
		if cancelMove && !liveFrame.Empty() && d != nil {
			fit := winapi.FitInto(liveFrame, d.mon.Handle)
			dx, dy := fit.Left-liveFrame.Left, fit.Top-liveFrame.Top
			if dx != 0 || dy != 0 {
				winapi.SetWindowPos(w.HWND, 0, liveWindow.Left+dx, liveWindow.Top+dy, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				winapi.DwmFlush()
				if d.strip != nil {
					// Force the next card frame to register fresh thumbnails
					// against the fully composed source surface.
					d.strip.dropCardThumbnails(a.groupKey(w))
				}
			}
		}
		// The flight layer already covers the real HWND, so park it through
		// the same path as switch.go's handover.takeOff. In particular, do not
		// hide/show the HWND or use the synchronous drag-only mover here;
		// toggling visibility and forcing an immediate move can discard the
		// DWM-composed client surface, leaving live thumbnails with only a
		// blank client area.
		parked := false
		if a.settings.HideInactive {
			parked = a.parkWindow(w.HWND, false)
			if parked {
				// The drop's intended home may differ from the live rectangle
				// sampled after the native move loop. Keep the normal parking
				// spot, but make the restore position match the card handoff.
				a.park.Rehome(w.HWND, home)
			}
		}
		if !parked {
			// With hiding disabled, or if parking fails, leave the real window
			// visible at its intended home. The native move loop has ended, so
			// no special hide/cancel/show sequence is needed.
			winapi.SetWindowPos(w.HWND, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			if a.settings.HideInactive {
				debugf("drag into card: could not park real window %v; restored it at its home", w.HWND)
			}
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

	startFlight := func() bool {
		return a.flights != nil && a.flights.dragIntoCard(d, w, from, handoff)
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
		}
		a.redraw()
	})
}


func (a *App) sendStatefulDraggedToStrip(d *display, w catalog.Window, next []string, home, origin winapi.Rect, cancelMove bool, session *drag) {
	traceID := fmt.Sprintf("%x-%x", w.HWND, time.Now().UnixNano())
	trace := func(event string) {
		visualTracef(traceID, "handoff phase=%s", event)
		visualTraceWindow(a, traceID, event, w.HWND)
		if a.flights != nil {
			for _, layer := range a.flights.layers {
				if layer.landing != nil && layer.landing.hwnd == w.HWND {
					visualTraceLayer(traceID, event, layer, w.HWND, pose{}, 0)
				}
			}
		}
	}
	trace("trigger")
	if session != nil { traceWindowState("shrink-trigger-state", w.HWND, &session.state) }
	debugf("%q prepared for direct strip-card handoff", w.Title)
	// The overlay must have a real, drawable frame before the native window
	// is hidden. In particular, Invalidate alone is only a paint request.
	// TEMPORARILY DISABLED FOR TESTING: failed-handoff rollback is
	// intentionally disabled. Failure paths below now stop without recovery.
	// The drag session is independent from the parked card's restore record;
	// once the handoff reaches its terminal stage, release every per-drag
	// resource so the next gesture starts from a clean snapshot.
	cleanupSession := func(reason string) {
		if session == nil {
			return
		}
		if session.dwell != nil {
			session.dwell.Stop()
			session.dwell = nil
		}
		if session.transitionsDisabled {
			winapi.SetTransitionsDisabled(session.h, false)
			session.transitionsDisabled = false
		}
		a.media.setDragging(session.h, false)
		if a.drag == session {
			a.drag = nil
		}
		trace(fmt.Sprintf("drag-session-cleanup reason=%s", reason))
		session.h = 0
		session.from = winapi.Rect{}
		session.state = windowDragState{}
		session.at, session.over, session.home = nil, nil, nil
		session.since = time.Time{}
		session.stage, session.originStage = nil, nil
		session.traceState = ""
		session.toStrip, session.captureAtDragStart, session.dragStartCaptureOK = false, false, false
		session.restartPending = false
	}
	// DWM cloak is a short-lived composition guard around native move-loop
	// cancellation. CancelMoveSize can restore a maximized/snapped HWND to a
	// different native frame than the drag image currently covers. Cloaking
	// prevents that restored frame from leaking through the transparent
	// portions of the full-display flight layer; it does not hide/show the
	// HWND or replace its redirection surface.
	cloakActive := false
	releaseCloak := func() {
		if !cloakActive {
			return
		}
		if winapi.SetCloaked(w.HWND, false) {
			trace("dwm-uncloak-after-park success=true")
		} else {
			trace("dwm-uncloak-after-park success=false")
		}
		cloakActive = false
	}
	finishHandoff := func(refreshThumbnails bool) {
		defer cleanupSession("handoff-finished")
		defer releaseCloak()
		trace(fmt.Sprintf("finish-handoff-begin refreshThumbnails=%t stripAvailable=%t hideInactive=%t", refreshThumbnails, d.strip != nil, a.settings.HideInactive))
		if refreshThumbnails && d.strip != nil {
			trace("thumbnail-refresh-begin")
			// DWM has composed the fitted source frame. Re-register against
			// that complete surface before the real HWND is parked.
			d.strip.dropCardThumbnails(a.groupKey(w))
		}
		// The flight layer already covers the real HWND. For this stateful
		// native-drag handoff, parking must complete synchronously: the
		// asynchronous SWP_ASYNCWINDOWPOS path can return while a restored
		// maximized/snapped HWND is still visible on the desktop, allowing a
		// compositor frame to expose it before the queued off-screen move.
		// ParkImmediate keeps the parking service's NOREDRAW semantics; it
		// does not hide/show the HWND or replace its DWM redirection surface.
		trace("park-begin")
		parked := false
		if a.settings.HideInactive {
			trace("park-requested")
			traceWindowState("shrink-before-park", w.HWND, &session.state)
			parked = a.parkWindow(w.HWND, true)
			traceWindowState("shrink-after-park", w.HWND, &session.state)
			if parked {
				a.park.Rehome(w.HWND, home)
				if session != nil {
					a.rememberDragRestore(w.HWND, session.state, home, d)
					trace("drag-restore-state-remembered")
				}
			}
		}
		trace(fmt.Sprintf("park-end success=%t", parked))
		if !parked {
			// With hiding disabled, keep the real HWND at home and let the
			// card represent it. If hiding was requested but parking failed,
			// abort the overlay flight instead of claiming a successful handoff.
			winapi.SetWindowPos(w.HWND, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
			trace("park-not-completed; place-window-at-home")
			if session != nil {
				a.restoreDragStateNow(w.HWND, session.state, home, d)
				trace("drag-state-restored-at-home")
			}
			if a.settings.HideInactive {
				trace("handoff-abort reason=parking-failed rollback=disabled")
				// TEMPORARILY DISABLED: rollback after parking failure.
				return
			}
		}
	}
	handoff := func() {
		// The first flight frame now covers the live window. End an active
		// native move loop only after that frame exists, so Windows cannot
		// snap the HWND back before the overlay takes over.
		// Remember the live drag rectangle before cancelling the native
		// move loop. WM_CANCELMODE can restore the rectangle from the start
		// of the drag; put the HWND straight back under the full-screen
		// flight layer so that this rollback is never presented.
		liveWindow := winapi.WindowRect(w.HWND)
		liveFrame := winapi.FrameBounds(w.HWND)
		trace(fmt.Sprintf("first-overlay-frame handoff live=%v frame=%v cancelMove=%t", liveWindow, liveFrame, cancelMove))
		if cancelMove {
			// The overlay is already presenting the captured drag frame. Cloak
			// the real HWND and flush that composition before ending the native
			// move loop, whose cancellation may restore a maximized/snapped
			// frame outside the animated image's current bounds.
			if session != nil && session.state.isStateful() {
				trace("dwm-cloak-before-cancel-begin")
				cloakActive = winapi.SetCloaked(w.HWND, true)
				trace(fmt.Sprintf("dwm-cloak-before-cancel success=%t", cloakActive))
				if cloakActive {
					winapi.DwmFlush()
					trace("dwm-cloak-composed")
				}
			}
			traceWindowState("shrink-before-cancel-move", w.HWND, &session.state)
			trace("cancel-native-move-begin")
			if !winapi.CancelMoveSize(w.HWND) {
				trace("handoff-abort reason=cancel-native-move-failed rollback=disabled")
				traceWindowState("strip-handoff-cancel-failed", w.HWND, &session.state)
				releaseCloak()
				// TEMPORARILY DISABLED: rollback after native move-loop cancellation failure.
				return
			}
			traceWindowState("shrink-after-cancel-move", w.HWND, &session.state)
			trace("cancel-native-move-end success=true")
		}
		// CancelMoveSize can restore the native maximized/snapped/fullscreen
		// frame. The pre-cancel live rectangle is only the temporary caption
		// drag geometry; applying it afterward moves the restored native frame
		// and can push a maximized window outside the work area.
		if cancelMove && session != nil && session.state.isStateful() {
			trace(fmt.Sprintf("position-correction-skipped reason=native-state-restored mode=%d", session.state.mode))
		} else if cancelMove && !liveWindow.Empty() {
			if now := winapi.WindowRect(w.HWND); now != liveWindow {
				trace(fmt.Sprintf("cancel-position-correction before=%v target=%v", now, liveWindow))
				winapi.SetWindowPos(w.HWND, 0, liveWindow.Left, liveWindow.Top, 0, 0, winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				trace(fmt.Sprintf("cancel-position-correction-after actual=%v", winapi.WindowRect(w.HWND)))
			}
		}
		// Stateful windows keep the native frame restored by Windows; only
		// a normal drag may fit its temporary live frame into the display.
		if cancelMove && (session == nil || !session.state.isStateful()) && !liveFrame.Empty() && d != nil {
			fit := winapi.FitInto(liveFrame, d.mon.Handle)
			dx, dy := fit.Left-liveFrame.Left, fit.Top-liveFrame.Top
			if dx != 0 || dy != 0 {
				trace(fmt.Sprintf("fit-position-correction delta=%d,%d before=%v", dx, dy, winapi.WindowRect(w.HWND)))
				winapi.SetWindowPos(w.HWND, 0, liveWindow.Left+dx, liveWindow.Top+dy, 0, 0,
					winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
				trace(fmt.Sprintf("fit-position-correction-after actual=%v", winapi.WindowRect(w.HWND)))
				// DwmFlush can wait for a compositor frame. The flight layer
				// already covers the source HWND, so wait off the UI thread and
				// resume parking on the main thread when composition is ready.
				started := time.Now()
				trace("dwm-flush-wait-begin")
				go func() {
					winapi.DwmFlush()
					elapsed := time.Since(started)
					post(func() {
						trace(fmt.Sprintf("dwm-flush-complete elapsed=%v", elapsed))
						trace("async-finish-handoff-dispatched")
						finishHandoff(true)
					})
				}()
				return
			}
		}
		trace("fit-check-skipped-or-no-adjustment; finish-immediately")
		finishHandoff(false)
	}
	// Switch the model first so refresh lays out the destination card. The
	// window's last stage still is already available in the common case; use
	// it immediately rather than waiting for a fresh capture before showing
	// the handoff animation.
	from := poseOf(origin)
	targetStageBefore := slices.Clone(a.heading(d))
	trace(fmt.Sprintf("stage-switch-context previous=%v next=%v", targetStageBefore, next))
	// TEMPORARILY DISABLED FOR TESTING: the rollback closure previously
	// restored the stage model, cancelled the flight, reset card layers and
	// refreshed the UI after a failed handoff. Keep it disabled for now.
	trace("model-switch-begin")
	d.model.Switch(next, time.Now())
	trace("model-switch-end")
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
	trace("real-card-suppressed")
	a.windows = a.cat.Windows()
	a.refresh()

	startFlight := func(captured bool) {
		trace(fmt.Sprintf("capture-complete success=%t", captured))
		if !captured || a.flights == nil || !a.flights.dragIntoCardTraced(d, w, from, traceID, handoff) {
			// TEMPORARILY DISABLED: no recovery after capture/flight preparation failure.
			cleanupSession("flight-preparation-failed")
			return
		}
		trace("flight-started; redraw")
		a.redraw()
	}
	if session != nil && session.captureAtDragStart {
		trace(fmt.Sprintf("capture-reused-from-drag-start success=%t", session.dragStartCaptureOK))
		startFlight(session.dragStartCaptureOK)
	} else {
		// Stateful sessions normally capture at drag start. If a session
		// reaches this branch without that capture, reuse only the HWND-level
		// still; never fall back to a desktop-region screenshot that can
		// contain unrelated floating UI.
		trace("capture-drag-start-missing; fallback=window-still")
		captured := a.media.still(w.HWND) != nil
		trace(fmt.Sprintf("capture-window-still-result success=%t", captured))
		startFlight(captured)
	}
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
