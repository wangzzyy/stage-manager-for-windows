//go:build windows

// Package parking keeps inactive windows out of the working area by parking
// them at the edge of their display. Unlike minimizing, a parked window keeps
// its size and state and returns at once, without the app laying it out again.
// Every move is written to a journal, so windows come back after Stage Manager
// ends unexpectedly.
package parking

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

const (
	gap = 160
	// No redraw: Windows does not paint windows off the desktop, so one
	// coming back would erase and repaint everything, and apps that paint
	// asynchronously would flash blank. Without it the window keeps the
	// picture it already had.
	moveFlags = winapi.SwpNoRedraw | winapi.SwpNoSize | winapi.SwpNoZOrder | winapi.SwpNoActivate |
		winapi.SwpNoOwnerZOrder | winapi.SwpAsyncWindowPos
	// A window coming home must process its position change before it is
	// redrawn. Reusing moveFlags here is unsafe: SWP_ASYNCWINDOWPOS returns
	// before the target thread has moved the window, while SWP_NOREDRAW
	// suppresses the repaint caused by that move. Redraw could therefore run
	// against the old off-screen surface, leaving a blank/partial window until
	// the app happens to paint again. The move changes no styles, so do not
	// force WM_NCCALCSIZE with SWP_FRAMECHANGED: that needlessly rebuilds the
	// non-client frame at the same moment DWM is restoring its native shadow.
	// Keep the landing synchronous and let Windows issue its normal paints.
	homeFlags = moveFlags &^ (winapi.SwpAsyncWindowPos | winapi.SwpNoRedraw)
	settle    = time.Second
	// A window sent home that is not there after chaseAfter is sent again,
	// up to chaseTries times, and then fitted onto the nearest display.
	chaseAfter = 300 * time.Millisecond
	chaseTries = 3
)

type RestoreMode uint8

const (
	RestoreModeMaximized RestoreMode = iota + 1
	RestoreModeSnapped
	RestoreModeFullscreen
)

// RestoreState is the native mode to reapply after a parked HWND returns.
// It is journaled with the parking home so crash recovery is lossless.
type RestoreState struct {
	Mode RestoreMode
	Placement winapi.WindowPlacementSnapshot
	PlacementValid bool
	Rect winapi.Rect
	// FrameInsets is the per-edge DWM-visible-frame offset from WindowRect,
	// captured before parking so snapped restore can land in one SetWindowPos.
	FrameInsets winapi.Rect
	Frame winapi.Rect
	Work winapi.Rect
	Monitor winapi.Rect
	ToolWindow bool
	// DPI is the source monitor DPI used to capture FrameInsets. It lets
	// restore relocation scale non-client metrics independently of app-bar
	// and sidebar changes to the work area.
	DPI uint32
}

type parked struct {
	Home  winapi.Rect  // the window rectangle it had on the desktop
	Spot  winapi.Point // where it waits
	Owner winapi.HWND  // the window it went with, for a dialog
	At    time.Time
	Restore *RestoreState
}

// Service parks and unparks windows. Use it from one goroutine.
type Service struct {
	parked      map[winapi.HWND]parked
	escaped     map[winapi.HWND]parked // retains the original home/mode while an app temporarily moves a parked HWND
	restoreOnly map[winapi.HWND]entry
	edgeLayout  map[winapi.HWND]edgeSlot
	edgeZTokens map[winapi.HWND]*atomic.Uint64
	edgeZBatch  int
	edgeZDirty  bool
	journal     string
	closed      bool
	lifted      map[winapi.HWND]bool // parked windows home for a moment, see Lift
	homing      map[winapi.HWND]homing
	// Logf, when set, is told where windows go, for debug runs.
	Logf func(format string, args ...any)
}

// Close prevents new parking transactions while allowing existing windows to be restored.
func (s *Service) Close() { s.closed = true }

func (s *Service) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// homing is a window sent home, until it gets there.
type homing struct {
	to    winapi.Point
	at    time.Time // when it was last sent
	tries int
}

// New keeps the journal in dir.
func New(dir string) *Service {
	return &Service{parked: map[winapi.HWND]parked{}, escaped: map[winapi.HWND]parked{}, restoreOnly: map[winapi.HWND]entry{}, edgeLayout: map[winapi.HWND]edgeSlot{}, edgeZTokens: map[winapi.HWND]*atomic.Uint64{}, lifted: map[winapi.HWND]bool{}, homing: map[winapi.HWND]homing{}, journal: filepath.Join(dir, "parked-windows.json")}
}

// IsParked reports whether a window is parked.
func (s *Service) IsParked(h winapi.HWND) bool { _, ok := s.parked[h]; return ok }

// HasParkingRecord reports whether the service still owns a return transaction
// for h, including a window that has escaped its parking spot.
func (s *Service) HasParkingRecord(h winapi.HWND) bool {
	if _, ok := s.parked[h]; ok {
		return true
	}
	_, ok := s.escaped[h]
	return ok
}

// HasRestoreState reports whether a parked or escaped window carries a
// native-mode restore transaction. Such windows must not be mistaken for a
// newly selected, ordinary Snap Assist companion after unpark.
func (s *Service) HasRestoreState(h winapi.HWND) bool {
	if p, ok := s.parked[h]; ok && p.Restore != nil {
		return true
	}
	p, ok := s.escaped[h]
	return ok && p.Restore != nil
}

// Home returns the original desktop position while a window is parked or
// while its escaped parking transaction is waiting to be re-established.
func (s *Service) Home(h winapi.HWND) (winapi.Rect, bool) {
	p, ok := s.parked[h]
	if !ok {
		p, ok = s.escaped[h]
	}
	return p.Home, ok
}

// SetRestoreState attaches the original native window mode to a parked HWND.
// The state is written to the same journal as its home in one save operation.
func (s *Service) SetRestoreState(h winapi.HWND, state RestoreState) {
	copy := state
	if p, ok := s.parked[h]; ok {
		p.Restore = &copy
		s.parked[h] = p
	} else if p, ok := s.escaped[h]; ok {
		// Snap Assist can change a parked HWND's native placement before
		// CollectEscaped observes that it has returned to the desktop. Keep
		// the newly captured native transaction on the escaped record too.
		p.Restore = &copy
		s.escaped[h] = p
	} else {
		return
	}
	delete(s.restoreOnly, h)
	s.save()
}

// RememberRestoreState journals a native mode even when HideInactive is
// disabled and the HWND remains visible at its normal home.
func (s *Service) RememberRestoreState(h winapi.HWND, home winapi.Rect, state RestoreState) {
	if h == 0 || home.Empty() {
		return
	}
	if s.IsParked(h) {
		s.SetRestoreState(h, state)
		return
	}
	s.rememberRestore(h, home, state)
	s.save()
}

// ClearRestoreState removes the mode-only journal record after the card
// returns, or when its HWND is destroyed.
func (s *Service) ClearRestoreState(h winapi.HWND) {
	changed := false
	if _, ok := s.restoreOnly[h]; ok {
		delete(s.restoreOnly, h)
		changed = true
	}
	if p, ok := s.parked[h]; ok && p.Restore != nil {
		p.Restore = nil
		s.parked[h] = p
		changed = true
	}
	if p, ok := s.escaped[h]; ok && p.Restore != nil {
		p.Restore = nil
		s.escaped[h] = p
		changed = true
	}
	if changed {
		s.save()
	}
}

// Count is how many windows are parked.
func (s *Service) Count() int { return len(s.parked) }

// Park moves a window and its owned dialogs to the legacy off-screen parking spot.
func (s *Service) Park(h winapi.HWND) bool { return s.park(h, move) }

// ParkImmediate parks synchronously using the legacy off-screen parking spot.
func (s *Service) ParkImmediate(h winapi.HWND) bool { return s.park(h, moveImmediate) }

// ParkOnEdge parks a window with two physical pixels visible at the selected
// edge of its display. The saved home remains unchanged for Unpark and recovery.
func (s *Service) ParkOnEdge(h winapi.HWND, display winapi.Rect, right bool) bool {
	return s.parkAtEdge(h, display, right, move)
}

// ParkImmediateOnEdge is the synchronous variant used when a window is
// converted from a native drag.
func (s *Service) ParkImmediateOnEdge(h winapi.HWND, display winapi.Rect, right bool) bool {
	return s.parkAtEdge(h, display, right, moveImmediate)
}

// ParkImmediateFromOnEdge uses a rectangle sampled before a native move loop
// is cancelled, while parking at the selected display edge.
func (s *Service) ParkImmediateFromOnEdge(h winapi.HWND, from, display winapi.Rect, right bool) bool {
	if s.IsParked(h) || !winapi.IsWindow(h) || winapi.IsIconic(h) ||
		from.Empty() || !winapi.OnAnyMonitor(from) || display.Empty() {
		return false
	}
	var rootDeltaY int32
	first := true
	place := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		home := onDesktop(r)
		spot := edgeSpot(home, display, right)
		if first {
			first = false
			spot = s.edgeSpotFor(h, home, display, right)
			// The cached slot can still have the window's pre-drag dimensions.
			// A maximized HWND may have grown to the full monitor while its
			// cached edge slot still reflects its former restored size. Keep
			// the cached vertical rank, but always derive the horizontal edge
			// from the live rectangle so a left-edge parked window is fully
			// off-screen before any temporary visual suppression is removed.
			spot.X = edgeSpot(home, display, right).X
			rootDeltaY = spot.Y - home.Top
		} else {
			spot.Y += rootDeltaY
		}
		return home, spot
	}
	home, spot := place(from)
	if !moveImmediate(h, spot) {
		return false
	}
	s.parked[h] = parked{Home: home, Spot: spot, At: time.Now()}
	s.logf("park %x %q from %v home %v edge spot %v owner %x", h, winapi.Title(h), from, home, spot, 0)
	for _, owned := range catalog.OwnedWindows(h) {
		if !s.IsParked(owned) {
			s.parkOneUsing(owned, h, place, moveImmediate)
		}
	}
	s.applyEdgeZOrder()
	s.save()
	return true
}

// ParkImmediateFrom parks synchronously using the window rectangle sampled
// before a native move loop is cancelled. That loop can restore its starting
// rectangle as it exits; sampling WindowRect afterwards would then both add
// latency before moving the window and record the wrong place as its home.
func (s *Service) ParkImmediateFrom(h winapi.HWND, from winapi.Rect) bool {
	if s.IsParked(h) || !winapi.IsWindow(h) || winapi.IsIconic(h) ||
		from.Empty() || !winapi.OnAnyMonitor(from) {
		return false
	}
	home := onDesktop(from)
	spot := spotFor(home)
	if !moveImmediate(h, spot) {
		return false
	}
	s.parked[h] = parked{Home: home, Spot: spot, At: time.Now()}
	s.logf("park %x %q from %v home %v spot %v owner %x", h, winapi.Title(h), from, home, spot, 0)
	dx, dy := spot.X-from.Left, spot.Y-from.Top
	shiftX, shiftY := home.Left-from.Left, home.Top-from.Top
	along := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		if at := r.Offset(dx, dy); !winapi.OnAnyMonitor(at) {
			return r.Offset(shiftX, shiftY), winapi.Point{X: at.Left, Y: at.Top}
		}
		return alone(r)
	}
	for _, o := range catalog.OwnedWindows(h) {
		if !s.IsParked(o) {
			s.parkOneUsing(o, h, along, moveImmediate)
		}
	}
	s.save()
	return true
}

func (s *Service) park(h winapi.HWND, mover func(winapi.HWND, winapi.Point) bool) bool {
	return s.parkUsing(h, alone, mover, false)
}

func (s *Service) parkAtEdge(h winapi.HWND, display winapi.Rect, right bool, mover func(winapi.HWND, winapi.Point) bool) bool {
	if display.Empty() {
		return false
	}
	var rootDeltaY int32
	first := true
	place := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		home := onDesktop(r)
		spot := edgeSpot(home, display, right)
		if first {
			first = false
			spot = s.edgeSpotFor(h, home, display, right)
			rootDeltaY = spot.Y - home.Top
		} else {
			spot.Y += rootDeltaY
		}
		return home, spot
	}
	return s.parkUsing(h, place, mover, true)
}

func (s *Service) parkUsing(h winapi.HWND, place func(winapi.Rect) (winapi.Rect, winapi.Point), mover func(winapi.HWND, winapi.Point) bool, edge bool) bool {
	if s.closed || s.IsParked(h) {
		return false
	}
	from := winapi.WindowRect(h)
	if !s.parkOneUsing(h, 0, place, mover) {
		return false
	}
	// The windows it owns, the shadow some apps draw it in among them, wait
	// and come back where they are from it.
	root := s.parked[h]
	dx, dy := root.Spot.X-from.Left, root.Spot.Y-from.Top
	shiftX, shiftY := root.Home.Left-from.Left, root.Home.Top-from.Top
	along := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		if edge {
			return place(r)
		}
		if at := r.Offset(dx, dy); !winapi.OnAnyMonitor(at) {
			return r.Offset(shiftX, shiftY), winapi.Point{X: at.Left, Y: at.Top}
		}
		// Far enough from its owner to show there still, it waits apart.
		return alone(r)
	}
	for _, o := range catalog.OwnedWindows(h) {
		if !s.IsParked(o) {
			s.parkOneUsing(o, h, along, mover)
		}
	}
	s.applyEdgeZOrder()
	s.save()
	return true
}

// Unpark brings windows and their parked dialogs home, above other
// windows, the first in front.
func (s *Service) Unpark(hs ...winapi.HWND) { s.UnparkUnder(0, hs...) }

// UnparkUnder brings windows home and reapplies any journaled native mode.
// The returned map identifies HWNDs whose saved mode was restored here.
func (s *Service) UnparkUnder(front winapi.HWND, hs ...winapi.HWND) map[winapi.HWND]bool {
	s.logf("[ZORDER] unpark-under begin front=%x requested=%x", front, hs)
	restored := make(map[winapi.HWND]bool)
	var home []winapi.HWND
	for _, h := range hs {
		ok, stateRestored := s.unpark(h)
		if ok {
			home = append(home, h)
		}
		if stateRestored {
			restored[h] = true
		}
	}
	if len(home) == 0 {
		return restored
	}
	s.save()
	if front != 0 {
		home = append([]winapi.HWND{front}, home...)
	}
	s.logf("[ZORDER] unpark-under schedule-raise front=%x raise-order=%x", front, home)
	raise(home, s.logf)
	return restored
}

func (s *Service) unpark(h winapi.HWND) (bool, bool) {
	root, ok := s.parked[h]
	if !ok {
		return false, false
	}
	home := onDesktop(root.Home)
	shiftX, shiftY := home.Left-root.Home.Left, home.Top-root.Home.Top
	var restored bool
	for w, p := range s.parked {
		if w != h && p.Owner != h {
			continue
		}
		s.invalidateEdgeZ(w)
		delete(s.parked, w)
		homeRect := p.Home.Offset(shiftX, shiftY)
		homePoint := reachable(homeRect)
		if p.Restore == nil {
			before := winapi.WindowRect(w)
			s.logf("restore-trace phase=ordinary-unpark-before hwnd=%x visible=%v cloaked=%v window=%+v home=%+v",
				w, winapi.IsWindowVisible(w), winapi.IsCloaked(w), before, homePoint)
			s.sendHome(w, homePoint)
			s.logf("restore-trace phase=ordinary-unpark-after hwnd=%x visible=%v cloaked=%v window=%+v target=%+v",
				w, winapi.IsWindowVisible(w), winapi.IsCloaked(w), winapi.WindowRect(w), homePoint)
			delete(s.restoreOnly, w)
			continue
		}
		state := *p.Restore
		s.logRestoreTrace("unpark-before", w, state, "begin")
		if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) {
			state = relocateRestoreState(state, homeRect)
		}
		// SetWindowPos on an already-maximized HWND moves its maximized
		// frame as though it were an ordinary window. SetWindowPlacement
		// must own the return for this mode so Windows recalculates the
		// maximized frame against the monitor recorded in the placement.
		// Sending it to home first can leave IsZoomed=true while the frame
		// remains offset by the old drag-loop position.
		// A snapped restore computes the Win32 outer rectangle directly from
		// its saved visible frame and insets, so it can land from the parking
		// position without an intermediate home move.
		if restoreNeedsHomeMove(state.Mode) {
			s.sendHome(w, homePoint)
		}
		ok := s.restoreWindowState(w, state)
		result := "failed"
		if ok {
			result = "success"
		}
		s.logRestoreTrace("unpark-after", w, state, result)
		if ok {
			delete(s.restoreOnly, w)
			if w == h {
				restored = true
			}
			continue
		}
		// Preserve a retry/recovery record when the native mode could not
		// be applied. The card-return transaction can retry it after landing.
		s.rememberRestore(w, homeRect, state)
	}
	// A dialog opened while its owner was parked was placed next to the
	// parked window: bring it along by the same distance.
	dx, dy := home.Left-root.Spot.X, home.Top-root.Spot.Y
	for _, o := range catalog.OwnedWindows(h) {
		if r := winapi.WindowRect(o); winapi.MostlyOffscreen(r) {
			s.sendHome(o, reachable(r.Offset(dx, dy)))
		}
	}
	return true, restored
}

// RestoreRemembered applies a mode-only journal record to an HWND already
// returned to its home. The record remains durable until the native call
// succeeds, so a failed restore can be retried or recovered after a crash.
func (s *Service) RestoreRemembered(h winapi.HWND) bool {
	if !winapi.IsWindow(h) {
		return false
	}
	// Snap Assist can move a parked HWND back onto the desktop before the
	// card is picked. CollectEscaped transfers its parking transaction from
	// parked to escaped, so it is no longer part of UnparkUnder's input.
	// Restore that durable per-HWND state directly instead of looking only
	// in restoreOnly (which is reserved for windows without a parking record).
	if p, escaped := s.escaped[h]; escaped && p.Restore != nil {
		state := *p.Restore
		if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) {
			state = relocateRestoreState(state, p.Home)
		}
		s.logRestoreTrace("escaped-restore-before", h, state, "begin")
		if !s.restoreWindowState(h, state) {
			s.logRestoreTrace("escaped-restore-after", h, state, "failed")
			return false
		}
		delete(s.escaped, h)
		delete(s.restoreOnly, h)
		s.save()
		s.logRestoreTrace("escaped-restore-after", h, state, "success")
		return true
	}
	e, ok := s.restoreOnly[h]
	if !ok || e.Restore == nil {
		return false
	}
	r := winapi.WindowRect(h)
	home := onDesktop(winapi.Rect{Left:e.HomeX, Top:e.HomeY, Right:e.HomeX+r.W(), Bottom:e.HomeY+r.H()})
	state := *e.Restore
	// Snapped state has an exact visible target; restore it directly rather
	// than first moving to the ordinary home and then snapping a second time.
	// A maximized HWND must never be repositioned with SetWindowPos
	// before its native placement is retried. SetWindowPos treats its
	// maximized frame like a normal rectangle and can preserve an off-screen
	// offset; SetWindowPlacement is the sole owner of its final geometry.
	if restoreNeedsHomeMove(state.Mode) && (r.Left != home.Left || r.Top != home.Top) {
		if !winapi.SetWindowPos(h, 0, home.Left, home.Top, 0, 0,
			winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate) {
			return false
		}
	}
	if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) {
		state = relocateRestoreState(state, home)
	}
	if !s.restoreWindowState(h, state) {
		return false
	}
	delete(s.restoreOnly, h)
	s.save()
	return true
}

// restoreNeedsHomeMove reports whether a native mode needs an explicit
// normal-position landing before its mode-specific restore. Maximized windows
// are deliberately excluded: SetWindowPlacement must choose their monitor and
// compute the maximized frame without a preceding SetWindowPos.
func restoreNeedsHomeMove(mode RestoreMode) bool {
	return mode != RestoreModeMaximized && mode != RestoreModeSnapped
}

func restoreModeName(mode RestoreMode) string {
	switch mode {
	case RestoreModeMaximized:
		return "maximized"
	case RestoreModeSnapped:
		return "snapped"
	case RestoreModeFullscreen:
		return "fullscreen"
	default:
		return "unknown"
	}
}

func (s *Service) rememberRestore(h winapi.HWND, home winapi.Rect, state RestoreState) {
	if s.restoreOnly == nil {
		s.restoreOnly = make(map[winapi.HWND]entry)
	}
	copy := state
	s.restoreOnly[h] = entry{
		Handle:uint64(h), HomeX:home.Left, HomeY:home.Top,
		SpotX:home.Left, SpotY:home.Top, Restore:&copy,
	}
}

// reachable is where a window that comes along with another goes: where
// it was, unless no display shows any of it there. It is not fitted whole,
// as the shadow some apps draw a window in may reach past the display.
func reachable(r winapi.Rect) winapi.Point {
	if !winapi.OnAnyMonitor(r) {
		r = winapi.FitOnScreen(r)
	}
	return winapi.Point{X: r.Left, Y: r.Top}
}

// sendHome moves a window back onto the desktop and follows it until it
// gets there (Chase).
func (s *Service) sendHome(h winapi.HWND, p winapi.Point) {
	s.logf("home %x %q from %v to %v", h, winapi.Title(h), at(h), p)
	if !place(h, p) { s.logf("home %x %q: move deferred; will retry", h, winapi.Title(h)) }
	s.homing[h] = homing{to: p, at: time.Now()}
}

// Chase sends once more the windows sent home that are not there yet, as
// an app busy at the time, or one that puts its window back where it
// was, leaves them. One that will not go is fitted onto the nearest
// display instead: a window off the desktop that is not parked is one
// nobody can find. Call it now and then.
func (s *Service) Chase() {
	now := time.Now()
	for h, g := range s.homing {
		switch {
		case !winapi.IsWindow(h) || s.IsParked(h) || arrived(h, g.to):
			delete(s.homing, h)
		case now.Sub(g.at) < chaseAfter:
		case g.tries < chaseTries:
			s.logf("chase %x %q at %v, not home at %v yet", h, winapi.Title(h), at(h), g.to)
			place(h, g.to)
			g.at, g.tries = now, g.tries+1
			s.homing[h] = g
		default:
			s.logf("chase %x %q gave up on %v at %v: fitted on screen", h, winapi.Title(h), g.to, at(h))
			fit(h)
			delete(s.homing, h)
		}
	}
}

// Settle waits up to d for the windows sent home to get there, sending
// them once more halfway, and fits those that do not onto the nearest
// display: for when nothing will chase them later, as Stage Manager quits.
func (s *Service) Settle(d time.Duration) {
	start := time.Now()
	resent := false
	for {
		for h, g := range s.homing {
			if !winapi.IsWindow(h) || s.IsParked(h) || arrived(h, g.to) {
				delete(s.homing, h)
			}
		}
		if len(s.homing) == 0 {
			return
		}
		el := time.Since(start)
		if el >= d {
			break
		}
		if !resent && el >= d/2 {
			resent = true
			for h, g := range s.homing {
				place(h, g.to)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	for h := range s.homing {
		fit(h)
	}
	clear(s.homing)
}

// at is where a window shows, or for a minimized one where it comes back.
func at(h winapi.HWND) winapi.Rect {
	if winapi.IsIconic(h) {
		if r, _, ok := winapi.RestoredRect(h); ok {
			return r
		}
	}
	return winapi.WindowRect(h)
}

// arrived reports whether a window sent to p got there, or at least is
// where the displays show it.
func arrived(h winapi.HWND, p winapi.Point) bool {
	r := at(h)
	return r.Left == p.X && r.Top == p.Y || !winapi.MostlyOffscreen(r)
}

// fit moves a window as little as it takes onto the nearest display.
func fit(h winapi.HWND) {
	r := winapi.FitOnScreen(at(h))
	place(h, winapi.Point{X: r.Left, Y: r.Top})
}

// place moves a window home to p, or a minimized one to come back there.
func place(h winapi.HWND, p winapi.Point) bool {
	if winapi.IsIconic(h) {
		return winapi.MoveRestored(h, p)
	}
	if !land(h, p) { return false }
	// Parking uses SWP_NOREDRAW to preserve the last composed frame while
	// windows are off-screen. Invalidate on return so apps that discarded
	// their surface while hidden repaint without waiting for pointer input.
	winapi.Redraw(h)
	return true
}

// raising counts the calls to raise: the last one asked for is the order
// that counts, and one not yet begun gives way to it.
var raising atomic.Uint64

// raiseOrder keeps the raises one at a time. They used to run together,
// and the one asked for while another was midway through ended it there,
// leaving the windows it had not raised yet under the ones it had: two
// displays' overviews landing in the same frame kept the wrong window of
// an app in front. A raise begun now finishes its order whole; those
// asked for meanwhile wait, and all but the last give way when they get
// their turn.
var raiseOrder sync.Mutex

// raise puts windows above the others, the first in front, their dialogs
// coming along. Moves sent off without waiting are taken by each app when
// it gets to them, so windows of different apps raised that way end up in
// whatever order the apps happen to answer in, and swap places a moment
// after they land. These wait for each app in turn instead, on a goroutine
// of their own so that a slow app cannot hold the main thread; an app
// that hangs gets its move sent off, not to hold up the windows after it.
func raise(hs []winapi.HWND, logf func(string, ...any)) {
	const flags = winapi.SwpNoMove | winapi.SwpNoSize | winapi.SwpNoActivate | winapi.SwpNoRedraw
	gen := raising.Add(1)
	go func() {
		raiseOrder.Lock()
		defer raiseOrder.Unlock()
		// A newer raise was asked for since, whose order is the one that
		// counts: this one would only flash its windows above before it.
		if raising.Load() != gen {
			if logf != nil {
				logf("parking raise superseded requested=%x", hs)
			}
			return
		}
		logRaiseSnapshot("before", gen, hs, logf)
		// Windows keeps topmost and ordinary windows in separate Z bands;
		// one interleaved HWND chain cannot preserve both subsequences.
		// Rebuild each band independently, preserving the requested order
		// within it. Topmost windows remain above every ordinary window.
		topmostBand, ordinaryBand := splitCardZOrderBands(hs, func(h winapi.HWND) bool {
			return winapi.ExStyle(h)&winapi.WsExTopmost != 0
		})
		for _, band := range [][]winapi.HWND{topmostBand, ordinaryBand} {
			if len(band) == 0 {
				continue
			}
			insertAfter := winapi.HwndTop
			if winapi.ExStyle(band[0])&winapi.WsExTopmost != 0 {
				insertAfter = winapi.HwndTopmost
			}
			for _, h := range band {
				hung := winapi.IsHung(h)
				ok := false
				fallback := false
				if !hung {
					ok = winapi.SetWindowPos(h, insertAfter, 0, 0, 0, 0, flags)
				}
				if hung || !ok {
					fallback = true
					ok = winapi.SetWindowPos(h, insertAfter, 0, 0, 0, 0, flags|winapi.SwpAsyncWindowPos)
				}
				if logf != nil {
					exStyle := winapi.ExStyle(h)
					logf("[ZORDER] parking raise hwnd=%x insert_after=%x hung=%v async_fallback=%v ok=%v previous=%x owner=%x exstyle=%08x topmost=%v title=%q",
						h, insertAfter, hung, fallback, ok, winapi.PreviousWindow(h), winapi.Owner(h), exStyle,
						exStyle&winapi.WsExTopmost != 0, winapi.Title(h))
				}
				insertAfter = h
				logRaiseSnapshot("step", gen, hs, logf)
			}
		}
		logRaiseSnapshot("applied", gen, hs, logf)
		// A later snapshot distinguishes a bad raise from a correct raise
		// that another activation or window-management action subsequently
		// rearranged. These are read-only observations.
		time.AfterFunc(100*time.Millisecond, func() {
			logRaiseSnapshot("after-100ms", gen, hs, logf)
		})
		time.AfterFunc(500*time.Millisecond, func() {
			logRaiseSnapshot("after-500ms", gen, hs, logf)
		})
	}()
}

// logRaiseSnapshot records the live desktop order of this batch and each
// member's immediate Z-order neighbor and owner. Repeated snapshots around
// each SetWindowPos call show exactly which operation first changes the order.
func logRaiseSnapshot(phase string, gen uint64, hs []winapi.HWND, logf func(string, ...any)) {
	if logf == nil {
		return
	}
	wanted := make(map[winapi.HWND]bool, len(hs))
	for _, h := range hs {
		wanted[h] = true
	}
	var actual []winapi.HWND
	winapi.EnumWindows(func(h winapi.HWND) bool {
		if wanted[h] {
			actual = append(actual, h)
		}
		return true
	})
	type relation struct {
		HWND winapi.HWND
		Previous winapi.HWND
		Owner winapi.HWND
		ExStyle uint32
		Topmost bool
		Visible bool
	}
	relations := make([]relation, 0, len(hs))
	for _, h := range hs {
		relations = append(relations, relation{
			HWND: h, Previous: winapi.PreviousWindow(h), Owner: winapi.Owner(h),
			ExStyle: winapi.ExStyle(h), Topmost: winapi.ExStyle(h)&winapi.WsExTopmost != 0,
			Visible: winapi.IsWindowVisible(h),
		})
	}
	logf("[ZORDER] parking raise snapshot phase=%s generation=%d requested=%x actual=%x relations=%+v foreground=%x",
		phase, gen, hs, actual, relations, winapi.Foreground())
}

// Rehome changes where a parked window goes back to, and moves the homes
// of its parked dialogs along. A home on another display moves the window
// to wait by that one instead, so that it takes that display's DPI while
// out of sight rather than rescale as it lands.
func (s *Service) Rehome(h winapi.HWND, home winapi.Rect) {
	if s.closed { return }
	p, ok := s.parked[h]
	if !ok {
		return
	}
	home = onDesktop(home)
	dx, dy := home.Left-p.Home.Left, home.Top-p.Home.Top
	var sx, sy int32
	if winapi.MonitorFromRect(home) != winapi.MonitorFromRect(p.Home) {
		spot := spotFor(home)
		sx, sy = spot.X-p.Spot.X, spot.Y-p.Spot.Y
	}
	for w, q := range s.parked {
		if w == h || q.Owner == h {
			q.Home = q.Home.Offset(dx, dy)
			if sx != 0 || sy != 0 {
				q.Spot = winapi.Point{X: q.Spot.X + sx, Y: q.Spot.Y + sy}
				q.At = time.Now()
				// One home for a peek goes to its new spot as it is
				// lowered.
				if !s.lifted[w] {
					move(w, q.Spot)
				}
			}
			s.parked[w] = q
		}
	}
	s.logf("rehome %x %q to %v", h, winapi.Title(h), home)
	s.save()
}

// Lift puts a parked window and its parked dialogs home for a moment,
// where they stay parked and keep their place in the z-order, until Lower.
// Windows' peek at a window from its taskbar thumbnail shows it where it
// is, so one off the desktop would show nothing.
type homeMove struct {
	h winapi.HWND
	rect winapi.Rect
	at winapi.Point
}

// homes keeps an owner and its parked windows together when moving them home.
func (s *Service) homes(h winapi.HWND) []homeMove {
	root, ok := s.parked[h]
	if !ok { return nil }
	home := onDesktop(root.Home)
	dx, dy := home.Left-root.Home.Left, home.Top-root.Home.Top
	out := []homeMove{{h:h, rect:home, at:winapi.Point{X:home.Left,Y:home.Top}}}
	for w,p := range s.parked {
		if p.Owner == h {
			r := p.Home.Offset(dx,dy)
			out = append(out,homeMove{h:w,rect:r,at:reachable(r)})
		}
	}
	return out
}

func (s *Service) Lift(h winapi.HWND) {
	for _, item := range s.homes(h) {
		p, ok := s.parked[item.h]
		if !ok || s.lifted[item.h] { continue }
		land(item.h,item.at)
		p.At=time.Now()
		s.parked[item.h]=p
		s.lifted[item.h]=true
	}
}

// Lower takes the windows Lift put home back to where they wait.
func (s *Service) Lower() {
	for w := range s.lifted {
		if p, ok := s.parked[w]; ok {
			move(w, p.Spot)
			p.At = time.Now()
			s.parked[w] = p
		}
	}
	clear(s.lifted)
	s.applyEdgeZOrder()
}

// RestoreAll brings every parked window home. It is safe while quitting.
func (s *Service) RestoreAll() {
	pending := make(map[winapi.HWND]entry)
	var homes []homeMove
	seen := map[winapi.HWND]bool{}
	for h,p := range s.parked {
		if p.Owner != 0 { continue }
		for _, item := range s.homes(h) {
			if !seen[item.h] { homes=append(homes,item); seen[item.h]=true }
		}
	}
	for h,p := range s.parked {
		if !seen[h] {
			home:=onDesktop(p.Home)
			homes=append(homes,homeMove{h:h,rect:home,at:reachable(home)})
			seen[h]=true
		}
	}
	for _, item := range homes {
		h:=item.h
		p,ok:=s.parked[h]
		if !ok || !winapi.IsWindow(h) { continue }
		s.invalidateEdgeZ(h)
		home:=item.rect
		s.sendHome(h,item.at)
		winapi.Redraw(h)
		if p.Restore == nil { continue }
		state:=*p.Restore
		if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) { state=relocateRestoreState(state,home) }
		if !s.restoreWindowState(h,state) {
			pending[h]=entry{Handle:uint64(h),HomeX:home.Left,HomeY:home.Top,SpotX:home.Left,SpotY:home.Top,Restore:&state}
		}
	}
	for h, e := range s.restoreOnly {
		if !winapi.IsWindow(h) || e.Restore == nil {
			continue
		}
		r := winapi.WindowRect(h)
		home := onDesktop(winapi.Rect{Left:e.HomeX, Top:e.HomeY, Right:e.HomeX+r.W(), Bottom:e.HomeY+r.H()})
		if r.Left != home.Left || r.Top != home.Top {
			winapi.SetWindowPos(h, 0, home.Left, home.Top, 0, 0,
				winapi.SwpNoSize|winapi.SwpNoZOrder|winapi.SwpNoActivate)
		}
		state := *e.Restore
		if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) {
			state = relocateRestoreState(state, home)
		}
		if !s.restoreWindowState(h, state) {
			e.HomeX, e.HomeY = home.Left, home.Top
			e.SpotX, e.SpotY = home.Left, home.Top
			e.Restore = &state
			pending[h] = e
		} else {
		}
	}
	s.parked = map[winapi.HWND]parked{}
	s.restoreOnly = pending
	clear(s.lifted)
	s.save()
}

// CollectEscaped forgets windows that closed and returns the parked
// windows something else moved back onto the desktop, as Windows does when
// it re-maximizes windows after the work area changes.
func (s *Service) CollectEscaped() []winapi.HWND {
	var escaped []winapi.HWND
	changed := false
	for h, p := range s.parked {
		if !winapi.IsWindow(h) {
			s.invalidateEdgeZ(h)
			delete(s.escaped, h)
			delete(s.parked, h)
			changed = true
			continue
		}
		if s.lifted[h] || time.Since(p.At) < settle {
			continue
		}
		r := winapi.WindowRect(h)
		if (r.Left == p.Spot.X && r.Top == p.Spot.Y) || winapi.IsIconic(h) {
			continue
		}
		if winapi.MostlyOffscreen(r) {
			// Some apps, QQ Music among them, will not leave the desktop and
			// stop at its edge. The window is as parked as it gets: where it
			// stopped is its spot, and its home stays.
			s.logf("parked %x %q moved itself from %v to %v", h, winapi.Title(h), p.Spot, r)
			p.Spot = winapi.Point{X: r.Left, Y: r.Top}
			s.parked[h] = p
			changed = true
			continue
		}
		s.logf("parked %x %q escaped to %v; retaining home=%v restore=%s", h, winapi.Title(h), r, p.Home, restoreModeName(func() RestoreMode { if p.Restore != nil { return p.Restore.Mode }; return 0 }()))
		s.invalidateEdgeZ(h)
		s.escaped[h] = p
		delete(s.parked, h)
		changed = true
		if p.Owner == 0 && winapi.OnAnyMonitor(r) {
			escaped = append(escaped, h)
		}
	}
	for h := range s.escaped {
		if !winapi.IsWindow(h) {
			delete(s.escaped, h)
			changed = true
		}
	}
	if changed {
		s.save()
	}
	return escaped
}

type entry struct {
	Handle       uint64
	HomeX, HomeY int32
	SpotX, SpotY int32
	Restore *RestoreState `json:"restore,omitempty"`
}

// Recover brings back the windows a previous run left parked.
func (s *Service) Recover() {
	restoreJournal(s.journal, true, s)
}

// Rescue brings back every window the journal in dir says is parked, from
// any goroutine and without the Service: the last resort when the thread
// that owns the Service stops answering. It leaves the journal in place.
func Rescue(dir string) int {
	return restoreJournal(filepath.Join(dir, "parked-windows.json"), false, &Service{})
}

// restoreJournal moves the windows a journal lists home, those that are
// still where they were parked or, moved by their app since, still off the
// desktop, and returns how many it moved. Skipping one of those would leave
// it where nobody can reach it: the journal is all that knows its home.
func restoreJournal(path string, removeWhenDone bool, service *Service) int {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err,fs.ErrNotExist) {
			bad:=asideJournal(path)
			log.Printf("stagebar: parking journal unreadable; moved aside to %s: %v",bad,err)
		}
		return 0
	}
	var entries []entry
	if err := json.Unmarshal(data, &entries); err != nil {
		bad:=asideJournal(path)
		log.Printf("stagebar: parking journal invalid; moved aside to %s: %v",bad,err)
		return 0
	}
	n := 0
	var pending []entry
	for _, e := range entries {
		h := winapi.HWND(e.Handle)
		r := at(h)
		if !winapi.IsWindow(h) || (r.Left != e.SpotX || r.Top != e.SpotY) && !winapi.MostlyOffscreen(r) {
			continue
		}
		home := onDesktop(winapi.Rect{Left:e.HomeX, Top:e.HomeY, Right:e.HomeX+r.W(), Bottom:e.HomeY+r.H()})
		if e.Restore == nil || e.Restore.Mode != RestoreModeSnapped {
			place(h, winapi.Point{X:home.Left, Y:home.Top})
		}
		if e.Restore != nil {
			state := *e.Restore
			if !state.Monitor.Empty() && !winapi.OnAnyMonitor(state.Monitor) {
				state = relocateRestoreState(state, home)
			}
			if !service.restoreWindowState(h, state) {
				// The HWND is now home; preserve a mode-only entry for the
				// next recovery attempt rather than discarding its last state.
				e.HomeX, e.HomeY = home.Left, home.Top
				e.SpotX, e.SpotY = home.Left, home.Top
				e.Restore = &state
				pending = append(pending, e)
			}
		}
		winapi.Redraw(h)
		n++
	}
	if len(pending) > 0 {
		if data, err := json.Marshal(pending); err == nil {
			tmp:=path+".tmp"
			if writeSynced(tmp,data,0o644)==nil { _ = os.Rename(tmp,path) }
		}
	} else if removeWhenDone {
		_ = os.Remove(path)
	}
	return n
}

func relocateRestoreState(state RestoreState, home winapi.Rect) RestoreState {
	target := winapi.MonitorInfo(winapi.MonitorFromRect(home))
	sourceWork := state.Work
	if sourceWork.Empty() {
		sourceWork = state.Monitor
	}
	targetWork := target.Work
	if targetWork.Empty() {
		targetWork = target.Monitor
	}
	if state.PlacementValid && !home.Empty() {
		// The current HWND may already have been normalized by the drag loop.
		// Preserve the original restored size from WINDOWPLACEMENT and only
		// relocate its origin to the replacement monitor.
		normal := state.Placement.NormalPosition
		width, height := normal.W(), normal.H()
		if width <= 0 || height <= 0 {
			width, height = home.W(), home.H()
		}
		normal.Left, normal.Top = home.Left, home.Top
		normal.Right, normal.Bottom = normal.Left+width, normal.Top+height
		if !state.ToolWindow {
			normal = normal.Offset(target.Monitor.Left-target.Work.Left, target.Monitor.Top-target.Work.Top)
		}
		state.Placement.NormalPosition = normal
	}
	switch state.Mode {
	case RestoreModeMaximized:
		state.Frame = targetWork
	case RestoreModeSnapped:
		state.Rect = scaleRestoreRect(state.Rect, sourceWork, targetWork)
		state.FrameInsets = scaleRestoreFrameInsets(state, target, sourceWork, targetWork)
	case RestoreModeFullscreen:
		state.Frame = target.Monitor
	}
	state.Work, state.Monitor, state.DPI = target.Work, target.Monitor, target.DPI
	return state
}


func scaleFrameInsets(insets, from, to winapi.Rect) winapi.Rect {
	if from.Empty() || to.Empty() {
		return insets
	}
	sx, sy := float64(to.W())/float64(from.W()), float64(to.H())/float64(from.H())
	return winapi.Rect{
		Left: int32(float64(insets.Left) * sx),
		Top: int32(float64(insets.Top) * sy),
		Right: int32(float64(insets.Right) * sx),
		Bottom: int32(float64(insets.Bottom) * sy),
	}
}

func scaleRestoreFrameInsets(state RestoreState, target winapi.Monitor, sourceWork, targetWork winapi.Rect) winapi.Rect {
	if state.DPI != 0 && target.DPI != 0 {
		return winapi.ScaleFrameInsetsForDPI(state.FrameInsets, state.DPI, target.DPI)
	}
	// Older journals do not contain source DPI. Retain their previous
	// geometry-based fallback rather than silently changing recovery behavior.
	return scaleFrameInsets(state.FrameInsets, sourceWork, targetWork)
}

func scaleRestoreRect(r, from, to winapi.Rect) winapi.Rect {
	if r.Empty() || from.Empty() || to.Empty() {
		return r
	}
	sx, sy := float64(to.W())/float64(from.W()), float64(to.H())/float64(from.H())
	left := to.Left + int32(float64(r.Left-from.Left)*sx)
	top := to.Top + int32(float64(r.Top-from.Top)*sy)
	width := max(int32(1), int32(float64(r.W())*sx))
	height := max(int32(1), int32(float64(r.H())*sy))
	return winapi.Rect{Left: left, Top: top, Right: left + width, Bottom: top + height}
}


// verifyMaximizedPlacement checks the observable native state after
// SetWindowPlacement. A successful API return is not enough: apps can finish
// unwinding a caption-drag loop and overwrite the requested show state.
func (s *Service) verifyMaximizedPlacement(h winapi.HWND, expected winapi.WindowPlacementSnapshot, expectedFrame winapi.Rect) bool {
	actual, valid := winapi.CaptureWindowPlacement(h)
	zoomed := winapi.IsZoomed(h)
	r := winapi.WindowRect(h)
	widthOK := valid && actual.NormalPosition.W() == expected.NormalPosition.W()
	heightOK := valid && actual.NormalPosition.H() == expected.NormalPosition.H()
	// A maximized HWND can still report IsZoomed while its frame remains at
	// the off-screen parking coordinate. Require the live frame to overlap
	// the target monitor instead of treating the show command as sufficient.
	frameOK := false
	if !expectedFrame.Empty() && !r.Empty() {
		cx, cy := r.Left+r.W()/2, r.Top+r.H()/2
		frameOK = cx >= expectedFrame.Left-32 && cx < expectedFrame.Right+32 &&
			cy >= expectedFrame.Top-32 && cy < expectedFrame.Bottom+32
	}
	ok := zoomed && widthOK && heightOK && frameOK
	return ok
}

// snappedNormalPlacement keeps the original restored position available to
// Windows after the visible snapped frame is applied.
func snappedNormalPlacement(snapshot winapi.WindowPlacementSnapshot) winapi.WindowPlacementSnapshot {
	snapshot.ShowCmd = 1 // SW_SHOWNORMAL
	return snapshot
}

// snappedOuterForVisibleFrame converts a desired DWM-visible rectangle to
// the Win32 outer rectangle using insets captured before the window was parked.
// Insets are signed edge deltas: FrameBounds edge minus WindowRect edge.
func snappedOuterForVisibleFrame(target, insets winapi.Rect) winapi.Rect {
	if target.Empty() {
		return winapi.Rect{}
	}
	return winapi.Rect{
		Left: target.Left - insets.Left,
		Top: target.Top - insets.Top,
		Right: target.Right - insets.Right,
		Bottom: target.Bottom - insets.Bottom,
	}
}

// logRestoreTrace records the native state at a card-return boundary. Keep
// this compact and phase-oriented so a single HWND can be followed end-to-end.
func (s *Service) logRestoreTrace(phase string, h winapi.HWND, state RestoreState, result string) {
	r := winapi.WindowRect(h)
	frame := winapi.FrameBounds(h)
	exStyle := winapi.ExStyle(h)
	s.logf("restore-trace phase=%s hwnd=%x mode=%s result=%s valid=%v visible=%v cloaked=%v zoomed=%v exstyle=%08x layered=%v window=%+v frame=%+v target=%+v normal=%+v show_cmd=%d",
		phase, h, restoreModeName(state.Mode), result, winapi.IsWindow(h),
		winapi.IsWindowVisible(h), winapi.IsCloaked(h), winapi.IsZoomed(h),
		exStyle, exStyle&winapi.WsExLayered != 0,
		r, frame, state.Rect, state.Placement.NormalPosition, state.Placement.ShowCmd)
}

func (s *Service) restoreWindowState(h winapi.HWND, state RestoreState) bool {
	s.logRestoreTrace("restore-enter", h, state, "begin")
	if !winapi.IsWindow(h) || state.Mode == 0 {
		s.logRestoreTrace("restore-exit", h, state, "invalid-hwnd-or-mode")
		return false
	}

	placement := state.Placement
	switch state.Mode {
	case RestoreModeMaximized:
		if !state.PlacementValid || placement.NormalPosition.Empty() {
			s.logRestoreTrace("maximized-restore-failed", h, state, "missing-original-window-placement")
			return false
		}
		// A caption-dragged maximized HWND can remain IsZoomed while its
		// physical frame is parked off-screen. Re-applying SW_SHOWMAXIMIZED
		// alone is then a no-op for geometry on some windows: Windows keeps the
		// old maximized frame. First ask Windows to apply the saved normal
		// placement, then maximize from that on-screen normal position. Suppress
		// composition during both native transitions when the window supports
		// DWM cloaking or temporary uniform alpha.
		wasCloaked := winapi.IsCloaked(h)
		cloakedByUs := false
		temporaryAlpha := false
		if !wasCloaked {
			// DWM can reject DWMWA_CLOAK for an HWND in a native
			// maximize/drag transition. Fall back to a temporary uniform
			// alpha on ordinary (non-layered) windows so the normal-to-maximized
			// placement transition is not exposed. Both suppressors are
			// best-effort and must never block restoring the real geometry.
			cloakedByUs = winapi.SetCloaked(h, true)
			if !cloakedByUs {
				s.logRestoreTrace("maximized-cloak-unavailable", h, state, "try-temporary-alpha")
				temporaryAlpha = winapi.SetTemporaryWindowAlpha(h, 0)
				if !temporaryAlpha {
					s.logRestoreTrace("maximized-visual-suppression-unavailable", h, state, "continue-without-suppression")
				}
			}
		}
		revealed := false
		defer func() {
			if temporaryAlpha {
				winapi.RestoreTemporaryWindowAlpha(h)
				winapi.DwmFlush()
			}
			if cloakedByUs && !revealed {
				winapi.SetCloaked(h, false)
				winapi.DwmFlush()
			}
		}()
		normalPlacement := placement
		normalPlacement.ShowCmd = 1 // SW_SHOWNORMAL
		s.logRestoreTrace("maximized-before-placement", h, state, fmt.Sprintf("apply-normal-placement cloak=%v alpha=%v", cloakedByUs || wasCloaked, temporaryAlpha))
		if !winapi.SetWindowPlacementSnapshot(h, normalPlacement) {
			s.logRestoreTrace("maximized-normal-placement-failed", h, state, "SetWindowPlacement=false")
			return false
		}
		s.logRestoreTrace("maximized-normal-placement-applied", h, state, "before-maximize-request")
		// Do not flush DWM between the normal and maximized placements.
		// A flush here explicitly presents the transient restored-size frame
		// when neither cloak nor layered alpha actually suppresses composition.
		// Queue the maximize request immediately, then wait for the final frame.
		placement.ShowCmd = 3 // SW_SHOWMAXIMIZED
		if !winapi.SetWindowPlacementSnapshot(h, placement) {
			s.logRestoreTrace("maximized-placement-failed", h, state, "SetWindowPlacement=false")
			return false
		}
		s.logRestoreTrace("maximized-request-applied", h, state, "waiting-for-native-frame")
		// SetWindowPlacement can return before the target thread has completed
		// the maximize position change. Wait for the real frame, not merely
		// IsZoomed/ShowCmd, while the HWND remains cloaked.
		deadline := time.Now().Add(180 * time.Millisecond)
		verified := false
		sample := 0
		for {
			winapi.DwmFlush()
			sample++
			verified = s.verifyMaximizedPlacement(h, placement, state.Frame)
			// Sample every native verification pass. The earlier boundary-only
			// trace could prove the final geometry but could not show whether
			// the HWND briefly occupied an intermediate rectangle.
			if sample == 1 || verified || !time.Now().Before(deadline) {
				s.logRestoreTrace("maximized-frame-sample", h, state,
					fmt.Sprintf("sample=%d verified=%v alpha=%v cloak=%v", sample, verified, temporaryAlpha, winapi.IsCloaked(h)))
			}
			if verified {
				break
			}
			if !time.Now().Before(deadline) {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if !verified {
			s.logRestoreTrace("maximized-placement-unverified", h, state, "native-maximize-frame-did-not-reach-target")
			return false
		}
		if temporaryAlpha {
			s.logRestoreTrace("maximized-before-alpha-restore", h, state, "final-frame-verified")
			winapi.RestoreTemporaryWindowAlpha(h)
			winapi.DwmFlush()
			temporaryAlpha = false
			s.logRestoreTrace("maximized-after-alpha-restore", h, state, "revealed")
		}
		if cloakedByUs {
			if !winapi.SetCloaked(h, false) {
				s.logRestoreTrace("maximized-uncloak-failed", h, state, "cannot-reveal-restored-window")
				return false
			}
			winapi.DwmFlush()
		}
		revealed = true
		winapi.Redraw(h)
		s.logRestoreTrace("maximized-restored", h, state, "success")
		return true

	case RestoreModeSnapped:
		if state.Rect.Empty() {
			return false
		}
		// SetWindowPlacement must update NormalPosition for the next
		// title-bar maximize/restore cycle, but it also moves the live HWND to
		// that normal rectangle. Suppress composition, then reveal only after
		// the exact snapped outer rectangle has been applied.
		// DWM cloak is preferred because it does not change the HWND's
		// extended styles and also works for already-layered Snap Assist
		// windows. Some ordinary windows reject DWMWA_CLOAK during restore;
		// for those non-layered HWNDs, retain the previously working
		// temporary-alpha fallback so SetWindowPlacement cannot expose the
		// intermediate normal-size frame.
		wasCloaked := winapi.IsCloaked(h)
		temporaryCloak := false
		temporaryAlpha := false
		if state.PlacementValid {
			if !wasCloaked {
				temporaryCloak = winapi.SetCloaked(h, true)
				if !temporaryCloak && winapi.ExStyle(h)&winapi.WsExLayered == 0 {
					temporaryAlpha = winapi.SetTemporaryWindowAlpha(h, 0)
				}
			}
			s.logRestoreTrace("snap-visual-suppression", h, state,
				fmt.Sprintf("was_cloaked=%v temporary_cloak=%v temporary_alpha=%v", wasCloaked, temporaryCloak, temporaryAlpha))
			if !wasCloaked && !temporaryCloak && !temporaryAlpha {
				s.logRestoreTrace("snap-visual-suppression-unavailable", h, state, "defer-native-placement-to-avoid-visible-intermediate-frame")
				return false
			}
			if !winapi.SetWindowPlacementSnapshot(h, snappedNormalPlacement(placement)) {
				s.logRestoreTrace("snap-placement-failed", h, state, "SetWindowPlacement=false")
				if temporaryAlpha {
					winapi.RestoreTemporaryWindowAlpha(h)
					winapi.DwmFlush()
				}
				if temporaryCloak {
					winapi.DwmFlush()
					winapi.SetCloaked(h, false)
					winapi.DwmFlush()
				}
				return false
			}
			s.logRestoreTrace("snap-placement-applied", h, state, "SetWindowPlacement=true")
		}

		insets := state.FrameInsets
		if insets == (winapi.Rect{}) {
			// Backward compatibility for journals written before FrameInsets
			// existed. The parked HWND retains its non-client frame geometry.
			window, frame := winapi.WindowRect(h), winapi.FrameBounds(h)
			if !window.Empty() && !frame.Empty() {
				insets = winapi.Rect{
					Left: frame.Left - window.Left,
					Top: frame.Top - window.Top,
					Right: frame.Right - window.Right,
					Bottom: frame.Bottom - window.Bottom,
				}
			}
		}
		outer := snappedOuterForVisibleFrame(state.Rect, insets)
		flags := uint32(winapi.SwpNoZOrder | winapi.SwpNoActivate | winapi.SwpShowWindow)
		s.logRestoreTrace("snap-before-setpos", h, state, fmt.Sprintf("outer=%+v insets=%+v flags=%#x", outer, insets, flags))
		if !winapi.SetWindowPos(h, 0, outer.Left, outer.Top, outer.W(), outer.H(), flags) {
			s.logRestoreTrace("snap-setpos-failed", h, state, fmt.Sprintf("outer=%+v", outer))
			if temporaryAlpha {
				winapi.RestoreTemporaryWindowAlpha(h)
				winapi.DwmFlush()
			}
			if temporaryCloak {
				winapi.DwmFlush()
				winapi.SetCloaked(h, false)
				winapi.DwmFlush()
			}
			return false
		}
		if temporaryAlpha {
			winapi.DwmFlush()
			winapi.RestoreTemporaryWindowAlpha(h)
			winapi.DwmFlush()
		}
		if temporaryCloak {
			winapi.DwmFlush()
			if !winapi.SetCloaked(h, false) {
				s.logRestoreTrace("snap-uncloak-failed", h, state, "SetCloaked=false")
				return false
			}
			winapi.DwmFlush()
		}
		winapi.Redraw(h)
		s.logRestoreTrace("snap-restored", h, state, "success")
		return true

	case RestoreModeFullscreen:
		if state.Frame.Empty() {
			return false
		}
		return winapi.SetWindowPos(h, 0, state.Frame.Left, state.Frame.Top, state.Frame.W(), state.Frame.H(),
			winapi.SwpNoZOrder|winapi.SwpNoActivate|winapi.SwpFrameChanged|winapi.SwpShowWindow)
	}
	return false
}

// onDesktop returns where a window can go back to: its home, or, for a
// home the displays hardly show, the nearest place they show it whole. A
// home on a display that has gone since moves to the primary one.
func onDesktop(home winapi.Rect) winapi.Rect {
	switch {
	case !winapi.OnAnyMonitor(home):
		return centerOnPrimary(home)
	case winapi.MostlyOffscreen(home):
		return winapi.FitOnScreen(home)
	}
	return home
}

func centerOnPrimary(r winapi.Rect) winapi.Rect {
	mons := winapi.Monitors()
	if len(mons) == 0 {
		return r
	}
	w := mons[0].Work
	x := w.Left + max(0, (w.W()-r.W())/2)
	y := w.Top + max(0, (w.H()-r.H())/2)
	return winapi.Rect{Left: x, Top: y, Right: x + r.W(), Bottom: y + r.H()}
}

// parkOne moves a window using the regular asynchronous positioning.
func (s *Service) parkOne(h, owner winapi.HWND, place func(r winapi.Rect) (home winapi.Rect, spot winapi.Point)) bool {
	return s.parkOneUsing(h, owner, place, move)
}

func (s *Service) parkOneUsing(h, owner winapi.HWND, place func(r winapi.Rect) (home winapi.Rect, spot winapi.Point), mover func(winapi.HWND, winapi.Point) bool) bool {
	if !winapi.IsWindow(h) || winapi.IsIconic(h) {
		s.logf("park %x %q refused: minimized or gone", h, winapi.Title(h))
		return false
	}
	r := winapi.WindowRect(h)
	// Parking a window that is already off the desktop would make the
	// parking spot its home, and it could never come back.
	if r.Empty() || !winapi.OnAnyMonitor(r) {
		s.logf("park %x %q refused: off the desktop at %v", h, winapi.Title(h), r)
		return false
	}
	home, spot := place(r)
	previous, escaped := s.escaped[h]
	if escaped && !previous.Home.Empty() {
		// Windows may temporarily restore/maximize a parked HWND (for example
		// after a title-bar double-click). Its live rectangle is then a transient
		// frame, not a new user home. Repark at a spot derived from the live size,
		// but retain the pre-escape home and native restore transaction.
		home = previous.Home
	}
	if !mover(h, spot) {
		return false
	}
	p := preserveEscapedParking(parked{Home: home, Spot: spot, Owner: owner, At: time.Now()}, previous, escaped)
	s.parked[h] = p
	if escaped {
		delete(s.escaped, h)
	}
	s.logf("park %x %q from %v home %v spot %v owner %x preserved_escape=%v restore=%s", h, winapi.Title(h), r, home, spot, owner, escaped, restoreModeName(func() RestoreMode { if p.Restore != nil { return p.Restore.Mode }; return 0 }()))
	return true
}

// preserveEscapedParking keeps the pre-escape return transaction while using
// the newly calculated parking spot for the live window dimensions.
func preserveEscapedParking(current, previous parked, escaped bool) parked {
	if !escaped || previous.Home.Empty() {
		return current
	}
	current.Home = previous.Home
	if previous.Restore != nil {
		state := *previous.Restore
		current.Restore = &state
	}
	return current
}

// alone places a window parked on its own. One the displays hardly show,
// as one that stopped at the edge the last time it was parked, comes back
// where they show it whole.
func alone(r winapi.Rect) (winapi.Rect, winapi.Point) {
	home := onDesktop(r)
	return home, spotFor(home)
}

// edgeSpot places a window against one edge while leaving exactly two
// physical pixels visible. Keeping the window on its original display avoids
// per-monitor DPI changes while it is parked.
func edgeSpot(home, display winapi.Rect, right bool) winapi.Point {
	x := display.Left - home.W() + 2
	if right {
		x = display.Right - 2
	}
	return winapi.Point{X: x, Y: home.Top}
}

// spotFor picks a place off the desktop whose nearest display is still
// the window's own, so that apps aware of per-monitor DPI never rescale.
func spotFor(home winapi.Rect) winapi.Point {
	desk := winapi.VirtualScreen()
	mon := winapi.MonitorFromRect(home)
	candidates := []winapi.Point{
		{X: desk.Right + gap, Y: home.Top},
		{X: desk.Left - home.W() - gap, Y: home.Top},
		{X: home.Left, Y: desk.Bottom + gap},
		{X: home.Left, Y: desk.Top - home.H() - gap},
	}
	for _, p := range candidates {
		if winapi.MonitorFromRect(winapi.Rect{Left: p.X, Top: p.Y, Right: p.X + home.W(), Bottom: p.Y + home.H()}) == mon {
			return p
		}
	}
	return candidates[0]
}

// move takes a window to p, keeping its place in the z-order.
func move(h winapi.HWND, p winapi.Point) bool {
	return winapi.SetWindowPos(h, 0, p.X, p.Y, 0, 0, moveFlags)
}

func moveImmediate(h winapi.HWND, p winapi.Point) bool {
	flags := uint32(moveFlags &^ winapi.SwpAsyncWindowPos)
	return winapi.SetWindowPos(h, 0, p.X, p.Y, 0, 0, flags)
}

// land is move for a window coming back onto the desktop (homeFlags).
func land(h winapi.HWND, p winapi.Point) bool {
	return winapi.SetWindowPos(h, 0, p.X, p.Y, 0, 0, homeFlags)
}
func (s *Service) save() {
	if len(s.parked) == 0 && len(s.escaped) == 0 && len(s.restoreOnly) == 0 {
		_ = os.Remove(s.journal)
		return
	}
	entries := make([]entry, 0, len(s.parked)+len(s.escaped)+len(s.restoreOnly))
	for h, p := range s.parked {
		entries = append(entries, entry{
			Handle: uint64(h), HomeX: p.Home.Left, HomeY: p.Home.Top,
			SpotX: p.Spot.X, SpotY: p.Spot.Y, Restore: p.Restore,
		})
	}
	for h, p := range s.escaped {
		if _, parked := s.parked[h]; !parked {
			entries = append(entries, entry{
				Handle: uint64(h), HomeX: p.Home.Left, HomeY: p.Home.Top,
				SpotX: p.Spot.X, SpotY: p.Spot.Y, Restore: p.Restore,
			})
		}
	}
	for h, e := range s.restoreOnly {
		_, parked := s.parked[h]
		_, escaped := s.escaped[h]
		if !parked && !escaped {
			entries = append(entries, e)
		}
	}
	data, err := json.Marshal(entries)
	if err != nil { s.logf("parking journal: encode: %v",err); return }
	if err := os.MkdirAll(filepath.Dir(s.journal),0o755); err != nil { s.logf("parking journal: mkdir: %v",err); return }
	tmp:=s.journal+".tmp"
	if err:=writeSynced(tmp,data,0o644); err != nil { s.logf("parking journal: write: %v",err); return }
	if err:=os.Rename(tmp,s.journal); err != nil { s.logf("parking journal: replace: %v",err); _=os.Remove(tmp) }
}

func writeSynced(path string,data []byte,mode fs.FileMode) error {
	f,err:=os.OpenFile(path,os.O_CREATE|os.O_TRUNC|os.O_WRONLY,mode)
	if err!=nil{return err}
	_,err=f.Write(data)
	if err==nil{err=f.Sync()}
	closeErr:=f.Close()
	if err!=nil{return err}
	return closeErr
}

func asideJournal(path string) string {
	bad:=path+".bad"
	if _,err:=os.Stat(bad);err==nil{bad=fmt.Sprintf("%s.bad.%d",path,time.Now().UnixNano())}
	if err:=os.Rename(path,bad);err==nil{return bad}
	if data,err:=os.ReadFile(path);err==nil{_ = os.WriteFile(bad,data,0o600)}
	return bad
}
