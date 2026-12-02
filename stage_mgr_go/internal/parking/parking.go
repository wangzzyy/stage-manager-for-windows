//go:build windows

// Package parking moves inactive windows onto a dedicated Parsec virtual display.
// Unlike minimizing, a parked window keeps its size and state and returns
// at once, without the app laying it out again. Every move is written to a
// journal, so that windows come back after Stage Manager ends unexpectedly.
package parking

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/e1roy/stage_manager_for_windows/internal/vdd"
)

const (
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

type parked struct {
	Home  winapi.Rect  // the window rectangle it had on the desktop
	Spot  winapi.Point // where it waits
	Owner    winapi.HWND // the window it went with, for a dialog
	VDDIndex int         // Parsec driver index used by this window
	At       time.Time
}

// Service parks and unparks windows. Use it from one goroutine.
type Service struct {
	vdd     *vdd.Service
	pool    *displayPool
	vddErr  error
	parked  map[winapi.HWND]parked
	journal string
	lifted  map[winapi.HWND]bool // parked windows home for a moment, see Lift
	homing  map[winapi.HWND]homing
	lastExclusiveSweep time.Time
	// Logf, when set, is told where windows go, for debug runs.
	Logf func(format string, args ...any)
}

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
	driver, err := vdd.OpenPool()
	return &Service{vdd: driver, pool: newDisplayPool(driver), vddErr: err, parked: map[winapi.HWND]parked{}, lifted: map[winapi.HWND]bool{}, homing: map[winapi.HWND]homing{}, journal: filepath.Join(dir, "parked-windows.json")}
}

// Close stops the VDD keep-alive and removes its virtual monitor after all
// parked windows have been restored.
func (s *Service) DriverError() error { return s.vddErr }

func (s *Service) Close() error {
	if s.vdd == nil { return nil }
	if s.pool != nil { _ = s.pool.close() }
	err := s.vdd.Close()
	s.vdd = nil
	return err
}

// EnforceExclusive moves windows owned by other processes off every Parsec VDD.
// Parked windows are explicitly whitelisted; merely being on a VDD is not
// enough to be considered managed by Stage Manager.
func (s *Service) EnforceExclusive() {
	if s == nil || s.vdd == nil || time.Since(s.lastExclusiveSweep) < 750*time.Millisecond {
		return
	}
	s.lastExclusiveSweep = time.Now()
	vdds := winapi.ParsecMonitors()
	if len(vdds) == 0 {
		return
	}
	pid := uint32(os.Getpid())
	winapi.EnumWindows(func(h winapi.HWND) bool {
		if !winapi.IsWindow(h) || !winapi.IsWindowVisible(h) || s.IsParked(h) {
			return true
		}
		ownerPID, _ := winapi.ProcessID(h)
		if ownerPID == 0 || ownerPID == pid {
			return true
		}
		r := at(h)
		if r.Empty() {
			return true
		}
		for _, m := range vdds {
			if !m.Monitor.Intersects(r) {
				continue
			}
			destination := nearestPhysicalMonitor(r)
			if destination.Handle == 0 {
				return true
			}
			fitted := winapi.FitInto(r, destination.Handle)
			point := winapi.Point{X: fitted.Left, Y: fitted.Top}
			if winapi.IsIconic(h) {
				winapi.MoveRestored(h, point)
			} else if !land(h, point) {
				s.logf("exclusive: could not move foreign window %x pid %d from Parsec VDD", h, ownerPID)
			} else {
				s.logf("exclusive: moved foreign window %x pid %d off Parsec VDD to %v", h, ownerPID, point)
			}
			break
		}
		return true
	})
}

// nearestPhysicalMonitor chooses the physical display nearest to r. It
// deliberately does not use MonitorFromRect: Windows may choose the VDD
// itself, which would send an unwanted window straight back to the VDD.
func nearestPhysicalMonitor(r winapi.Rect) winapi.Monitor {
	mons := winapi.Monitors()
	if len(mons) == 0 {
		return winapi.Monitor{}
	}
	cx, cy := int64(r.Left+r.Right)/2, int64(r.Top+r.Bottom)/2
	best := mons[0]
	var bestDistance int64 = -1
	for _, m := range mons {
		var dx, dy int64
		if cx < int64(m.Monitor.Left) {
			dx = int64(m.Monitor.Left) - cx
		} else if cx >= int64(m.Monitor.Right) {
			dx = cx - int64(m.Monitor.Right) + 1
		}
		if cy < int64(m.Monitor.Top) {
			dy = int64(m.Monitor.Top) - cy
		} else if cy >= int64(m.Monitor.Bottom) {
			dy = cy - int64(m.Monitor.Bottom) + 1
		}
		distance := dx*dx + dy*dy
		if bestDistance < 0 || distance < bestDistance {
			best, bestDistance = m, distance
		}
	}
	return best
}


// IsParked reports whether a window is parked.
func (s *Service) IsParked(h winapi.HWND) bool { _, ok := s.parked[h]; return ok }

// Home returns where a parked window goes back to.
func (s *Service) Home(h winapi.HWND) (winapi.Rect, bool) {
	p, ok := s.parked[h]
	return p.Home, ok
}

// Count is how many windows are parked.
func (s *Service) Count() int { return len(s.parked) }

// Park moves a window and its owned dialogs onto the Parsec parking display.
func (s *Service) Park(h winapi.HWND) bool { return s.vdd != nil && s.park(h, move) }

// ParkImmediate parks synchronously. Use when a window is being converted
// from a native drag: async positioning can race with the drag loop and leave
// the real window visible at its former position after the card has landed.
func (s *Service) ParkImmediate(h winapi.HWND) bool { return s.vdd != nil && s.park(h, moveImmediate) }

// ParkImmediateFrom parks synchronously using the window rectangle sampled
// before a native move loop is cancelled. That loop can restore its starting
// rectangle as it exits; sampling WindowRect afterwards would then both add
// latency before moving the window and record the wrong place as its home.
func (s *Service) ParkImmediateFrom(h winapi.HWND, from winapi.Rect) bool {
	if s.vdd == nil || s.pool == nil || s.IsParked(h) || !winapi.IsWindow(h) || winapi.IsIconic(h) ||
		from.Empty() || !winapi.OnAnyMonitor(from) {
		return false
	}
	home := onDesktop(from)
	source := winapi.MonitorInfo(winapi.MonitorFromRect(home))
	slot, err := s.pool.acquire(source)
	if err != nil {
		s.logf("park %x %q refused: no matching Parsec display: %v", h, winapi.Title(h), err)
		return false
	}
	spot := s.spotForMonitor(home, slot.Monitor, slot.Index)
	if !moveImmediate(h, spot) {
		s.pool.release(slot.Index)
		return false
	}
	s.parked[h] = parked{Home: home, Spot: spot, VDDIndex: slot.Index, At: time.Now()}
	s.logf("park %x %q from %v home %v spot %v owner %x", h, winapi.Title(h), from, home, spot, 0)
	dx, dy := spot.X-from.Left, spot.Y-from.Top
	shiftX, shiftY := home.Left-from.Left, home.Top-from.Top
	along := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		if at := r.Offset(dx, dy); !winapi.OnParsecMonitor(at) {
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
	if s.vdd == nil || s.IsParked(h) {
		return false
	}
	from := winapi.WindowRect(h)
	if !s.parkOneUsing(h, 0, alone, mover) {
		return false
	}
	// The windows it owns, the shadow some apps draw it in among them, wait
	// and come back where they are from it.
	root := s.parked[h]
	dx, dy := root.Spot.X-from.Left, root.Spot.Y-from.Top
	shiftX, shiftY := root.Home.Left-from.Left, root.Home.Top-from.Top
	along := func(r winapi.Rect) (winapi.Rect, winapi.Point) {
		if at := r.Offset(dx, dy); !winapi.OnParsecMonitor(at) {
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
	s.save()
	return true
}

// Unpark brings windows and their parked dialogs home, above other
// windows, the first in front.
func (s *Service) Unpark(hs ...winapi.HWND) { s.UnparkUnder(0, hs...) }

// UnparkUnder is Unpark with a window to keep above the ones coming home:
// front, if it is not 0, is raised last in the same order, so that the
// windows it stays over do not come home on top of it. Raised apart, the
// two would race: the raise asked for first may land after the other.
func (s *Service) UnparkUnder(front winapi.HWND, hs ...winapi.HWND) {
	var home []winapi.HWND
	for _, h := range hs {
		if s.unpark(h) {
			home = append(home, h)
		}
	}
	if len(home) == 0 {
		return
	}
	s.save()
	if front != 0 {
		home = append([]winapi.HWND{front}, home...)
	}
	raise(home)
}

func (s *Service) unpark(h winapi.HWND) bool {
	root, ok := s.parked[h]
	if !ok {
		return false
	}
	home := onDesktop(root.Home)
	shiftX, shiftY := home.Left-root.Home.Left, home.Top-root.Home.Top
	var release []int
	for w, p := range s.parked {
		if w == h || p.Owner == h {
			delete(s.parked, w)
			s.sendHome(w, reachable(p.Home.Offset(shiftX, shiftY)))
			release = append(release, p.VDDIndex)
		}
	}
	// A dialog opened while its owner was parked was placed next to the
	// parked window: bring it along before any now-unused VDD is removed.
	dx, dy := home.Left-root.Spot.X, home.Top-root.Spot.Y
	for _, o := range catalog.OwnedWindows(h) {
		if r := winapi.WindowRect(o); winapi.MostlyOffscreen(r) {
			s.sendHome(o, reachable(r.Offset(dx, dy)))
		}
	}
	for _, index := range release {
		s.pool.release(index)
	}
	return true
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
	place(h, p)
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
func place(h winapi.HWND, p winapi.Point) {
	if winapi.IsIconic(h) {
		winapi.MoveRestored(h, p)
		return
	}
	land(h, p)
	// Parking uses SWP_NOREDRAW to preserve the last composed frame while
	// windows are off-screen. Invalidate on return so apps that discarded
	// their surface while hidden repaint without waiting for pointer input.
	winapi.Redraw(h)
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
func raise(hs []winapi.HWND) {
	const flags = winapi.SwpNoMove | winapi.SwpNoSize | winapi.SwpNoActivate | winapi.SwpNoRedraw
	gen := raising.Add(1)
	go func() {
		raiseOrder.Lock()
		defer raiseOrder.Unlock()
		// A newer raise was asked for since, whose order is the one that
		// counts: this one would only flash its windows above before it.
		if raising.Load() != gen {
			return
		}
		for _, h := range slices.Backward(hs) {
			if winapi.IsHung(h) || !winapi.SetWindowPos(h, winapi.HwndTop, 0, 0, 0, 0, flags) {
				winapi.SetWindowPos(h, winapi.HwndTop, 0, 0, 0, 0, flags|winapi.SwpAsyncWindowPos)
			}
		}
	}()
}

// Rehome changes where a parked window goes back to, and moves the homes
// of its parked dialogs along. A home on another display moves the window
// to wait by that one instead, so that it takes that display's DPI while
// out of sight rather than rescale as it lands.
func (s *Service) Rehome(h winapi.HWND, home winapi.Rect) {
	root, ok := s.parked[h]
	if !ok { return }
	home = onDesktop(home)
	dx, dy := home.Left-root.Home.Left, home.Top-root.Home.Top
	for w, q := range s.parked {
		if w != h && q.Owner != h { continue }
		q.Home = q.Home.Offset(dx, dy)
		source := winapi.MonitorInfo(winapi.MonitorFromRect(q.Home))
		slot, err := s.pool.acquire(source)
		if err != nil {
			s.logf("rehome %x: cannot acquire matching Parsec display: %v", w, err)
			continue
		}
		spot := s.spotForMonitor(q.Home, slot.Monitor, slot.Index)
		oldIndex := q.VDDIndex
		q.VDDIndex = slot.Index
		q.Spot = spot
		q.At = time.Now()
		s.parked[w] = q
		if !s.lifted[w] { move(w, q.Spot) }
		// Keep the old monitor alive until the window has moved to the new one.
		s.pool.release(oldIndex)
	}
	s.logf("rehome %x %q to %v", h, winapi.Title(h), home)
	s.save()
}

// Lift puts a parked window and its parked dialogs home for a moment,
// where they stay parked and keep their place in the z-order, until Lower.
// Windows' peek at a window from its taskbar thumbnail shows it where it
// is, so one off the desktop would show nothing.
func (s *Service) Lift(h winapi.HWND) {
	root, ok := s.parked[h]
	if !ok {
		return
	}
	home := onDesktop(root.Home)
	dx, dy := home.Left-root.Home.Left, home.Top-root.Home.Top
	for w, p := range s.parked {
		if (w == h || p.Owner == h) && !s.lifted[w] {
			land(w, winapi.Point{X: p.Home.Left + dx, Y: p.Home.Top + dy})
			p.At = time.Now()
			s.parked[w] = p
			s.lifted[w] = true
		}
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
}

// RestoreAll brings every parked window home. It is safe while quitting.
func (s *Service) RestoreAll() {
	for h, p := range s.parked {
		if winapi.IsWindow(h) {
			home := onDesktop(p.Home)
			s.sendHome(h, winapi.Point{X: home.Left, Y: home.Top})
			winapi.Redraw(h)
		}
	}
	for _, p := range s.parked {
		s.pool.release(p.VDDIndex)
	}
	s.parked = map[winapi.HWND]parked{}
	clear(s.lifted)
	s.save()
}

// CollectEscaped forgets closed windows and returns parked windows that
// have been moved back onto a physical display by another component.
func (s *Service) CollectEscaped() []winapi.HWND {
	var escaped []winapi.HWND
	changed := false
	for h, p := range s.parked {
		if !winapi.IsWindow(h) {
			delete(s.parked, h)
			s.pool.release(p.VDDIndex)
			changed = true
			continue
		}
		if time.Since(p.At) < settle {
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
		s.logf("parked %x %q escaped to %v", h, winapi.Title(h), r)
		delete(s.parked, h)
		s.pool.release(p.VDDIndex)
		changed = true
		if p.Owner == 0 && winapi.OnAnyMonitor(r) {
			escaped = append(escaped, h)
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
}

// Recover brings back the windows a previous run left parked.
func (s *Service) Recover() {
	restoreJournal(s.journal)
	os.Remove(s.journal)
}

// Rescue brings back every window the journal in dir says is parked, from
// any goroutine and without the Service: the last resort when the thread
// that owns the Service stops answering. It leaves the journal in place.
func Rescue(dir string) int {
	return restoreJournal(filepath.Join(dir, "parked-windows.json"))
}

// restoreJournal moves the windows a journal lists home, those that are
// still where they were parked or, moved by their app since, still off the
// desktop, and returns how many it moved. Skipping one of those would leave
// it where nobody can reach it: the journal is all that knows its home.
func restoreJournal(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var entries []entry
	if json.Unmarshal(data, &entries) != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		h := winapi.HWND(e.Handle)
		r := at(h)
		if !winapi.IsWindow(h) || (r.Left != e.SpotX || r.Top != e.SpotY) && !winapi.MostlyOffscreen(r) {
			continue
		}
		home := onDesktop(winapi.Rect{Left: e.HomeX, Top: e.HomeY, Right: e.HomeX + r.W(), Bottom: e.HomeY + r.H()})
		place(h, winapi.Point{X: home.Left, Y: home.Top})
		winapi.Redraw(h)
		n++
	}
	return n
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
	if s.vdd == nil || s.pool == nil || !winapi.IsWindow(h) || winapi.IsIconic(h) {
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
	home, _ := place(r)
	source := winapi.MonitorInfo(winapi.MonitorFromRect(home))
	slot, err := s.pool.acquire(source)
	if err != nil {
		s.logf("park %x %q refused: no matching Parsec display: %v", h, winapi.Title(h), err)
		return false
	}
	spot := s.spotForMonitor(home, slot.Monitor, slot.Index)
	if !mover(h, spot) {
		s.pool.release(slot.Index)
		return false
	}
	s.parked[h] = parked{Home: home, Spot: spot, Owner: owner, VDDIndex: slot.Index, At: time.Now()}
	s.logf("park %x %q from %v home %v spot %v owner %x", h, winapi.Title(h), r, home, spot, owner)
	return true
}

// alone places a window parked on its own. One the displays hardly show,
// as one that stopped at the edge the last time it was parked, comes back
// where they show it whole.
func alone(r winapi.Rect) (winapi.Rect, winapi.Point) {
	return onDesktop(r), winapi.Point{}
}

// spotForMonitor preserves the window's offset within its source monitor,
// fitting it inside the configuration-matched Parsec virtual monitor.
func (s *Service) spotForMonitor(home winapi.Rect, vddMonitor winapi.Monitor, vddIndex int) winapi.Point {
	homeMonitor := winapi.MonitorInfo(winapi.MonitorFromRect(home))
	x := vddMonitor.Work.Left + home.Left - homeMonitor.Work.Left
	y := vddMonitor.Work.Top + home.Top - homeMonitor.Work.Top
	base := winapi.Rect{Left:x, Top:y, Right:x+home.W(), Bottom:y+home.H()}
	base = winapi.FitInto(base, vddMonitor.Handle)
	return s.spreadSpot(base, home.W(), home.H(), vddIndex, vddMonitor)
}

// spreadSpot searches the virtual work area for a position that avoids
// complete overlap with any other parked window. It keeps each window's
// original size and prefers the source-relative position when available.
func (s *Service) spreadSpot(base winapi.Rect, width, height int32, vddIndex int, monitor winapi.Monitor) winapi.Point {
	work := monitor.Work
	maxX, maxY := work.Right-width, work.Bottom-height
	if maxX < work.Left { maxX = work.Left }
	if maxY < work.Top { maxY = work.Top }
	clamp := func(v, lo, hi int32) int32 { return min(max(v, lo), hi) }
	baseX, baseY := clamp(base.Left, work.Left, maxX), clamp(base.Top, work.Top, maxY)
	const step int32 = 64
	xs, ys := []int32{baseX}, []int32{baseY}
	for x := work.Left; x <= maxX; x += step { if x != baseX { xs = append(xs, x) } }
	if xs[len(xs)-1] != maxX { xs = append(xs, maxX) }
	for y := work.Top; y <= maxY; y += step { if y != baseY { ys = append(ys, y) } }
	if ys[len(ys)-1] != maxY { ys = append(ys, maxY) }

	occupied := make([]winapi.Rect, 0, len(s.parked))
	for h, p := range s.parked {
		if p.VDDIndex != vddIndex || !winapi.IsWindow(h) { continue }
		r := at(h)
		if !r.Empty() { occupied = append(occupied, r) }
	}
	best := winapi.Point{X:baseX, Y:baseY}
	bestContainment, bestOverlap, bestDistance := int64(1<<60), int64(1<<60), int64(1<<60)
	for _, y := range ys {
		for _, x := range xs {
			candidate := winapi.Rect{Left:x, Top:y, Right:x+width, Bottom:y+height}
			var containment, overlap int64
			for _, other := range occupied {
				if containsRect(candidate, other) || containsRect(other, candidate) { containment++ }
				if candidate.Intersects(other) {
					left, top := max(candidate.Left, other.Left), max(candidate.Top, other.Top)
					right, bottom := min(candidate.Right, other.Right), min(candidate.Bottom, other.Bottom)
					overlap += int64(right-left) * int64(bottom-top)
				}
			}
			dx, dy := int64(x-baseX), int64(y-baseY)
			distance := dx*dx + dy*dy
			if containment < bestContainment || containment == bestContainment && (overlap < bestOverlap || overlap == bestOverlap && distance < bestDistance) {
				best = winapi.Point{X:x, Y:y}
				bestContainment, bestOverlap, bestDistance = containment, overlap, distance
				if containment == 0 && overlap == 0 { return best }
			}
		}
	}
	return best
}

func containsRect(outer, inner winapi.Rect) bool {
	return outer.Left <= inner.Left && outer.Top <= inner.Top && outer.Right >= inner.Right && outer.Bottom >= inner.Bottom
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
	if len(s.parked) == 0 {
		os.Remove(s.journal)
		return
	}
	entries := make([]entry, 0, len(s.parked))
	for h, p := range s.parked {
		entries = append(entries, entry{Handle:uint64(h), HomeX:p.Home.Left, HomeY:p.Home.Top, SpotX:p.Spot.X, SpotY:p.Spot.Y})
	}
	data, _ := json.Marshal(entries)
	// Parking still works without the journal; only recovery is lost.
	if os.MkdirAll(filepath.Dir(s.journal), 0o755) == nil {
		os.WriteFile(s.journal, data, 0o644)
	}
}
