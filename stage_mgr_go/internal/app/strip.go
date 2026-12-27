package app

import (
	"math"
	"sort"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	edgeWidth     = 2  // pixels at a display's edge that reveal a floating strip
	edgeDeadZone = 80 // DIPs at the top and bottom of a display where edge reveal is disabled
	autoHide  = 700 * time.Millisecond
)

// strip is the window of one display's strip: transparent, above other
// windows, never activated, and letting clicks through wherever no card is.
// MyGo draws it; its place on the screen is set in physical pixels here.
type strip struct {
	a    *App
	d    *display
	win  *mygo.Window
	hwnd winapi.HWND
	thumbWin *mygo.Window // transparent icon overlay above the strip and its DWM thumbnails
	thumbHWND winapi.HWND
	iconOverlays []cardIconOverlay
	visibleIconOverlayCards map[string]bool // reused membership set for per-frame overlay cleanup
	iconOverlayPresented map[string]bool // cards whose first icon frame reached the sibling HWND
	iconOverlayPending map[string]bool // cards waiting for that first frame before DWM is shown
	bar  winapi.AppBar

	rect    winapi.Rect // where the window is
	placed  bool        // the side rect is on: true on the right
	scale   float64     // the display's scale factor
	visible bool        // the window shows
	shown   bool        // the strip is in (a floating strip slides out)
	// away reports that a floating strip has slid all the way out and
	// stopped, as its last frame drew it: only then does its window hide.
	away bool
	// revealFromHidden primes the first frame after a native Hide/Show cycle.
	// MyGo starts a new animation at its first target, so that frame must
	// explicitly establish the off-screen position before AnimateTo runs.
	revealFromHidden bool
	// lastPointer and lastPointerAt estimate approach speed at the display edge.
	lastPointer winapi.Point
	lastPointerAt time.Time
	revealFast bool // use a shorter slide-in after a fast pointer approach

	clickThrough bool
	lastInside   time.Time
	holdUntil    time.Time
	dragging     bool // a card is dragged
	dragThumbRaised bool // DWM host temporarily raised while dragging a flat card
	holding      bool // the button went down on a card and is still down
	fullScreen     bool // a full-screen app is on the display
	gameCheckPID uint32
	gameCheckResult bool
	gameEngineCheckedAt time.Time
	gameFullscreenTimer *time.Timer // coalesce bursts of foreground/geometry events
	gameForeground winapi.HWND // foreground window used for the current classification
	gameCandidate winapi.HWND // fullscreen owner window, when a same-process popup is foreground
	gamePID uint32 // process identity used for the current classification
	gameMonitor string // display identity used for the current classification
	gameSuppressed bool // native strip and Fixed-mode AppBar are suspended for a detected game
	gameSuppressPending bool // finish the strip's slide-out before hiding its native windows
	pointerOnStrip bool // the pointer is over the visible strip band
	slideOutLocked bool // ignore pointer reveal requests until the slide-out finishes
	pointerOnExposedStrip bool // the pointer is over an uncovered part of the visible strip
	edgeRaise bool // the screen edge explicitly revealed a partly covered sidebar
	edgeReveal bool // the strip was explicitly revealed from the screen edge while covered
	edgeRevealZOrder bool // temporary covered-strip lock, released after its slide-out finishes
	overviewClosing bool // keep the strip below stage windows throughout overview's closing animation
	overviewLowered bool // keep it below the stage after overview closes, until the user reveals it
	switching      bool // a stage transition is in progress
	zOrderKnown    bool
	zOrderTopmost  bool
	lastBar      time.Time
	lastTaskbarCheck time.Time
	lastCardThumbnailPrune time.Time // throttle dead-HWND checks for hidden card thumbnail registrations // throttle fallback checks for taskbar geometry changes
	taskbarLayoutTimer *time.Timer // debounce repeated taskbar location notifications
	taskbarMoveTimer *time.Timer
	taskbarMovePending bool // taskbar repositioning waits until stage flights finish
	taskbarMoveFrom winapi.Rect
	taskbarMoveTo winapi.Rect
	taskbarMoveStarted time.Time
	unhookTaskbar func()
	unhookGameEvents func()
	wasInside    bool
	coverageKnown bool // whether the previous poll measured full coverage
	wasFullyCovered bool // the sidebar was fully covered on the previous poll
	fullyCoveredAt time.Time
	fullyCoveredCache bool
	edgeSince    time.Time // when the pointer came to the strip's edge
	hits         []ui.Rect // the cards, in DIPs of the window, as last drawn
	hitKeys      []string  // card keys in the same order as the last rendered hit rectangles
	externalDragSource winapi.HWND
	externalDragButtonDown bool
	externalDragEligible bool
	externalDragStart winapi.Point
	externalDragLastPointer winapi.Point
	externalDragHoverKey string
	externalDragHoverSince time.Time
	externalDragHoverTriggered bool
	// drawOrder is reused while it is rebuilt from the cards' rendered bounds each frame.
	drawOrder []int
	footerHit    ui.Rect   // the band the overview's button shows in, likewise
	lineupHit    ui.Rect   // the list of the stage's windows, likewise
	// previous is the first app of the set the stage last left, whose
	// card is marked, as the view last found it; "" for none.
	previous string
	// line is the list of the windows on the stage (lineup.go).
	line lineup
	// near is how far the overview's panel shows as the pointer comes
	// near it, 0 to 1. The poll measures it everywhere on the display,
	// where the strip lets the pointer through and so hears nothing of it.
	near float32
	viewOffsetX float32 // current horizontal slide of the strip's root, in DIPs
	pointerX, pointerY float32 // cursor position sampled once for this view frame, in strip-local DIPs
	pointerCardKey string // card under the pointer in the previous frame's actual hit bounds
	pointerValid bool
	// joined is whether the corner button below the strip joins its
	// panel into one button (corner.go), and footHover and footPress
	// whether the pointer is over the panel and its button down on it,
	// as the view last found them: the corner lights up with it.
	joined               bool
	footHover, footPress bool
	// glass is the panel's frosted backdrop (glass.go), and frosted
	// whether it was taken for the panel's showing now: a new one is
	// taken each time the panel comes in from out of sight.
	glass   glass
	frosted bool
	// frames measures the strip's frames while its cards move, in debug
	// runs.
	frames frameStats
}

var (
	appBarMessage uint32
	// taskbarCreated is broadcast to top-level windows when Explorer
	// starts again: the shell it brings knows no app bars, so a fixed
	// strip's band would be gone and maximized windows would cover it.
	taskbarCreated uint32
)

func newStrip(a *App, d *display) *strip {
	s := &strip{a: a, d: d}
	s.win = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray:    a.tray,
		Hidden:  true,
		Width:   int(a.settings.Width),
		Height:  400,
		Content: ui.View(s.view),
	})
	s.hwnd = winapi.HWND(s.win.NativeHandle())
	// DWM composes thumbnails above their destination HWND. Host card
	// thumbnails in a second transparent window, immediately below the strip,
	// so the strip's own UI remains visible and interactive above them.
	s.thumbWin = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: a.tray, Hidden: true, Width: int(a.settings.Width), Height: 400,
		Content: ui.View(s.thumbView),
	})
	s.thumbHWND = winapi.HWND(s.thumbWin.NativeHandle())
	winapi.SetLayered(s.thumbHWND)
	winapi.SetExStyleBits(s.thumbHWND, winapi.WsExTransparent, 0)
	winapi.SetTransitionsDisabled(s.thumbHWND, true)
	s.win.OnClose(func(e *mygo.CloseEvent) {
		// Escape closes flyouts; the strip stays.
		if !a.quitting {
			e.PreventDefault()
		}
	})
	// Layered from the start, so that letting clicks through later only
	// takes WS_EX_TRANSPARENT; the strip slides itself, without DWM's fades.
	winapi.SetLayered(s.hwnd)
	winapi.SetTransitionsDisabled(s.hwnd, true)
	if appBarMessage == 0 {
		appBarMessage = winapi.RegisterWindowMessage("Stage Manager.AppBar")
		taskbarCreated = winapi.RegisterWindowMessage("TaskbarCreated")
	}
	s.bar = winapi.AppBar{Wnd: s.hwnd, Callback: appBarMessage}
	winapi.Subclass(s.hwnd, s.message)
	if a.settings.Mode == settings.Floating {
		// WinEvent notifications arrive on the thread that installs the hook.
		// newStrip runs on MyGo's main thread, so defer layout back onto that
		// thread and ignore events after this strip has been closed.
		s.unhookTaskbar = winapi.HookTaskbarLocationChanges(func() {
			// Capture the pointer and foreground at the instant Explorer reports
			// a taskbar move; the deferred layout may run after its animation.
			var observedAt time.Time
			var cur winapi.Point
			var fg winapi.HWND
			if debugOn {
				observedAt = time.Now()
				cur, fg = winapi.Cursor(), winapi.Foreground()
			}
			post(func() {
				if s.a.quitting || s.d.strip != s {
					return
				}
				// Explorer can emit a burst of location changes while the
				// taskbar is animating. Wait for notifications to settle
				// before measuring and moving the floating strip.
				if s.taskbarLayoutTimer != nil {
					s.taskbarLayoutTimer.Stop()
				}
				s.taskbarLayoutTimer = after(180*time.Millisecond, func() {
					s.taskbarLayoutTimer = nil
					if s.a.quitting || s.d.strip != s {
						return
					}
					taskbarTop, ok := winapi.BottomTaskbarTop(winapi.MonitorInfo(s.d.mon.Handle))
					if debugOn {
						debugf("taskbar location settled strip=%s observed=%s cursor={%d,%d} foreground=%x top=%d found=%v stripRect=%+v shown=%v visible=%v switching=%v edgeReveal=%v edgeRaise=%v topmost=%v",
						s.d.mon.Device, observedAt.Format("15:04:05.000000"), cur.X, cur.Y, fg,
						taskbarTop, ok, s.rect, s.shown, s.visible, s.switching, s.edgeReveal, s.edgeRaise, s.zOrderTopmost)
					}
					if ok && s.rect.Bottom != taskbarTop {
						s.animateTaskbarPosition()
					}
				})
			})
		})
	}
	s.unhookGameEvents = winapi.HookGameWindowEvents(func(event uint32, _ winapi.HWND) {
		// WinEvent hooks run on MyGo's message thread. Keep the native callback
		// short, then schedule classification on the UI thread. Geometry events
		// use a bounded throttle so continuous movement cannot starve updates.
		post(func() {
			if !s.a.quitting && s.d.strip == s {
				s.scheduleGameFullscreenUpdate(event)
			}
		})
	})
	s.shown = a.settings.Mode == settings.Fixed
	// Cover a game that was already foreground when Stage Manager started.
	post(func() {
		if !s.a.quitting && s.d.strip == s {
			s.updateGameFullscreen()
		}
	})
	return s
}

// right reports whether the strip keeps to its display's right edge.
func (s *strip) right() bool { return s.a.right(s.d) }

// place puts the window where the mode and the side want it: in a band of
// the work area it reserves, or over that edge of the work area.
func (s *strip) place() {
	// Layout/settings changes must not resurrect a strip while a fullscreen
	// game owns this display. The normal placement path resumes on exit.
	if s.gameSuppressed {
		if s.bar.Registered() {
			s.bar.Remove()
		}
		s.shown = false
		s.visible = false
		s.win.Hide()
		s.thumbWin.Hide()
		return
	}
	if s.gameSuppressPending {
		// The current slide-out owns the native window until its final frame.
		return
	}
	right := s.right()
	if s.bar.Registered() && right != s.placed {
		// The band on the other edge goes back first, so that the shell
		// does not keep both out of the work area.
		s.bar.Remove()
	}
	mon := winapi.MonitorInfo(s.d.mon.Handle)
	s.scale = mon.Scale()
	width := int32(math.Round(s.a.settings.Width * s.scale))
	var r winapi.Rect
	if s.a.settings.Mode == settings.Fixed {
		s.lastBar = time.Now()
		r = s.bar.Reserve(mon.Monitor, width, right)
		s.shown = true
	} else {
		if s.bar.Registered() {
			s.bar.Remove()
			mon = winapi.MonitorInfo(s.d.mon.Handle)
		}
		r = winapi.Rect{Left: mon.Work.Left, Top: mon.Work.Top, Right: mon.Work.Left + width, Bottom: mon.Work.Bottom}
		if right {
			r.Left, r.Right = mon.Work.Right-width, mon.Work.Right
		}
		// Keep the floating strip aligned with the taskbar's actual top edge.
		if taskbarTop, ok := winapi.BottomTaskbarTop(mon); ok {
			r.Bottom = taskbarTop
		}
	}
	s.rect, s.placed = r, right
	if debugOn {
		debugf("strip %s placed %+v scale=%.2f shown=%v", s.d.mon.Device, r, s.scale, s.shown)
	}
	if s.shown && !s.visible {
		s.win.ShowInactive()
		s.thumbWin.ShowInactive()
		s.visible = true
	}
	s.applyBounds()
}

// animateTaskbarPosition moves a floating strip to the taskbar's settled
// edge without snapping its native window to the new rectangle.
const taskbarMoveDuration = 500 * time.Millisecond

// taskbarMoveEase is a cubic ease-in-out curve: it starts and ends gently,
// with the fastest movement around the middle of the transition.
func taskbarMoveEase(p float64) float64 {
	p = min(max(p, 0), 1)
	if p < 0.5 {
		return 4 * p * p * p
	}
	return 1 - math.Pow(-2*p+2, 3)/2
}

func (s *strip) animateTaskbarPosition() {
	if s.a.quitting || s.d.strip != s || s.a.settings.Mode != settings.Floating {
		return
	}
	if s.switching {
		s.taskbarMovePending = true
		return
	}
	s.taskbarMovePending = false
	mon := winapi.MonitorInfo(s.d.mon.Handle)
	width := int32(math.Round(s.a.settings.Width * mon.Scale()))
	to := winapi.Rect{Left: mon.Work.Left, Top: mon.Work.Top, Right: mon.Work.Left + width, Bottom: mon.Work.Bottom}
	if s.right() {
		to.Left, to.Right = mon.Work.Right-width, mon.Work.Right
	}
	if top, ok := winapi.BottomTaskbarTop(mon); ok {
		to.Bottom = top
	}
	// If another taskbar event arrives during a move, sample the current
	// interpolated rectangle first. Retargeting then remains position-
	// continuous instead of restarting from a stale starting rectangle.
	from := s.rect
	if s.taskbarMoveTimer != nil {
		p := float64(time.Since(s.taskbarMoveStarted)) / float64(taskbarMoveDuration)
		from = interpolateRect(s.taskbarMoveFrom, s.taskbarMoveTo, taskbarMoveEase(p))
		s.taskbarMoveTimer.Stop()
	}
	if from == to {
		s.rect = to
		s.applyBounds()
		s.taskbarMoveTimer = nil
		return
	}
	s.taskbarMoveFrom, s.taskbarMoveTo = from, to
	s.taskbarMoveStarted = time.Now()
	s.taskbarMoveTimer = after(16*time.Millisecond, s.taskbarMoveFrame)
}

func interpolateRect(a, b winapi.Rect, p float64) winapi.Rect {
	mix := func(x, y int32) int32 { return int32(math.Round(float64(x) + float64(y-x)*p)) }
	return winapi.Rect{
		Left: mix(a.Left, b.Left), Top: mix(a.Top, b.Top),
		Right: mix(a.Right, b.Right), Bottom: mix(a.Bottom, b.Bottom),
	}
}

func (s *strip) taskbarMoveFrame() {
	s.taskbarMoveTimer = nil
	if s.a.quitting || s.d.strip != s {
		return
	}
	p := float64(time.Since(s.taskbarMoveStarted)) / float64(taskbarMoveDuration)
	// Ease in and out to avoid abrupt starts/stops while preserving the
	// exact final taskbar-aligned rectangle.
	s.rect = interpolateRect(s.taskbarMoveFrom, s.taskbarMoveTo, taskbarMoveEase(p))
	s.applyBounds()
	if p < 1 {
		s.taskbarMoveTimer = after(16*time.Millisecond, s.taskbarMoveFrame)
	}
}

// applyBounds moves the strip and its icon overlay without changing either
// window's Z-order. In floating mode the strip is repositioned when the
// taskbar moves; promoting it on every such update also reorders the sibling
// overlay repeatedly, making DWM thumbnails cover and uncover the icons.
func (s *strip) applyBounds() {
	// Keep the 50 ms fully-covered cache alive during animated bounds
	// updates (notably taskbar repositioning). Invalidating it on every
	// animation frame would restore the original per-frame geometry scan.
	r := s.rect
	winapi.SetWindowPos(s.hwnd, winapi.HwndNoTopmost, r.Left, r.Top, r.W(), r.H(),
		winapi.SwpNoActivate|winapi.SwpNoZOrder)
	s.syncZOrder()
	s.positionThumbOverlay()
}

// positionThumbOverlay follows the strip's rectangle without touching the
// sibling window's Z-order. Geometry updates are independent of stacking.
func (s *strip) positionThumbOverlay() {
	if s.thumbHWND == 0 || s.hwnd == 0 {
		return
	}
	r := s.rect
	winapi.SetWindowPos(s.thumbHWND, winapi.HwndNoTopmost, r.Left, r.Top, r.W(), r.H(),
		winapi.SwpNoActivate|winapi.SwpNoZOrder)
}

// placeThumbOverlay restores the icon-only transparent window immediately
// above the strip, but is called only when the strip's Z-order actually
// changes or another window (such as the flight layer) is inserted.
func (s *strip) placeThumbOverlay() {
	if s.thumbHWND == 0 || s.hwnd == 0 {
		return
	}
	// During a window-to-card landing, keep the transparent icon sibling
	// immediately below the full-display flight layer. Pointer polling can
	// otherwise reinsert the sibling relative to the strip while the flight
	// HWND is independently being raised, briefly putting icons/cards over
	// the shrinking window image.
	if s.a != nil && s.a.flights != nil && s.d != nil {
		if l := s.a.flights.layers[s.d.mon.Device]; l != nil && l.landing != nil && l.hwnd != 0 {
			r := s.rect
			winapi.SetWindowPos(s.thumbHWND, l.hwnd, r.Left, r.Top, r.W(), r.H(), winapi.SwpNoActivate)
			return
		}
	}
	prev := winapi.PreviousWindow(s.hwnd)
	// Most frames already have the intended order. Avoid a native
	// SetWindowPos when the transparent icon surface is in place.
	if prev == s.thumbHWND {
		return
	}
	after := prev
	if after == 0 {
		after = winapi.HwndTop
	}
	r := s.rect
	winapi.SetWindowPos(s.thumbHWND, after, r.Left, r.Top, r.W(), r.H(), winapi.SwpNoActivate)
}

// zOrder keeps ordinary app windows above the sidebar. The sidebar rises
// above them only while the pointer is over its band; full-screen apps
// always stay above it.
// coveredAutoHideShouldLockZOrder starts a temporary z-order lock only
// when a fully covered, currently shown strip is actually beginning to hide.
// coveredAutoHideShouldKeepShown defers a fully covered strip's hide
// decision until stage flights finish, and keeps it open while hovered.
func coveredAutoHideShouldKeepShown(fullyCovered, switching, inStrip, wantShown bool) bool {
	return wantShown || fullyCovered && (switching || inStrip)
}

// coveredAutoHideApplies preserves the original main-branch policy:
// enabled means any overlap hides; disabled means only full coverage hides.
func coveredAutoHideApplies(hideWhenCovered, fullyCovered bool) bool {
	return hideWhenCovered || fullyCovered
}

func stripPointerInBand(visible, inOverview, contains, slideOutLocked bool) bool {
	return visible && !inOverview && !slideOutLocked && contains
}

// A fully covered strip with the setting disabled must begin sliding out
// as soon as the pointer leaves. The regular hold timer remains in effect
// for the enabled policy and for partially covered strips.
func coveredAutoHideShouldHonorHold(hideWhenCovered, fullyCovered bool) bool {
	return hideWhenCovered || !fullyCovered
}

// coveredAutoHideShouldLatchDuringFlight hands the z-order lock across
// the exact tick when stage flights finish and switching releases its lock.
func coveredAutoHideShouldLatchDuringFlight(autoHideCovered, fullyCovered, switching, shown, inStrip bool) bool {
	return autoHideCovered && fullyCovered && switching && shown && !inStrip
}

func coveredAutoHideShouldLockZOrder(autoHideCovered, fullyCovered, shown, wantShown bool) bool {
	return autoHideCovered && fullyCovered && shown && !wantShown
}

// coveredAutoHideShouldReleaseZOrder drops the fully-covered-only lock when
// the new stage is no longer fully covered, but preserves it during flights.
func coveredAutoHideShouldReleaseZOrder(locked, fullyCovered, switching bool) bool {
	return locked && !fullyCovered && !switching
}

// cardRestoreShouldLockZOrder is limited to the floating, fully-covered
// auto-hide case. Fixed strips do not run the floating slide-out lifecycle,
// and partially covered strips use the ordinary pointer/coverage policy.
func cardRestoreShouldLockZOrder(floating, hideWhenCovered, covered, fullyCovered bool) bool {
	// A fully covered strip uses the auto-hide branch even when the
	// setting is off; the setting additionally enables auto-hide for
	// partial coverage.
	return floating && covered && fullyCovered && coveredAutoHideApplies(hideWhenCovered, fullyCovered)
}

// cardRestoreZOrderLock may acquire a lock for a qualifying restore, but
// must not clear a lock already protecting an in-progress slide-out.
func cardRestoreZOrderLock(locked, floating, hideWhenCovered, covered, fullyCovered bool) bool {
	return locked || cardRestoreShouldLockZOrder(floating, hideWhenCovered, covered, fullyCovered)
}

func (s *strip) zOrder() winapi.HWND {
	// A window-to-card landing owns the topmost flight layer for its entire
	// lifetime. Keep the strip (and its icon sibling) in the ordinary band;
	// allowing pointer enter/leave to toggle the strip's topmost status here
	// makes the cards and the shrinking overlay exchange bands on successive
	// mouse polls, producing visible z-order flicker.
	if s.a != nil && s.a.flights != nil && s.d != nil {
		if l := s.a.flights.layers[s.d.mon.Device]; l != nil && l.landing != nil {
			return winapi.HwndBottom
		}
	}
	// Keep a manually selected fullscreen app from cutting off the sidebar's
	// slide-out: it stays above the app until the renderer settles at the edge.
	if s.gameSuppressPending && !s.away {
		return winapi.HwndTopmost
	}
	// During overview closing, the strip must stay below the stage windows
	// and their shrink animation, regardless of pointer or coverage changes.
	if s.overviewClosing || s.overviewLowered {
		return winapi.HwndBottom
	}
	// Keep the strip above the flight layer throughout a stage transition,
	// including in fixed mode. The normal mode-specific policy resumes when
	// the transition ends.
	if s.switching {
		return winapi.HwndTopmost
	}
	// A fully covered strip keeps this temporary topmost lock from its
	// edge reveal or auto-hide request until the slide-out's final frame.
	if s.edgeRevealZOrder && !s.away {
		return winapi.HwndTopmost
	}
	// With covered-sidebar auto-hide disabled, a partly covered strip stays
	// below the covering window until the pointer reaches an exposed part.
	// A fully covered strip instead follows the normal slide-out lifecycle.
	if s.d.covered && !s.a.settings.HideWhenCovered && !s.pointerOnExposedStrip && !s.edgeRaise && !s.edgeRevealZOrder {
		return winapi.HwndBottom
	}
	// A floating strip stays topmost for its entire visible lifetime. Its
	// z-order is independent of the pointer and of full-screen detection;
	// it drops below other windows only after the slide-out has finished.
	if s.a.settings.Mode == settings.Floating && s.visible && !s.away {
		return winapi.HwndTopmost
	}
	if s.pointerOnStrip && !s.fullScreen {
		return winapi.HwndTopmost
	}
	return winapi.HwndBottom
}

// syncZOrder applies a changed z-order without disturbing the strip's bounds.
// A floating strip remains topmost for as long as it is visible, and drops
// below other windows only after its slide-out's final frame has drawn.
func (s *strip) syncZOrder() {
	topmost := s.zOrder() == winapi.HwndTopmost
	// Avoid issuing SetWindowPos on every poll when the requested z-order
	// has not changed.
	if s.zOrderKnown && s.zOrderTopmost == topmost {
		return
	}
	s.zOrderKnown, s.zOrderTopmost = true, topmost
	cur := winapi.Cursor()
	if debugOn {
		debugf("strip %s z-order topmost=%v cursor={%d,%d} shown=%v visible=%v switching=%v edgeReveal=%v edgeRaise=%v away=%v covered=%v",
		s.d.mon.Device, topmost, cur.X, cur.Y, s.shown, s.visible, s.switching, s.edgeReveal, s.edgeRaise, s.away, s.d.covered)
	}
	z := winapi.HwndBottom
	if topmost {
		z = winapi.HwndTopmost
	}
	winapi.SetWindowPos(s.hwnd, z, 0, 0, 0, 0,
		winapi.SwpNoMove|winapi.SwpNoSize|winapi.SwpNoActivate)
	s.placeThumbOverlay()
}

// raiseAboveFlight keeps the strip above the transparent flight layer.
// The icon overlay is a separate sibling immediately above the strip; the
// flight layer belongs immediately below the strip, not between the two.
func (s *strip) raiseAboveFlight(flight winapi.HWND) {
	if flight == 0 || !winapi.IsWindow(flight) {
		return
	}
	winapi.SetWindowPos(flight, s.hwnd, 0, 0, 0, 0,
		winapi.SwpNoMove|winapi.SwpNoSize|winapi.SwpNoActivate)
	s.placeThumbOverlay()
}

// setOverviewClosing holds the strip below the overview's closing animation.
func (s *strip) setOverviewClosing(v bool) {
	if v {
		if s.overviewClosing {
			return
		}
		s.overviewClosing = true
	} else {
		if !s.overviewClosing && s.overviewLowered {
			return
		}
		s.overviewClosing = false
		// Once the closing/landing animation has finished, keep the sidebar
		// below stage windows until the user explicitly reveals it again.
		s.overviewLowered = true
	}
	// Force the native z-order update: a non-topmost sidebar may still be
	// above the stage in the ordinary window band.
	s.zOrderKnown = false
	s.syncZOrder()
}

func (s *strip) setSwitching(v bool) {
	if s.switching == v {
		return
	}
	if v && s.taskbarMoveTimer != nil {
		// Pause an already-running taskbar move when a stage flight starts.
		// Keep its interpolated position and finish the remaining move later.
		p := float64(time.Since(s.taskbarMoveStarted)) / float64(taskbarMoveDuration)
		s.rect = interpolateRect(s.taskbarMoveFrom, s.taskbarMoveTo, taskbarMoveEase(p))
		s.taskbarMoveTimer.Stop()
		s.taskbarMoveTimer = nil
		s.taskbarMovePending = true
		s.applyBounds()
	}
	s.switching = v
	s.syncZOrder()
}

// setPointerOnStrip changes z-order only when the pointer enters or leaves
// the visible band, without moving, resizing, or activating the strip.
func (s *strip) setPointerOnStrip(v bool) {
	if s.pointerOnStrip == v {
		return
	}
	s.pointerOnStrip = v
	s.syncZOrder()}

// keepVisibleForCardRestore preserves a hovered strip when a dragged// maximized window is restored after its card flight has finished. The
// maximized HWND can cover the whole card band as soon as it is unparked;
// latch the same reveal lifetime used by an explicit edge reveal so the
// pointer, rather than that transient coverage change, owns dismissal.
func (s *strip) keepVisibleForCardRestore() {
	cur := winapi.Cursor()
	if !s.visible || !s.shown || s.d.inOverview || !s.rect.Contains(cur) {
		return
	}
	s.lastInside = time.Now()
	s.edgeReveal = true
	// This latch is consumed by the floating fully-covered auto-hide
	// animation. Setting it for fixed or partly covered strips creates a
	// topmost lock with no matching slide-out completion to release it.
	s.edgeRevealZOrder = cardRestoreZOrderLock(
		s.edgeRevealZOrder, s.a.settings.Mode == settings.Floating, s.a.settings.HideWhenCovered,
		s.d.covered, s.fullyCovered(),
	)
	s.zOrderKnown = false
	s.syncZOrder()
}

// setPointerOnExposedStrip changes z-order when the pointer enters or leaves
// an uncovered part of the visible strip.
func (s *strip) setPointerOnExposedStrip(v bool) {
	if s.pointerOnExposedStrip == v {
		return
	}
	s.pointerOnExposedStrip = v
	s.syncZOrder()
}

func (s *strip) relayout() { s.place() }

// message handles the shell's app bar notices.
func (s *strip) message(msg uint32, wParam, lParam uintptr) (uintptr, bool) {
	const wmEndSession = 0x0016
	if msg == wmEndSession && wParam != 0 {
		// Signing out or shutting down: windows go back before the
		// session ends, as they would on quitting.
		s.a.shutdown()
		return 0, false
	}
	if msg == taskbarCreated && taskbarCreated != 0 {
		// Explorer restarted. The strip window is unowned, so it hears the
		// broadcast even while a floating strip is hidden.
		if debugOn {
			debugf("strip %s: Explorer restarted, reserving the band again", s.d.mon.Device)
		}
		s.bar.Forget()
		s.fullScreen = false
		post(func() {
			if !s.a.quitting && s.d.strip == s {
				s.place()
			}
		})
		return 0, false
	}
	if msg != appBarMessage || appBarMessage == 0 {
		return 0, false
	}
	switch wParam {
	case winapi.AbnPosChanged:
		// Only a real change of the taskbar or another bar needs a new
		// reservation; reserving on every notice makes the shell move the
		// taskbar around again.
		if s.a.settings.Mode == settings.Fixed && time.Since(s.lastBar) > 500*time.Millisecond {
			s.lastBar = time.Now()
			post(func() {
				if !s.a.quitting && s.d.strip == s {
					s.place()
				}
			})
		}
	case winapi.AbnFullScreenApp:
		// App bars step behind videos and games in full screen.
		s.fullScreen = lParam != 0
		post(s.applyBounds)
	}
	return 0, true
}

// poll follows the pointer: a floating strip comes out at its display's
// edge and goes once the pointer has left it, and clicks go through
// wherever no card is. While the overview shows the display's windows, the
// strip under it takes nothing.
// updateGameFullscreen reacts to native foreground/window events. It hides
// this display's strip only when the foreground window covers the monitor
// and its process is explicitly listed or exposes a known game-engine runtime.
const (
	gameFullscreenSettleDelay = 120 * time.Millisecond
	gameFullscreenGeometryCheckInterval = 40 * time.Millisecond
)

// gameFullscreenUpdateSchedule decides whether an event should start/reset
// the classifier timer. Location changes are throttled, not trailing-debounced:
// continuous window movement must not postpone fullscreen reclassification
// indefinitely. Other events retain the short settle debounce for transitions
// such as foreground changes and popup/overlay activation.
func gameFullscreenUpdateSchedule(event uint32, timerPending bool) (time.Duration, bool) {
	if event == winapi.EventObjectLocationChange {
		if timerPending {
			return 0, false
		}
		return gameFullscreenGeometryCheckInterval, true
	}
	return gameFullscreenSettleDelay, true
}

func (s *strip) scheduleGameFullscreenUpdate(event uint32) {
	delay, schedule := gameFullscreenUpdateSchedule(event, s.gameFullscreenTimer != nil)
	if !schedule {
		return
	}
	if s.gameFullscreenTimer != nil {
		s.gameFullscreenTimer.Stop()
	}
	s.gameFullscreenTimer = after(delay, func() {
		s.gameFullscreenTimer = nil
		if !s.a.quitting && s.d.strip == s {
			s.updateGameFullscreen()
		}
	})
}

// sameProcessFullscreenOwner allows a fullscreen owner to stand in for a
// smaller foreground popup only when both windows belong to the same process.
// This prevents Alt+Tab, Task View, and unrelated owned windows from inheriting
// another application's fullscreen-game classification.
func sameProcessFullscreenOwner(foreground, owner winapi.HWND, foregroundPID, ownerPID uint32) bool {
	return foreground != 0 && owner != 0 && owner != foreground &&
		foregroundPID != 0 && foregroundPID == ownerPID
}

// gameFullscreenIdentityChanged detects a stale suppression owner even when
// Windows reuses the same foreground HWND for a different process/window
// lifecycle. The candidate and PID are tracked separately because a popup
// can temporarily become foreground while its fullscreen root owner remains
// the actual suppression owner.
func gameFullscreenIdentityChanged(foreground, previousForeground winapi.HWND, pid, previousPID uint32) bool {
	return foreground != previousForeground || pid != previousPID
}

// shouldSuppressFullscreenSidebar keeps the decision scoped to a confirmed
// fullscreen window on this strip's monitor. A manually selected app is an
// explicit override; otherwise the existing engine fingerprint remains the
// automatic exception. It never changes the target window itself.
func shouldSuppressFullscreenSidebar(fullscreen, sameMonitor, manuallySelected, engineDetected bool) bool {
	return fullscreen && sameMonitor && (manuallySelected || engineDetected)
}

// refreshGameFullscreenAfterSettingsChange cancels any pending event debounce
// before immediately reclassifying the current foreground window. Repeated add/remove cycles therefore use the latest list.
func (s *strip) refreshGameFullscreenAfterSettingsChange() {
	if s.gameFullscreenTimer != nil {
		s.gameFullscreenTimer.Stop()
		s.gameFullscreenTimer = nil
	}
	// The configured executable list does not change loaded process modules.
	// Keep the PID-scoped engine fingerprint cache instead of forcing an
	// expensive module enumeration after every add/remove operation.
	s.updateGameFullscreen()
}

func (s *strip) updateGameFullscreen() {
	fg := winapi.Foreground()

	candidate := fg
	mon, full := winapi.FullscreenMonitor(candidate)
	foregroundPID, _ := winapi.ProcessID(fg)
	// A fullscreen game may activate a popup whose own bounds are smaller.
	// Only follow the root-owner chain when it remains within the same process;
	// cross-process owner chains are deliberately not allowed to transfer state.
	if !full && fg != 0 {
		if owner := winapi.RootOwner(fg); sameProcessFullscreenOwner(fg, owner, foregroundPID, func() uint32 {
			pid, _ := winapi.ProcessID(owner)
			return pid
		}()) {
			if ownerMon, ownerFull := winapi.FullscreenMonitor(owner); ownerFull {
				candidate, mon, full = owner, ownerMon, true
			}
		}
	}
	manuallySelected := false
	engineDetected := false
	var pid uint32
	monitor := ""
	sameMonitor := false
	if full {
		monitor = mon.Device
		pid, _ = winapi.ProcessID(candidate)
		sameMonitor = monitor == s.d.mon.Device && pid != 0
		if sameMonitor {
			exe := winapi.ProcessPath(pid)
			// A manually selected app is an explicit per-user override.
			// Keep engine-module recognition as the independent automatic
			// exception for apps that were not manually added.
			manuallySelected = s.a.settings.GameExe(exe)
			if !manuallySelected {
				now := time.Now()
				cacheTTL := 10 * time.Second
				if !s.gameCheckResult {
					cacheTTL = time.Second
				}
				if pid == s.gameCheckPID && now.Sub(s.gameEngineCheckedAt) < cacheTTL {
					engineDetected = s.gameCheckResult
				} else {
					s.gameCheckPID = pid
					s.gameEngineCheckedAt = now
					s.gameCheckResult = winapi.ProcessGameEngine(pid)
					engineDetected = s.gameCheckResult
				}
			}
		}
	}
	game := shouldSuppressFullscreenSidebar(full, sameMonitor, manuallySelected, engineDetected)

	// Keep the identity of the window that justified the decision, rather
	// than treating gameSuppressed as a process-wide or sticky mode. The
	// engine-module cache remains PID-scoped; the suppression decision does not.
	s.gameForeground = fg
	s.gameCandidate = candidate
	s.gamePID = pid
	s.gameMonitor = monitor

	wasSuppressed := s.gameSuppressed
	if game {
		if !wasSuppressed && !s.gameSuppressPending {
			if debugOn {
				debugf("strip %s: starting sidebar slide-out for fullscreen game foreground=%x candidate=%x pid=%d", s.d.mon.Device, fg, candidate, pid)
			}
			s.gameSuppressPending = true
			// Reuse the renderer-owned slide-out lifecycle. Keep the strip
			// topmost until view() confirms that its final frame has settled.
			s.shown = false
			s.slideOutLocked = true
			s.edgeRevealZOrder = true
			s.zOrderKnown = false
			s.syncZOrder()
			s.win.Invalidate()
		}
		return
	}
	if wasSuppressed || s.gameSuppressPending {
		s.gameSuppressPending = false
		s.gameSuppressed = false
		s.restoreAfterGameFullscreen(fg, candidate, pid)
	}
}

// gameFullscreenRestoreShown returns the resting visibility for each sidebar
// mode after a game releases exclusive or borderless fullscreen.
func gameFullscreenRestoreShown(mode settings.Mode) bool {
	return mode == settings.Fixed
}

// restoreAfterGameFullscreen restores the mode-specific resting state instead
// of forcing every strip open. Fixed mode reserves and shows its band again;
// Floating mode returns to its tucked-away edge state and waits for a fresh
// pointer-edge reveal. Transient interaction/coverage latches are discarded
// because poll() deliberately stops advancing them while the game owns the
// display.
func (s *strip) restoreAfterGameFullscreen(foreground, candidate winapi.HWND, pid uint32) {
	if debugOn {
		debugf("strip %s: restoring sidebar after fullscreen game foreground=%x candidate=%x pid=%d mode=%v",
		s.d.mon.Device, foreground, candidate, pid, s.a.settings.Mode)
	}

	shown := gameFullscreenRestoreShown(s.a.settings.Mode)
	s.shown = shown
	s.visible = false
	s.away = !shown
	s.revealFromHidden = false
	s.slideOutLocked = false

	s.lastInside = time.Time{}
	s.holdUntil = time.Time{}
	s.edgeSince = time.Time{}
	s.lastPointerAt = time.Time{}
	s.wasInside = false
	s.coverageKnown = false
	s.wasFullyCovered = false
	s.fullyCoveredAt = time.Time{}
	s.fullyCoveredCache = false

	s.edgeRaise = false
	s.edgeReveal = false
	s.edgeRevealZOrder = false
	s.pointerOnStrip = false
	s.pointerOnExposedStrip = false
	s.zOrderKnown = false
	s.near = 0
	s.setClickThrough(true)

	// place() re-registers the Fixed-mode AppBar and shows that strip. In
	// Floating mode it only updates geometry; shown remains false so the
	// normal edge-reveal path owns the next appearance.
	s.place()
}

func (s *strip) poll(cur winapi.Point, now time.Time) {
	// While suppressed, pointer polling is unnecessary: foreground changes
	// (including transitions back to this process via Alt+Tab/Win+Tab) are
	// delivered by HookGameWindowEvents and reclassified on the UI thread.
	// Returning here avoids several Win32 queries on every 16 ms poll tick.
	if s.gameSuppressed {
		return
	}

	// Taskbar layout changes are deferred while stage windows fly between
	// cards and the desktop. Start the smooth repositioning on the first
	// poll after the flight transition releases its lock.
	if s.taskbarMovePending && !s.switching {
		s.animateTaskbarPosition()
	}
	// WinEvent notifications are the primary signal. Keep a low-frequency
	// fallback for shell transitions that do not emit a location event.
	if s.a.settings.Mode == settings.Floating && now.Sub(s.lastTaskbarCheck) >= 2*time.Second {
		s.lastTaskbarCheck = now
		if taskbarTop, ok := winapi.BottomTaskbarTop(winapi.MonitorInfo(s.d.mon.Handle)); ok && s.rect.Bottom != taskbarTop {
			s.animateTaskbarPosition()
		}
	}
	// Remember whether the sidebar was already topmost before this poll.
	// A card switch can put a newly activated stage window under the pointer;
	// geometric coverage must not undo a topmost state that was already earned.
	wasTopmost := s.zOrderKnown && s.zOrderTopmost
	// Observe external file drags from any foreground application without
	// participating in the drag session or changing native/UI input handling.
	s.pollExternalDrag(cur, now)
	// Coverage membership is stable for this synchronous poll. Reuse one
	// display-filtered window list across hit testing and full-coverage checks.
	var pollCoverage []catalog.Window
	coverageReady := false
	coverageWindows := func() []catalog.Window {
		if !coverageReady {
			pollCoverage = s.a.coverageWindows(s.d)
			coverageReady = true
		}
		return pollCoverage
	}
	// Both exposure checks use this poll's same cursor point and window
	// snapshot. Evaluate the native geometry test at most once when needed.
	coveredAtReady := false
	coveredAt := false
	isCoveredAtCursor := func() bool {
		if !coveredAtReady {
			coveredAt = s.coveredAtWithWindows(cur, coverageWindows())
			coveredAtReady = true
		}
		return coveredAt
	}
	inside := !s.slideOutLocked && s.visible && !s.d.inOverview && s.rect.Contains(cur) && s.over(cur)
	// The list of the stage's windows takes the pointer as the cards do,
	// but brings no switch: its windows are on the stage already, and are
	// left undisturbed by captures.
	onList := !s.slideOutLocked && s.visible && !s.d.inOverview && s.rect.Contains(cur) && s.overLineup(cur)
	if inside && !s.wasInside && s.a.cardDrag == nil && !s.a.busy {
		// The pointer reached the cards: a switch may follow, so the
		// windows on the stage get fresh stills to fly with now. Not while
		// a card is dragged over them: no switch follows that. Nor while
		// windows fly: capturing a window at full size has DWM draw it
		// whole, which holds up the frames of the flights; the switch that
		// follows takes what it lacks.
		s.a.freshenStage(s.d)
	}
	s.wasInside = inside
	if s.a.settings.Mode == settings.Floating {
		// Estimate pointer speed from the previous poll. A quick approach
		// should feel responsive, but still visibly animate into the strip.
		pointerFast := false
		if !s.lastPointerAt.IsZero() {
			dt := now.Sub(s.lastPointerAt).Seconds()
			if dt > 0 {
				dx, dy := float64(cur.X-s.lastPointer.X), float64(cur.Y-s.lastPointer.Y)
				pointerFast = math.Hypot(dx, dy)/dt >= 1200
			}
		}
		s.lastPointer, s.lastPointerAt = cur, now
		edgeWake := false
		m := s.d.mon.Monitor
		x0 := m.Left
		if s.placed {
			x0 = m.Right - edgeWidth
		}
		deadZone := int32(math.Round(edgeDeadZone * s.scale))
		if !s.slideOutLocked && cur.X >= x0 && cur.X < x0+edgeWidth && edgeWakeAllowed(cur.Y, m.Top, m.Bottom, deadZone) {
			// Where another display lies beyond the edge, the pointer
			// crosses it on its way there: it has to rest a moment.
			if s.edgeSince.IsZero() {
				s.edgeSince = now
				if debugOn {
					debugf("strip %s: pointer at the edge, hard=%v", s.d.mon.Device, s.hardEdge(cur))
				}
			}
			if s.hardEdge(cur) || now.Sub(s.edgeSince) > 250*time.Millisecond {
				s.lastInside = now
				edgeWake = true
			}
		} else {
			s.edgeSince = time.Time{}
			// A window dragged over a strip that is out keeps it out,
			// for the window to be dropped in.
			if inside || onList || s.shown && s.a.drag != nil && s.rect.Contains(cur) {
				s.lastInside = now
			}
		}
		// A card dragged over it from another display's strip brings it
		// out, edge or not.
		if c := s.a.cardDrag; c != nil && c.aim == aimMove && c.to == s.d {
			s.lastInside = now
		}
		// Keep the strip open while the pointer remains in its band.
		// Do not rely on pointerOnStrip here: it is updated later in this
		// poll, so on the first tick after a card animation changes hit
		// geometry it can still be false and let the strip start hiding.
		if s.visible && !s.slideOutLocked && !s.d.inOverview {
			if s.rect.Contains(cur) {
				s.lastInside = now
			} else if s.pointerOnStrip {
				s.lastInside = time.Time{}
			}
		}
		// A partially covered sidebar stays in place underneath the
		// covering window. A fully covered one uses the original edge-reveal
		// animation, without conflating its resting visibility with z-order.
		fullyCovered := false
		if s.d.covered && !s.a.settings.HideWhenCovered {
			fullyCovered = s.cachedFullyCoveredUsing(now, coverageWindows)
		}
		// The temporary lock belongs only to the fully-covered stage.
		// Once a transition lands on a stage that is not fully covered,
		// restore the normal pointer/coverage z-order policy. Keep the lock
		// until switching ends so card flights cannot expose the strip.
		if coveredAutoHideShouldReleaseZOrder(s.edgeRevealZOrder, fullyCovered, s.switching) {
			s.edgeRevealZOrder = false
		}
		// With covered-sidebar auto-hide disabled, a hidden sidebar should
		// animate in on startup, and again when a fully covering window
		// moves away enough to expose part of the sidebar. Start the normal
		// reveal interval; the existing partial-coverage rule then keeps it
		// visible while the covering window still overlaps it.
		if !s.a.settings.HideWhenCovered {
			if !s.coverageKnown {
				s.coverageKnown = true
				if !fullyCovered && !s.shown {
					s.lastInside = now
				}
			} else if s.wasFullyCovered && !fullyCovered && !s.shown {
				s.lastInside = now
			}
		}
		s.wasFullyCovered = fullyCovered
		if edgeWake {
			if debugOn {
				debugf("strip %s edge wake cursor={%d,%d} hard=%v fast=%v foreground=%x switching=%v",
				s.d.mon.Device, cur.X, cur.Y, s.hardEdge(cur), pointerFast, winapi.Foreground(), s.switching)
			}
			s.revealFast = pointerFast
			// Reaching the screen edge is an explicit request to reveal the
			// sidebar again after an overview has lowered it.
			s.overviewLowered = false
		}
		if edgeWake && s.d.covered && !s.a.settings.HideWhenCovered {
			if fullyCovered {
				s.edgeRevealZOrder = true
			} else {
				s.edgeRaise = true
			}
		}
		// Keep the strip above the covering window through the entire
		// slide-out. view() marks away only after its final frame settles.
		// Coverage can change while a card is zooming or a stage is
		// switching. Once a fully covered strip has been edge-revealed,
		// keep its z-order lock until the slide-out has actually settled.
		if s.edgeRevealZOrder && s.away && !s.edgeReveal && !edgeWake {
			s.edgeRevealZOrder = false
		}
		// Keep the edge reveal raised while its slide-in animation runs.
		// The pointer starts at the screen edge, outside the strip rectangle;
		// clearing edgeRaise there would put the strip behind the covering window.
		// Once the pointer leaves the strip, lastInside is reset above and the
		// normal auto-hide interval expires.
		if !s.d.covered || now.Sub(s.lastInside) >= autoHide {
			s.edgeRaise = false
		}
		want := now.Sub(s.lastInside) < autoHide || now.Before(s.holdUntil) || s.dragging ||
			(!s.d.covered && s.d.waiting() > 0 && s.a.ready)
		inStrip := stripPointerInBand(s.visible, s.d.inOverview, s.rect.Contains(cur), s.slideOutLocked)
		if edgeWake {
			s.edgeReveal = true
		} else if !inStrip {
			// Keep the edge-reveal latch through transient changes between
			// fully covered, partly covered, and uncovered while a card is
			// switching/zooming. Only leaving the strip ends the reveal.
			s.edgeReveal = false
		}
		if s.d.covered {
			if coveredAutoHideApplies(s.a.settings.HideWhenCovered, fullyCovered) {
				// The setting enables auto-hide for any overlap. With it off,
				// only complete coverage uses this same slide-out/reveal path.
				want = (s.edgeReveal && (edgeWake || inStrip)) || s.dragging
				if coveredAutoHideShouldHonorHold(s.a.settings.HideWhenCovered, fullyCovered) && now.Before(s.holdUntil) {
					want = true
				}
				want = coveredAutoHideShouldKeepShown(fullyCovered, s.switching, inStrip, want)
			} else if s.shown {
				// A partly exposed strip remains visible beneath the covering
				// window so its uncovered area can still be hovered.
				want = true
			}
		}
		// Once a fully covered strip is asked to slide out, keep it above
		// the covering stage window until the renderer confirms the final
		// slide-out frame. The flight lock (switching) is released only
		// after flights finish, so this lock then carries the z-order through
		// the sidebar's own shrink animation.
		autoHideCovered := coveredAutoHideApplies(s.a.settings.HideWhenCovered, fullyCovered)
		if coveredAutoHideShouldLockZOrder(autoHideCovered, fullyCovered, s.shown, want) ||
			coveredAutoHideShouldLatchDuringFlight(autoHideCovered, fullyCovered, s.switching, s.shown, inStrip) {
			s.edgeRevealZOrder = true
		}
		// Once a slide-out starts, pointer movement cannot reverse it.
		// The lock is released only after the final frame has settled and
		// the native strip window is hidden below.
		if s.slideOutLocked {
			want = false
		}
		s.setShown(want)
		// The window hides only once the slide has stopped. Hidden while
		// it still moves, the window keeps the frame it asked for waiting
		// for the display till it shows again, and draws that frame first,
		// at the time it was asked for: the slide in starts then, seconds
		// ago, and the next frame finds it over, the strip in at once
		// whatever its speed.
		if !s.shown && s.visible && s.away {
			if s.gameSuppressPending {
				// The renderer has drawn the final tucked-away frame. Only now
				// release the Fixed-mode work-area reservation and hide HWNDs.
				if s.bar.Registered() {
					s.bar.Remove()
				}
				s.gameSuppressPending = false
				s.gameSuppressed = true
				if debugOn {
					debugf("strip %s: fullscreen-game slide-out complete; hiding sidebar", s.d.mon.Device)
				}
			}
			s.win.Hide()
			s.thumbWin.Hide()
			s.visible = false
			s.slideOutLocked = false
			s.edgeRevealZOrder = false
		}
	}
	// A press that began on a card keeps the window taking the pointer
	// until it goes up, wherever the pointer goes meanwhile: otherwise the
	// moves of a drag would go to the windows below.
	if !winapi.LeftButtonDown() {
		s.holding = false
	} else if inside || onList {
		s.holding = true
	}
	s.pollWindowCardDrag(cur)
	// While it shows, the window takes the pointer over its whole band, not
	// only over a card: this poll runs every 16 ms, and a press that comes
	// in the tick the pointer reaches the strip would otherwise go to the
	// window below, leaving the card unpressed and so impossible to drag.
	// While the overview shows, it takes nothing, as the cards it shows do
	// not: the overview's window is what the pointer is on.
	band := s.visible && s.shown && !s.d.inOverview && s.rect.Contains(cur)
	if s.overviewLowered && band && !isCoveredAtCursor() {
		// An uncovered part of the sidebar is an intentional reveal. Keep
		// covered portions below the stage, even while the pointer passes by.
		s.overviewLowered = false
	}
	s.setPointerOnStrip(band)
	// Determine exposure from the geometry of visible top-level windows,
	// rather than WindowFromPoint: the strip is layered and click-through,
	// which makes hit-test results dependent on its current z-order/styles.
	eligibleExposedStrip := s.d.covered && !s.a.settings.HideWhenCovered && s.visible && s.shown && !s.d.inOverview && s.rect.Contains(cur)
	// Once the pointer has entered an exposed part and raised the strip,
	// latch that state for the whole time it remains inside the strip.
	// Rechecking window coverage after raising would see the window behind
	// the strip and lower it again, causing a z-order oscillation.
	exposedStrip := eligibleExposedStrip && (s.pointerOnExposedStrip || s.edgeRaise || wasTopmost || !isCoveredAtCursor())
	s.setPointerOnExposedStrip(exposedStrip)
	// The renderer marks away only after the last slide-out frame. Recheck
	// here so a full-screen window is raised only after that frame completes.
	s.syncZOrder()
	s.setClickThrough(!(band || inside || onList || s.dragging || s.holding))
	s.setJoined(s.a.joinable(s.d, now))
	s.approach(cur)
}

// cachedFullyCovered limits the full rectangle-union calculation to at most
// once per 50 ms. Window geometry notifications invalidate coverage through
// updateCovered, while the short TTL also catches layout changes without
// requiring every layout path to know about this cache.
func (s *strip) cachedFullyCovered(now time.Time) bool {
	return s.cachedFullyCoveredUsing(now, func() []catalog.Window {
		return s.a.coverageWindows(s.d)
	})
}

func (s *strip) cachedFullyCoveredUsing(now time.Time, windows func() []catalog.Window) bool {
	if s.fullyCoveredAt.IsZero() || now.Sub(s.fullyCoveredAt) >= 50*time.Millisecond {
		s.fullyCoveredCache = s.fullyCoveredWithWindows(windows())
		s.fullyCoveredAt = now
	}
	return s.fullyCoveredCache
}

// fullyCovered reports whether the stage windows cover every point of the
// card band. d.covered only means that at least one window overlaps it; using
// that weaker test here would hide the exposed part of a partly covered strip.
func (s *strip) fullyCovered() bool {
	return s.fullyCoveredWithWindows(s.a.coverageWindows(s.d))
}

func (s *strip) fullyCoveredWithWindows(candidates []catalog.Window) bool {
	band := s.cardBand()
	if band.Empty() {
		return false
	}
	type interval struct{ top, bottom int32 }
	var windows []winapi.Rect
	xs := []int32{band.Left, band.Right}
	for _, w := range candidates {
		if s.a.hidden(w) || !winapi.IsWindow(w.HWND) || winapi.IsIconic(w.HWND) {
			continue
		}
		r := winapi.FrameBounds(w.HWND)
		if !r.Intersects(band) {
			continue
		}
		r.Left = max(r.Left, band.Left)
		r.Right = min(r.Right, band.Right)
		r.Top = max(r.Top, band.Top)
		r.Bottom = min(r.Bottom, band.Bottom)
		windows = append(windows, r)
		xs = append(xs, r.Left, r.Right)
	}
	sort.Slice(xs, func(i, j int) bool { return xs[i] < xs[j] })
	xs = compactSortedInt32(xs)
	// Reuse the interval buffer for each horizontal band instead of
	// allocating a new slice for every adjacent pair of x coordinates.
	spans := make([]interval, 0, len(windows))
	for i := 0; i+1 < len(xs); i++ {
		left, right := xs[i], xs[i+1]
		spans = spans[:0]
		for _, r := range windows {
			if r.Left <= left && r.Right >= right {
				spans = append(spans, interval{r.Top, r.Bottom})
			}
		}
		sort.Slice(spans, func(i, j int) bool { return spans[i].top < spans[j].top })
		coveredTo := band.Top
		for _, span := range spans {
			if span.top > coveredTo {
				break
			}
			if span.bottom > coveredTo {
				coveredTo = span.bottom
			}
			if coveredTo >= band.Bottom {
				break
			}
		}
		if coveredTo < band.Bottom {
			return false
		}
	}
	return true
}

// compactSortedInt32 removes adjacent duplicates from a sorted slice in place.
func compactSortedInt32(values []int32) []int32 {
	if len(values) < 2 {
		return values
	}
	write := 1
	for read := 1; read < len(values); read++ {
		if values[read] == values[write-1] {
			continue
		}
		values[write] = values[read]
		write++
	}
	return values[:write]
}

// coveredAt reports which visible top-level window is foremost at p.
// EnumWindows walks windows in z-order, so windows behind the strip must not
// count as covering it. Desktop wallpaper and shell surfaces are ignored.
func (s *strip) coveredAt(p winapi.Point) bool {
	return s.coveredAtWithWindows(p, s.a.coverageWindows(s.d))
}

func (s *strip) coveredAtWithWindows(p winapi.Point, windows []catalog.Window) bool {
	// Check the stage windows that make this display "covered". Enumerating
	// every top-level HWND can pick the layered sidebar or unrelated shell
	// surfaces first, causing an exposed point to be misclassified.
	for _, w := range windows {
		if s.a.hidden(w) || !winapi.IsWindow(w.HWND) || winapi.IsIconic(w.HWND) {
			continue
		}
		if winapi.FrameBounds(w.HWND).Contains(p) {
			return true
		}
	}
	return false
}

// approach brings the overview's panel in as the pointer nears it, from
// the stage or the cards, before it reaches the band that takes clicks.
// The taskbar is left out: the pointer passes the strip's bottom corner on
// its way to Start. A fixed strip has reserved its band out of the work
// area, so its own rectangle counts besides.
func (s *strip) approach(cur winapi.Point) {
	d := s.d
	near := float32(0)
	// Joined to the corner button, the panel reaches down over the
	// taskbar, where the pointer comes to it too.
	on := d.mon.Work.Contains(cur) || s.rect.Contains(cur) || s.joined && d.mon.Monitor.Contains(cur)
	if s.visible && s.shown && s.a.ready && s.a.settings.ShowOverviewButton && !d.inOverview && d.viewW > 0 && on {
		x := float32(float64(cur.X-s.rect.Left) / s.scale)
		y := float32(float64(cur.Y-s.rect.Top) / s.scale)
		r := footerButton(d.viewW, d.viewH, s.a.panel(), s.right())
		if s.joined {
			r = jointButton(d.viewW, d.viewH, s.a.panel())
			r.H += s.cornerHeight()
		}
		near = panelNearness(rectDist(r, x, y))
	}
	// Small steps on the way are left to the next; the ends are not, so
	// that it shows in full and goes away entirely.
	if settledNear(near,s.near) { return }
	s.near = near
	s.win.Invalidate()
}

func (s *strip) setShown(v bool) {
	if v == s.shown {
		return
	}
	s.shown = v
	s.slideOutLocked = !v
	if debugOn {
		debugf("strip %s shown=%v groups=%d covered=%v", s.d.mon.Device, v, len(s.d.sets), s.d.covered)
	}
	if v && !s.visible {
		// A hidden native window can lose its animation channel while it is
		// not presenting frames. Prime it off-screen on the first frame after
		// Show, then let the following frame animate toward the visible edge.
		s.revealFromHidden = true
		s.win.ShowInactive()
		s.thumbWin.ShowInactive()
		s.visible = true
		s.applyBounds()
	}
	s.away = false
	s.win.Invalidate()
}

func (s *strip) holdOpen(d time.Duration) {
	now := time.Now()
	s.holdUntil = now.Add(d)
	s.lastInside = now
	s.setShown(true)
}

func (s *strip) setClickThrough(v bool) {
	if v == s.clickThrough {
		return
	}
	s.clickThrough = v
	if debugOn {
		debugf("strip %s clickThrough=%v hits=%v", s.d.mon.Device, v, s.hits)
	}
	if v {
		winapi.SetExStyleBits(s.hwnd, winapi.WsExTransparent, 0)
	} else {
		winapi.SetExStyleBits(s.hwnd, 0, winapi.WsExTransparent)
	}
}

// setDragging keeps the strip out and taking the pointer while a card is
// dragged. DWM thumbnails remain in the strip's normal z-order.
func (s *strip) setDragging(v bool) { s.dragging = v }

// edgeWakeAllowed excludes the top and bottom dead zones from edge activation.
// The distance is in physical pixels, converted from DIPs by the caller.
func edgeWakeAllowed(y, top, bottom, deadZone int32) bool {
	return y >= top+deadZone && y < bottom-deadZone
}

// hardEdge reports whether no display lies beyond the strip's edge next
// to the point, so the pointer stops there.
func (s *strip) hardEdge(p winapi.Point) bool {
	x := p.X - 2
	if s.placed {
		x = p.X + 2
	}
	return !winapi.OnAnyMonitor(winapi.Rect{Left: x, Top: p.Y, Right: x + 1, Bottom: p.Y + 1})
}

// over reports whether a screen point is over a card, or the band of the
// overview's button: the strip takes the pointer there.
func (s *strip) over(p winapi.Point) bool {
	x := float32(float64(p.X-s.rect.Left) / s.scale)
	y := float32(float64(p.Y-s.rect.Top) / s.scale)
	const slop = 6
	for _, r := range s.hits {
		if x >= r.X-slop && x < r.X+r.W+slop && y >= r.Y-slop && y < r.Y+r.H+slop {
			return true
		}
	}
	f := s.footerHit
	return f.W > 0 && x >= f.X && x < f.X+f.W && y >= f.Y && y < f.Y+f.H
}

// cardBand is the band of the screen the cards take, in pixels: a window
// over it covers the strip, one lower on the screen does not.
func (s *strip) cardBand() winapi.Rect {
	cards := s.d.layout.cards
	if len(cards) == 0 {
		return winapi.Rect{}
	}
	top := cards[0].Y
	bottom := cards[len(cards)-1].Y + cards[len(cards)-1].H
	return winapi.Rect{
		Left:   s.rect.Left,
		Top:    s.rect.Top + int32(float64(top)*s.scale),
		Right:  s.rect.Right,
		Bottom: s.rect.Top + int32(float64(bottom)*s.scale),
	}
}

// toScreen converts a rectangle in DIPs of the strip window to pixels.
func (s *strip) toScreen(r ui.Rect) (x, y, w, h float64) {
	return float64(s.rect.Left) + float64(r.X+s.viewOffsetX)*s.scale, float64(s.rect.Top) + float64(r.Y)*s.scale,
		float64(r.W) * s.scale, float64(r.H) * s.scale
}

// toLocal converts a screen point to the strip's logical DIPs, undoing its
// current slide as well as the display's scale.
func (s *strip) toLocal(p winapi.Point) (x,y float32) {
	return float32(float64(p.X-s.rect.Left)/s.scale)-s.viewOffsetX,
		float32(float64(p.Y-s.rect.Top)/s.scale)
}
 
// rectToLocal converts a screen rectangle to the strip's logical DIPs.
func (s *strip) rectToLocal(r winapi.Rect) ui.Rect {
	x,y:=s.toLocal(winapi.Point{X:r.Left,Y:r.Top})
	return ui.Rect{X:x,Y:y,W:float32(float64(r.Right-r.Left)/s.scale),H:float32(float64(r.Bottom-r.Top)/s.scale)}
}

// toPixels converts a rectangle in the strip's logical DIPs to screen pixels,
// rounding outward so the returned rectangle covers the whole input.
func (s *strip) toPixels(r ui.Rect) winapi.Rect {
	x,y,w,h:=s.toScreen(r)
	return winapi.Rect{
		Left:int32(math.Floor(x)),Top:int32(math.Floor(y)),
		Right:int32(math.Ceil(x+w)),Bottom:int32(math.Ceil(y+h)),
	}
}

func (s *strip) close() {
	if s.taskbarLayoutTimer != nil {
		s.taskbarLayoutTimer.Stop()
		s.taskbarLayoutTimer = nil
	}
	if s.taskbarMoveTimer != nil {
		s.taskbarMoveTimer.Stop()
		s.taskbarMoveTimer = nil
	}
	if s.unhookTaskbar != nil {
		s.unhookTaskbar()
		s.unhookTaskbar = nil
	}
	if s.unhookGameEvents != nil {
		s.unhookGameEvents()
		s.unhookGameEvents = nil
	}
	if s.gameFullscreenTimer != nil {
		s.gameFullscreenTimer.Stop()
		s.gameFullscreenTimer = nil
	}
	s.dropThumbs()
	s.bar.Remove()
	winapi.Unsubclass(s.hwnd)
	s.thumbWin.Destroy()
	s.win.Destroy()
}
