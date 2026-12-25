// Package app is Stage Manager: the stage of each display, the strip beside it,
// and the hand-over of apps between the two. Everything here runs on
// MyGo's main thread; captures and timers come back to it through post.
package app

import (
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/i18n"
	"github.com/e1roy/stage_manager_for_windows/internal/parking"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/stage"
	"github.com/e1roy/stage_manager_for_windows/internal/update"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
)

// post runs fn on the main thread without waiting for it.
func post(fn func()) { go mygo.RunOnMain(timed(fn)) }

// after runs fn on the main thread once d has passed.
func after(d time.Duration, fn func()) *time.Timer {
	fn = timed(fn)
	return time.AfterFunc(d, func() { mygo.RunOnMain(fn) })
}

// group is the windows one app has on one display, front-most first.
type group struct {
	app     string
	name    string
	windows []catalog.Window
	z       int // where its front window is among the display's apps, 0 in front
}

func (g *group) front() catalog.Window { return g.windows[0] }

// set is a card of the strip: the apps that go on and off the stage
// together, one or more.
type set struct {
	key  string   // the card's identity: its first app
	apps []*group // in the order they came on the stage
	// windows are what the card shows, front first: the front window of
	// each app, so that every app shows, then the others. The ones shown
	// are in z-order.
	windows []catalog.Window
	// staged tells the card is that of the apps on the stage, which a strip
	// that lists every stage (settings.AllStages) keeps in its slot, as a ghost.
	staged bool
}

// newSet makes the card of apps, given in the order they came.
func newSet(apps []*group) *set {
	s := &set{key: apps[0].app, apps: apps}
	byZ := slices.Clone(apps)
	slices.SortStableFunc(byZ, func(x, y *group) int { return x.z - y.z })
	for _, g := range byZ {
		s.windows = append(s.windows, g.windows[0])
	}
	for _, g := range byZ {
		s.windows = append(s.windows, g.windows[1:]...)
	}
	// Those the card shows overlap as they do on the desktop, so that the
	// windows flying out of the card and home keep their order all the way.
	slices.SortStableFunc(s.stacked(), frontFirst)
	return s
}

// frontFirst orders windows by their place in the z-order.
func frontFirst(x, y catalog.Window) int { return x.Z - y.Z }

func (s *set) front() catalog.Window { return s.windows[0] }

// stacked are the windows the card shows, front first.
func (s *set) stacked() []catalog.Window { return s.windows[:min(len(s.windows), maxStacked)] }

// names are the apps of a set, as it goes on the stage.
func (s *set) names() []string {
	out := make([]string, len(s.apps))
	for i, g := range s.apps {
		out[i] = g.app
	}
	return out
}

// title is what a card's label says.
func (s *set) title() string {
	out := make([]string, len(s.apps))
	for i, g := range s.apps {
		out[i] = g.name
	}
	return strings.Join(out, " + ")
}

// waiting counts the cards of apps off the stage: those a click brings on
// it, as the strip may list the stage's own card too.
func (d *display) waiting() int {
	n := 0
	for _, s := range d.sets {
		if !s.staged {
			n++
		}
	}
	return n
}

// display is one monitor, its stage and its strip.
type display struct {
	mon     winapi.Monitor
	model   stage.Display
	strip   *strip
	sets    []*set // the strip's cards, top first
	onStage []*group
	covered bool // a window on the stage covers the cards (floating mode)
	// refill is set when the apps on the stage closed and left it empty,
	// for the apps there before them to come back.
	refill bool

	cards  map[string]*cardState // per set key, what a card remembers between frames
	scroll float32
	layout stripLayout // as the view last laid the cards out
	viewW  float32
	viewH  float32
	// zOrder is the last live desktop Z order captured before these
	// windows were parked. Parked HWND enumeration is not a valid substitute:
	// parking itself can change their native Z order.
	zOrder map[winapi.HWND]int
	cardZOrder map[winapi.HWND]int
	cardZOrderPending map[winapi.HWND]int
	// landing lists the apps whose windows are still flying into their
	// cards.
	landing map[string]bool
	// dropPoses is where the windows of a card dropped on the stage were
	// let go, for their flight home.
	dropPoses map[winapi.HWND]pose
	// inOverview is set while the overview shows the display's windows:
	// the strip's cards are out there, and show nothing in the strip.
	inOverview bool
	// ov spreads out this display's windows (overview.go), made the first
	// time it opens here. Win+Tab opens one per display at once.
	ov *overview
	// flashAt is when the overview's button was last clicked: the strip's
	// panel and the corner button joined to it flash together.
	flashAt time.Time
}

// App is Stage Manager.
type App struct {
	settings settings.Settings
	store    settings.Store
	cat      *catalog.Catalog
	park     *parking.Service
	media    *media
	grouping settings.Settings
	restage []*display
	minimizing map[winapi.HWND]*minimizeTarget
	calm map[winapi.HWND]bool
	cbtHook   *winapi.CBTHook
	cbtNotify *winapi.MessageWindow
	unhookWinDesktop func()

	displays []*display // primary first
	windows  []catalog.Window
	seen     map[winapi.HWND]time.Time // when a window was first listed
	lost     map[winapi.HWND]time.Time // when a window was first seen off every display, unparked
	zoomed   map[winapi.HWND]bool      // last observed maximize state, for one-shot z-order refreshes
	snapped  map[winapi.HWND]snappedWindowState // last observed Snap Layout geometry

	parkingLayoutKey   string
	parkingLayoutDirty bool
	parkingSizes       map[winapi.HWND]winapi.Rect
	parkingMonitors    map[winapi.HWND]winapi.HMONITOR

	ready    bool           // the first stage is set
	busy     bool           // a switch is running
	running  *switchRequest // the switch running, while busy
	quitting bool
	// queued is, per display, a switch asked for while one runs, to take
	// over from it.
	queued map[*display]*switchRequest
	// deferredFlightVisuals keeps a foreground HWND suppressed while an interrupted trip is handed to its successor.
	deferredFlightVisuals map[*display][]deferredForegroundVisual
	// deferredSwitches holds requests waiting for a Snap Assist geometry
	// debounce. A newer request for the display supersedes the deferred one.
	deferredSwitches      map[*display]*switchRequest
	deferredSwitchTimers  map[*display]*time.Timer

	refreshTimer *time.Timer
	coverTimer   *time.Timer
	fg           struct {
		h     winapi.HWND
		tries int
		timer *time.Timer
		prev  winapi.HWND
	}
	// closed is the window that last closed or hid on a stage, and when.
	closed struct {
		h  winapi.HWND
		d  *display
		at time.Time
	}
	unhook   func()
	stopPoll chan struct{}
	// unhookWinTab gives Win+Tab back to Task View, while the overview
	// has it (events.go).
	unhookWinTab func()

	// drag is the window the user is moving, if any.
	drag *drag
	// cardDrag is the card dragged out of a strip, if any (carddrag.go).
	cardDrag *cardDrag
	// dropHomes is where the windows dragged into a strip go back to.
	dropHomes map[winapi.HWND]winapi.Rect
	// dragRestore owns the original native mode until a returned card lands.
	dragRestore map[winapi.HWND]windowDragSnapshot
	dragHints map[winapi.HWND]windowDragSnapshot
	// snapAssistTimers debounce Shell geometry changes before saving a new
	// snapped frame and refreshing the card's still.
	snapAssistTimers map[winapi.HWND]*time.Timer
	// snapAssistCandidates remembers foreground-selected ordinary parked
	// windows whose final Snap Assist location event may arrive after unpark.
	snapAssistCandidates map[winapi.HWND]snapAssistCandidate
	// handoffHidden marks windows DWM-cloaked while a native drag is
	// being converted into a card; queued WinEvent hide/show is not a close.
	handoffHidden map[winapi.HWND]time.Time
	activeWindowHandoffs map[winapi.HWND]time.Time
	// peek is the shell's window for a peek at a taskbar thumbnail, while
	// it shows one, and taskbar where the pointer was last over a taskbar.
	peek    winapi.HWND
	taskbar taskbarPoint
	// hint is the window over a hot corner (corner.go); made the first
	// time the pointer nears one.
	hint *cornerHint
	// cornerFree caches winapi.TaskbarCornerFree for the pointer's poll,
	// as of cornerChecked.
	cornerFree    bool
	cornerChecked time.Time

	// act, when set, receives what the cards ask for instead of App.
	act func(action, *display, *set)

	tray       *mygo.Tray
	trayIcon   []byte
	sysLang    i18n.Lang // the language of Windows, for settings that follow it
	settingsUI *settingsWindow
	flights    *flights
	// excludedWindows lasts only as long as this Stage Manager process.
	excludedWindows map[winapi.HWND]bool
	// latest is a release newer than the one running, found by
	// checkUpdate (update.go), and published the newest release it has
	// found at all, newer or not, for the about pane to show; checking is
	// set while a check is on its way, and checkFailed after the last one
	// could not reach GitHub; dotted and dotIcon are the red dot on the
	// tray icon and in its menu.
	latest      update.Release
	published   update.Release
	checking    bool
	checkFailed bool
	dotted      []byte
	dotIcon     *mygo.MenuIcon
	// panelUntil is when the strips stop showing the overview's panel
	// after the settings sized it.
	panelUntil time.Time
}

// Options configure Start.
type Options struct {
	DataDir  string
	TrayIcon []byte // PNG
}

// Start sets Stage Manager up. Call it once the app is ready, on the main thread.
func Start(o Options) *App {
	a := &App{
		store:     settings.NewStore(o.DataDir),
		cat:       catalog.New(),
		park:      parking.New(o.DataDir),
		media:     newMedia(),
		seen:           map[winapi.HWND]time.Time{},
		lost:           map[winapi.HWND]time.Time{},
		zoomed:         map[winapi.HWND]bool{},
		parkingLayoutDirty: true,
		parkingSizes:       map[winapi.HWND]winapi.Rect{},
		parkingMonitors:    map[winapi.HWND]winapi.HMONITOR{},
		dropHomes:     map[winapi.HWND]winapi.Rect{},
		dragRestore:   map[winapi.HWND]windowDragSnapshot{},
		dragHints:     map[winapi.HWND]windowDragSnapshot{},
		snapAssistTimers: map[winapi.HWND]*time.Timer{},
		snapAssistCandidates: map[winapi.HWND]snapAssistCandidate{},
		handoffHidden: map[winapi.HWND]time.Time{},
		activeWindowHandoffs: map[winapi.HWND]time.Time{},
		queued:    map[*display]*switchRequest{},
		minimizing: map[winapi.HWND]*minimizeTarget{},
		calm:       map[winapi.HWND]bool{},
		deferredFlightVisuals: map[*display][]deferredForegroundVisual{},
		deferredSwitches:     map[*display]*switchRequest{},
		deferredSwitchTimers: map[*display]*time.Timer{},
		trayIcon:  o.TrayIcon,
		sysLang:   i18n.FromLANGID(winapi.UILanguage()),
	}
	a.media.skipActive = func(h winapi.HWND) bool {
		_, handoffActive := a.activeWindowHandoffs[h]
		return (a.drag != nil && a.drag.h == h) || handoffActive
	}
	a.settings = a.store.Load()
	a.grouping = a.settings.Clone()
	a.media.apply(a.settings)
	// Windows a crashed run left off the desktop come back first.
	logToFile(o.DataDir)
	a.park.Logf = debugf
	a.park.Recover()
	watchMainThread(o.DataDir)
	a.setUpTray()
	a.startUpdateChecks()
	a.flights = newFlights(a)
	a.syncDisplays()
	a.hookEvents()
	a.startPolling()
	mygo.Screen.OnDisplaysChanged(func() { after(300*time.Millisecond, a.displaysChanged) })
	// Quitting closes every window, which the strips only allow once
	// shutdown has begun; it puts every window back first.
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		debugf("app lifecycle: OnBeforeQuit")
		a.shutdown()
	})
	mygo.App.OnQuit(func() {
		debugf("app lifecycle: OnQuit")
		a.shutdown()
	})
	// Let app bars take their room, and Windows re-maximize windows into
	// what is left, before the first stage is measured.
	after(400*time.Millisecond, a.initStage)
	ticker := time.NewTicker(1500 * time.Millisecond)
	refresh := timed(a.refresh)
	go func() {
		for range ticker.C {
			mygo.RunOnMain(refresh)
		}
	}()
	return a
}

// managed reports whether Stage Manager arranges the windows of a display.
func (a *App) managed(d *display) bool {
	return d != nil && a.settings.DisplayEnabled(d.mon.Device)
}

// live reports whether asynchronous work may still act on this display.
func (a *App) live(d *display) bool {
	return !a.quitting && d != nil && slices.Contains(a.displays,d) && a.managed(d)
}

// listed returns the last catalog snapshot for a window handle.
func (a *App) listed(h winapi.HWND) (catalog.Window, bool) {
	i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
	if i < 0 {
		return catalog.Window{}, false
	}
	return a.windows[i], true
}

// stagedOn returns the live display whose stage contains this window.
func (a *App) stagedOn(w catalog.Window) *display {
	d := a.displayOf(w)
	if a.live(d) && d.model.OnStage(a.groupKey(w)) {
		return d
	}
	return nil
}


// right reports whether a display's strip keeps to its right edge rather
// than the left one, where macOS keeps it.
func (a *App) right(d *display) bool {
	return a.settings.SideOf(d.mon.Device) == settings.Right
}

// updateParkingLayout recalculates the cached edge slots only when the
// manageable window set, display assignment, or a window's dimensions change.
// Ordinary stage switches therefore reuse exactly the same positions/ranks.
func (a *App) updateParkingLayout() {
	if a == nil || a.park == nil || !a.parkingLayoutDirty {
		return
	}
	if !a.settings.DWMContinuousCorrection {
		// PR #96 parks windows fully off-screen. Do not calculate or retain
		// the PR #93 two-pixel edge slots while that mode is selected.
		a.parkingSizes = nil
		a.parkingMonitors = nil
		a.parkingLayoutKey = ""
		a.parkingLayoutDirty = false
		a.park.SetLegacyLayout()
		return
	}
	placements := make([]parking.EdgeWindow, 0, len(a.windows))
	sizes := make(map[winapi.HWND]winapi.Rect, len(a.windows))
	monitors := make(map[winapi.HWND]winapi.HMONITOR, len(a.windows))
	for _, w := range a.windows {
		if a.excluded(w) {
			continue
		}
		d := a.displayOf(w)
		if d == nil || !a.managed(d) {
			continue
		}
		// Catalog.Windows already sampled the current rectangle for this
		// refresh pass. Reuse it for parking dimensions instead of issuing
		// another GetWindowRect call for the same HWND.
		r := w.Rect
		home, parked := a.park.Home(w.HWND)
		if !parked {
			home = r
		} else if !r.Empty() {
			// A parked app may resize itself; retain its saved home origin
			// while using the current dimensions for the next layout.
			home.Right = home.Left + r.W()
			home.Bottom = home.Top + r.H()
		}
		if home.Empty() {
			continue
		}
		placements = append(placements, parking.EdgeWindow{
			Handle: w.HWND, Home: home, Display: d.mon.Monitor, Right: a.right(d),
		})
		sizes[w.HWND] = home
		monitors[w.HWND] = d.mon.Handle
	}
	// Catalog order follows the live z-order and changes on every focus
	// switch. Sort by HWND for a signature that ignores those ordinary changes.
	slices.SortFunc(placements, func(x, y parking.EdgeWindow) int {
		switch {
		case x.Handle < y.Handle:
			return -1
		case x.Handle > y.Handle:
			return 1
		default:
			return 0
		}
	})
	var key strings.Builder
	for _, p := range placements {
		fmt.Fprintf(&key, "%x:%d:%d:%d:%d:%d:%d:%d:%d:%t;",
			p.Handle, p.Display.Left, p.Display.Top, p.Display.Right, p.Display.Bottom,
			p.Home.Top, p.Home.Left, p.Home.W(), p.Home.H(), p.Right)
	}
	a.parkingSizes = sizes
	a.parkingMonitors = monitors
	a.parkingLayoutDirty = false
	nextKey := key.String()
	if nextKey == a.parkingLayoutKey {
		return
	}
	a.parkingLayoutKey = nextKey
	a.park.SetEdgeLayout(placements)
}

// parkingSizeChanged detects a resize from location-change notifications.
// Position-only moves do not invalidate the cached layout.
func (a *App) parkingSizeChanged(h winapi.HWND, currentRect func() winapi.Rect) bool {
	if a == nil || h == 0 || currentRect == nil {
		return false
	}
	old, ok := a.parkingSizes[h]
	if !ok {
		return false
	}
	now := currentRect()
	return !now.Empty() && (old.W() != now.W() || old.H() != now.H())
}

func (a *App) parkingDisplayChanged(h winapi.HWND) bool {
	if a == nil || h == 0 || a.park.IsParked(h) {
		return false
	}
	old, ok := a.parkingMonitors[h]
	return ok && winapi.MonitorFromWindow(h) != old
}

// parkWindow uses PR #93's two-pixel edge parking only while continuous
// correction is enabled. Turning it off restores PR #96's off-screen parking.
func (a *App) parkWindow(h winapi.HWND, immediate bool) bool {
	var parked bool
	if !a.settings.DWMContinuousCorrection {
		if immediate {
			parked = a.park.ParkImmediate(h)
		} else {
			parked = a.park.Park(h)
		}
	} else {
		d := a.displayByHandle(winapi.MonitorFromWindow(h))
		if d == nil || !a.managed(d) {
			if immediate {
				parked = a.park.ParkImmediate(h)
			} else {
				parked = a.park.Park(h)
			}
		} else if immediate {
			parked = a.park.ParkImmediateOnEdge(h, d.mon.Monitor, a.right(d))
		} else {
			parked = a.park.ParkOnEdge(h, d.mon.Monitor, a.right(d))
		}
	}
	return parked
}

// dragRestoreStateForParking converts a snapshot owned by a committed
// stateful card transaction into the parking journal payload.
func dragRestoreStateForParking(snapshot windowDragSnapshot, ok bool) (parking.RestoreState, bool) {
	if !ok || !snapshot.stateful() {
		return parking.RestoreState{}, false
	}
	return snapshot.parkingState(), true
}

func (a *App) displayByDevice(dev string) *display {
	for _, d := range a.displays {
		if d.mon.Device == dev {
			return d
		}
	}
	return nil
}

func (a *App) displayByHandle(h winapi.HMONITOR) *display {
	for _, d := range a.displays {
		if d.mon.Handle == h {
			return d
		}
	}
	return nil
}

// stageHome returns the visible frame where a window shows on the stage.
// A maximized window fills the monitor's work area, not the rectangle it
// happened to have when it was parked. Other windows retain their frame
// offset from the window rectangle, including the invisible resize borders.
func stageHome(frame, window, parkedHome, work winapi.Rect, parked, maximized bool) winapi.Rect {
	if maximized && !work.Empty() {
		return work
	}
	if !parked {
		return frame
	}
	x, y := parkedHome.Left+frame.Left-window.Left, parkedHome.Top+frame.Top-window.Top
	return winapi.Rect{Left: x, Top: y, Right: x + frame.W(), Bottom: y + frame.H()}
}


func dragHintCandidate(frame winapi.Rect, monitor winapi.Monitor, style uint32, maximized bool) bool {
	const (
		wsMaximize = 0x01000000
		wsCaption  = 0x00C00000
	)
	return maximized || style&wsMaximize != 0 ||
		snappedFrame(frame, monitor.Work) ||
		(frameCovers(frame, monitor.Monitor) && style&wsCaption == 0)
}

// captureMaximizedDragHint keeps a validated full-work-area still ready
// before Windows converts a maximized caption drag into a normal-sized HWND.
func (a *App) captureMaximizedDragHint(h winapi.HWND, snapshot windowDragSnapshot) {
	if a == nil || a.media == nil || snapshot.mode != windowDragMaximized || snapshot.frame.Empty() || a.media.pending[h] {
		return
	}
	if tried := a.media.tried[h]; !tried.IsZero() && time.Since(tried) < 750*time.Millisecond {
		return
	}
	if st := a.media.still(h); maximizedStillMatches(st, snapshot.frame) && time.Since(st.at) < 1500*time.Millisecond {
		return
	}
	a.media.captureMaximizedFrame(h, snapshot.frame, 700*time.Millisecond, nil)
}

// rememberDragHint snapshots a window after Windows changes its geometry
// outside a native move loop. Snap Assist's second, clicked window commonly
// receives only LOCATIONCHANGE notifications, not MOVE-SIZE-START.
func (a *App) rememberDragHint(h winapi.HWND) bool {
	if a == nil || a.drag != nil || h == 0 || !a.isListed(h) {
		return false
	}
	previous, hasPrevious := a.dragRestore[h]
	if !hasPrevious {
		previous, hasPrevious = a.dragHints[h]
	}
	var parkingHome winapi.Rect
	var hasParkingHome bool
	if a.park != nil {
		parkingHome, hasParkingHome = a.park.Home(h)
	}
	// A parking record can outlive the HWND's actual off-screen position:
	// Snap Assist brings the HWND back before CollectEscaped moves the
	// record from parked to escaped. Only preserve the cached frame while
	// the HWND is physically still at its parking spot.
	var window winapi.Rect
	hasWindowRect := false
	physicallyParked := false
	if a.park != nil && a.park.IsParked(h) {
		window = winapi.WindowRect(h)
		hasWindowRect = true
		physicallyParked = winapi.MostlyOffscreen(window)
	}
	if physicallyParked && hasPrevious && previous.stateful() {
		return false
	}
	frame := winapi.FrameBounds(h)
	monitor := winapi.MonitorInfo(winapi.MonitorFromRect(frame))
	style := winapi.Style(h)
	maximized := winapi.IsZoomed(h)
	if !dragHintCandidate(frame, monitor, style, maximized) {
		return false
	}
	if !hasWindowRect {
		window = winapi.WindowRect(h)
	}
	snapshot := captureWindowDragSnapshotFromSamples(h, window, frame, monitor, style, maximized, winapi.ExStyle(h)&winapi.WsExToolWindow != 0)
	if !snapshot.stateful() {
		return false
	}
	snapshot = preserveDragOrigin(snapshot, previous, hasPrevious, parkingHome, hasParkingHome)
	if a.dragHints == nil {
		a.dragHints = make(map[winapi.HWND]windowDragSnapshot)
	}
	a.dragHints[h] = snapshot
	a.captureMaximizedDragHint(h, snapshot)
	if _, committed := a.dragRestore[h]; committed {
		a.dragRestore[h] = snapshot
		if a.park != nil {
			// Only an actual drag-to-card transaction owns native restore
			// state. Stationary maximize/fullscreen hints are capture hints,
			// not instructions for ordinary stage switching.
			if state, stateful := dragRestoreStateForParking(snapshot, true); stateful {
				a.park.SetRestoreState(h, state)
			}
		}
	}
	debugf("drag hint captured hwnd=%x mode=%d frame=%+v home=%+v parking_home=%v physically_parked=%v",
		h, snapshot.mode, snapshot.frame, snapshot.home, hasParkingHome, physicallyParked)
	return true
}

func (a *App) refreshDragHints() {
	if a == nil || a.drag != nil {
		return
	}
	if a.dragHints == nil {
		a.dragHints = make(map[winapi.HWND]windowDragSnapshot)
	}
	alive := make(map[winapi.HWND]bool, len(a.windows))
	for _, w := range a.windows {
		h := w.HWND
		alive[h] = true
		if _, pending := a.snapAssistTimers[h]; pending {
			continue
		}
		if state, ok := a.dragRestore[h]; ok {
			a.dragHints[h] = state
			continue
		}
		previous, hasPrevious := a.dragHints[h]
		var parkingHome winapi.Rect
		var hasParkingHome bool
		if a.park != nil {
			parkingHome, hasParkingHome = a.park.Home(h)
		}
		// Catalog.Windows already sampled both rectangles for this HWND in
		// the current refresh/init pass. Reuse those values rather than asking
		// DWM and GetWindowRect for the same geometry again.
		window, frame := w.Rect, w.Frame
		physicallyParked := a.park != nil && a.park.IsParked(h) && winapi.MostlyOffscreen(window)
		if physicallyParked && hasPrevious && previous.stateful() {
			continue
		}
		monitor := winapi.MonitorInfo(winapi.MonitorFromRect(frame))
		style := winapi.Style(h)
		maximized := winapi.IsZoomed(h)
		if dragHintCandidate(frame, monitor, style, maximized) {
			if snapshot := captureWindowDragSnapshotFromSamples(h, window, frame, monitor, style, maximized, w.ToolWindow); snapshot.stateful() {
				snapshot = preserveDragOrigin(snapshot, previous, hasPrevious, parkingHome, hasParkingHome)
				a.dragHints[h] = snapshot
				a.captureMaximizedDragHint(h, snapshot)
			}
		} else if !physicallyParked {
			delete(a.dragHints, h)
		}
	}
	for h := range a.dragHints {
		if !alive[h] {
			delete(a.dragHints, h)
		}
	}
}

// home returns where a window shows when it is on the stage.
func (a *App) home(w catalog.Window) winapi.Rect {
	if a != nil {
		// A stationary drag hint is not a committed card transaction.
		// Only a window actually dragged into a card may override the
		// ordinary live/parking home used by stage switching.
		if restore, ok := a.dragRestore[w.HWND]; ok && !restore.frame.Empty() {
			return restore.frame
		}
	}
	var parkedHome winapi.Rect
	var parked bool
	// Headless UI tests build an App without starting the parking service.
	// Such windows are not parked, so their frame is their stage position.
	if a != nil && a.park != nil {
		parkedHome, parked = a.park.Home(w.HWND)
	}
	maximized := winapi.IsZoomed(w.HWND)
	var work winapi.Rect
	if maximized {
		reference := w.Rect
		if parked {
			reference = parkedHome
		}
		work = winapi.MonitorInfo(winapi.MonitorFromRect(reference)).Work
	}
	return stageHome(w.Frame, w.Rect, parkedHome, work, parked, maximized)
}

// displayOf returns the display a window belongs to.
func (a *App) displayOf(w catalog.Window) *display {
	return a.displayByHandle(winapi.MonitorFromRect(a.home(w)))
}

// windowsByDisplay samples each window's display once for one refresh pass.
// Call it only after refresh has finished moving or rehoming windows.
func (a *App) windowsByDisplay() map[*display][]catalog.Window {
	byDisplay := make(map[*display][]catalog.Window, len(a.displays))
	for _, w := range a.windows {
		d := a.displayOf(w)
		byDisplay[d] = append(byDisplay[d], w)
	}
	return byDisplay
}

// hidden reports whether a window is off the desktop: parked. Minimized
// windows are not listed at all, so they never reach here.
func (a *App) hidden(w catalog.Window) bool { return a.park.IsParked(w.HWND) }

func (a *App) excluded(w catalog.Window) bool {
	return a.settings.ExcludedExe(w.Exe) || a.excludedWindows[w.HWND]
}

// exclude leaves the selected card's windows on the desktop and removes
// them from the model. Permanent exclusions are keyed by executable;
// session exclusions are keyed by HWND and disappear when this process exits.
func (a *App) exclude(card *set, permanent bool) {
	if card == nil || len(card.windows) == 0 {
		return
	}
	// Only the selected card is leaving Stage Manager. Restoring every
	// parked window here also exposes unrelated cards and destroys their
	// parking records, which can make the rest of the stage rearrange.
	hs := make([]winapi.HWND, 0, len(card.windows))
	for _, w := range card.windows {
		hs = append(hs, w.HWND)
	}
	if permanent {
		s := a.settings.Clone()
		for _, g := range card.apps {
			s = s.WithExcluded(g.front().Exe, true)
		}
		a.applySettings(s)
	} else {
		if a.excludedWindows == nil {
			a.excludedWindows = make(map[winapi.HWND]bool)
		}
		for _, h := range hs {
			a.excludedWindows[h] = true
		}
	}
	// Unpark brings the selected windows and their parked owned dialogs
	// home, while leaving every unrelated parked window untouched.
	if a.settings.DWMContinuousCorrection {
		a.parkingLayoutDirty = true
	}
	a.park.Unpark(hs...)
	a.refresh()
}

// groupKey is the stage identity of a window. App remains the executable
// identity for icons and companion matching; only the model's opaque key
// changes when independent-window mode is enabled.
func groupKeyFor(s settings.Settings, w catalog.Window) string {
	if !s.Splits(w.Exe) { return w.App }
	return fmt.Sprintf("window:%x", w.HWND)
}
func (a *App) groupKey(w catalog.Window) string { return groupKeyFor(a.settings, w) }

// groupsOf groups a display's windows by app, or by top-level window when
// SeparateWindows is enabled. Owned dialogs are already removed by Catalog
// and therefore continue to follow their owner.
func (a *App) groupsOf(d *display) []*group {
	var windows []catalog.Window
	for _, w := range a.windows {
		if a.displayOf(w) == d {
			windows = append(windows, w)
		}
	}
	return a.groupsOfDisplay(d, windows)
}

// groupsOfDisplay groups an already display-filtered window snapshot.
func (a *App) groupsOfDisplay(d *display, windows []catalog.Window) []*group {
	var out []*group
	by := map[string]*group{}
	for _, w := range windows {
		if a.excluded(w) {
			continue
		}
		key := a.groupKey(w)
		g := by[key]
		if g == nil {
			name := a.cat.Name(w)
			if a.settings.Splits(w.Exe) {
				name = w.Title
			}
			g = &group{app: key, name: name, z: len(out)}
			by[key] = g
			out = append(out, g)
		}
		g.windows = append(g.windows, w)
	}
	// Catalog enumeration follows the current native Z order. Parked windows
	// can be enumerated in a different order after every restore, so card
	// membership must be sorted by the last live order captured before parking.
	for _, g := range out {
		sortWindowsByCardZOrder(g.windows, d.zOrder, d.cardZOrder)
		// newSet sorts the visible card stack by Window.Z. Parked windows'
		// catalog Z values can describe the old desktop snapshot, so carry
		// the saved card-local order into that field before the set is built.
		applySavedCardZOrder(g.windows, d.cardZOrder)
	}
	return out
}

// applySavedCardZOrder copies the card-local saved rank into the window
// snapshot consumed by newSet's frontFirst sort. Without this, newSet can
// undo groupsOfDisplay's stable ordering with stale catalog Z values.
func applySavedCardZOrder(windows []catalog.Window, stable map[winapi.HWND]int) {
	for i := range windows {
		if rank, ok := stable[windows[i].HWND]; ok {
			windows[i].Z = rank
		}
	}
}

// sortWindowsByCardZOrder gives saved card order priority over a live
// snapshot. Missing ranks fall back to the current native order.
func sortWindowsByCardZOrder(windows []catalog.Window, live, stable map[winapi.HWND]int) {
	slices.SortStableFunc(windows, func(x, y catalog.Window) int {
		rx, okx := stable[x.HWND]
		ry, oky := stable[y.HWND]
		if okx && oky {
			return rx - ry
		}
		if okx {
			return -1
		}
		if oky {
			return 1
		}
		rx, okx = live[x.HWND]
		ry, oky = live[y.HWND]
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

// sortWindowsByCapturedZOrder keeps a card's HWND order independent of
// EnumWindows changes caused by parking. Missing entries retain the catalog
// order as a fallback, while captured entries always precede uncaptured ones.
func sortWindowsByCapturedZOrder(windows []catalog.Window, saved map[winapi.HWND]int) {
	slices.SortStableFunc(windows, func(x, y catalog.Window) int {
		rx, okx := saved[x.HWND]
		ry, oky := saved[y.HWND]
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

func showing(a *App, g *group) bool {
	return slices.ContainsFunc(g.windows, func(w catalog.Window) bool { return !a.hidden(w) })
}

// newDisplay creates the per-display state maps used by strips and flights.
func newDisplay(m winapi.Monitor) *display {
	return &display{mon:m,cards:map[string]*cardState{},landing:map[string]bool{},dropPoses:map[winapi.HWND]pose{}}
}

// syncDisplays matches the displays and their strips to the monitors.
func (a *App) syncDisplays() {
	mons := winapi.Monitors()
	var next []*display
	for _, m := range mons {
		d := a.displayByDevice(m.Device)
		if d == nil {
			d = newDisplay(m)
		}
		d.mon = m
		next = append(next, d)
	}
	var removed []*display
	for _, d := range a.displays {
		if slices.Contains(next,d) { continue }
		removed=append(removed,d)
		if d.strip!=nil {
			// Cancel pointer state before destroying either strip involved in a drag.
			a.cancelCardDragForDisplay(d)
			// The display is gone: its windows come back onto displays that remain.
			a.release(d)
			d.strip.close()
			d.strip=nil
		}
	}
	a.displays=next
	for _,d:=range removed {
		a.retireDragForDisplay(d)
	}
	for _,d:=range removed {
		a.retireDisplayWork(d)
		if o:=d.ov;o!=nil {
			if o.phase!=ovHidden { o.abort() }
			o.win.Destroy()
			d.ov=nil
		}
	}

	if a.settings.DWMContinuousCorrection {
		a.parkingLayoutDirty = true
	}
	// frontApp needs the live catalog only when a managed display is gaining
	// its strip. Enumerate once and share that snapshot across all such displays.
	needsFrontApp := false
	if a.ready {
		for _, d := range a.displays {
			if a.managed(d) && d.strip == nil {
				needsFrontApp = true
				break
			}
		}
	}
	if needsFrontApp {
		a.windows = a.cat.Windows()
	}
	for _, d := range a.displays {
		if a.managed(d) {
			if d.strip == nil {
				if a.ready {
					// A display Stage Manager starts arranging while it runs keeps
					// the app in front there on its stage.
					d.model.Init(a.frontApp(d), time.Now())
				}
				d.strip = newStrip(a, d)
				// The flight layer is made, and shown once, now rather
				// than in the middle of a switch.
				a.flights.standBy(d)
			}
			d.strip.place()
		} else if d.strip!=nil {
			a.cancelCardDragForDisplay(d)
			// Its overview, if it shows, goes first: the windows it covers
			// come back before the strip that shows them is gone.
			if o := d.ov; o != nil && o.phase != ovHidden {
				o.abort()
			}
			a.release(d)
			d.strip.close()
			d.strip = nil
			a.retireDisplayWork(d)
		}
	}
	// App bars change the work areas.
	for _, d := range a.displays {
		d.mon = winapi.MonitorInfo(d.mon.Handle)
	}
	a.syncHooks()
}

// frontApp returns the front-most app showing on a display, or "".
func (a *App) restoreDeferredFlightVisuals(d *display) {
	if visuals:=a.deferredFlightVisuals[d];len(visuals)>0 {
		h:=handover{a:a,d:d,deferredVisuals:slices.Clone(visuals)}
		h.restoreDeferredForegroundVisuals()
		delete(a.deferredFlightVisuals,d)
	}
}

// retireDisplayWork drops queued and flying work for a display no longer
// managed. A dropped trip calls its completion; otherwise finish it here.
func (a *App) retireDisplayWork(d *display) {
	delete(a.queued,d)
	if timer:=a.deferredSwitchTimers[d];timer!=nil { timer.Stop();delete(a.deferredSwitchTimers,d) }
	delete(a.deferredSwitches,d)
	hadTrip:=a.flights.drop(d.mon.Device)
	if !hadTrip {
		a.restoreDeferredFlightVisuals(d)
		if a.running!=nil&&a.running.d==d {
			a.running=nil
			a.busy=false
			a.ended(d)
		}
	}
}

func (a *App) frontApp(d *display) string {
	for _, g := range a.groupsOf(d) {
		if showing(a, g) {
			return g.app
		}
	}
	return ""
}

// release brings back the parked windows of a display Stage Manager stops
// arranging, and forgets its stage.
func (a *App) release(d *display) {
	// Together, in the order they were in, front first.
	var hs []winapi.HWND
	for _, w := range a.windows {
		if a.park.IsParked(w.HWND) && a.displayOf(w) == d {
			hs = append(hs, w.HWND)
		}
	}
	a.park.Unpark(hs...)
	d.model.Init("", time.Now())
	d.sets, d.onStage = nil, nil
}

// rescueOffscreen brings the windows the displays hardly show back onto the
// nearest one, as an app that placed itself wrong leaves them, and returns
// how many it moved. Parked windows, and their dialogs, are off the desktop
// on purpose and stay.
func (a *App) rescueOffscreen() int {
	n := 0
	for _, h := range a.cat.Movable() {
		if a.park.IsParked(h) || a.park.IsParked(catalog.RootOwner(h)) || winapi.IsZoomed(h) {
			continue
		}
		frame := winapi.FrameBounds(h)
		if !winapi.MostlyOffscreen(frame) {
			continue
		}
		if bringOnScreen(h, frame) {
			n++
		}
	}
	if n > 0 {
		a.refreshSoon()
	}
	return n
}

// lostGrace is how long a window may stay off every display, unparked,
// before it is brought back: longer than a window coming home takes to get
// there, as its app may answer the move late.
const lostGrace = 3 * time.Second

// rescueLost brings back onto the nearest display the windows that stay
// wholly off every display without being parked. No app means to leave a
// window where nobody can reach it: it is one Stage Manager lost track of,
// as one a journal could not bring home after a run that ended
// unexpectedly, or one its app put back where it was parked.
func (a *App) rescueLost(now time.Time) {
	lost := map[winapi.HWND]time.Time{}
	for _, w := range a.windows {
		h := w.HWND
		if a.park.IsParked(h) || a.park.IsParked(catalog.RootOwner(h)) || winapi.IsZoomed(h) || winapi.OnAnyMonitor(w.Frame) {
			continue
		}
		since, ok := a.lost[h]
		if !ok {
			since = now
			debugf("lost %x %q at %v, unparked", h, w.Title, w.Frame)
		}
		if now.Sub(since) < lostGrace {
			lost[h] = since
			continue
		}
		debugf("lost %x %q off every display", h, w.Title)
		bringOnScreen(h, w.Frame)
	}
	a.lost = lost
}

// bringOnScreen moves window h, whose visible frame is frame, as little as
// it takes onto the nearest display. It fits the frame, not the invisible
// borders around it.
func bringOnScreen(h winapi.HWND, frame winapi.Rect) bool {
	to, r := winapi.FitOnScreen(frame), winapi.WindowRect(h)
	debugf("rescue %x from %v to %v", h, frame, to)
	return winapi.MoveAsync(h, winapi.Point{X:r.Left+to.Left-frame.Left,Y:r.Top+to.Top-frame.Top})
}

func (a *App) displaysChanged() {
	if a.quitting {
		return
	}
	// The overviews' windows go back to where they were measured from.
	for _, o := range a.overviews() {
		o.abort()
	}
	a.syncDisplays()
	a.refresh()
}

// initStage puts on each display's stage the app the user is in, or the
// front-most app showing there, and parks the others.
func (a *App) initStage() {
	a.windows = a.cat.Windows()
	a.rememberZoomedWindows()
	a.refreshDragHints()
	// Preserve each display's live desktop order before initStage parks any
	// inactive HWND. Later enumeration of parked windows is not authoritative.
	for _, d := range a.displays {
		if a.managed(d) {
			a.captureStageZOrder(d)
		}
	}
	a.updateParkingLayout()
	now := time.Now()
	fg := catalog.RootOwner(winapi.Foreground())
	var leaving []winapi.HWND
	for _, d := range a.displays {
		if !a.managed(d) {
			continue
		}
		groups := a.groupsOf(d)
		pick := ""
		for _, g := range groups {
			if showing(a, g) && slices.ContainsFunc(g.windows, func(w catalog.Window) bool { return w.HWND == fg }) {
				pick = g.app
			}
		}
		if pick == "" {
			for _, g := range groups {
				if showing(a, g) {
					pick = g.app
					break
				}
			}
		}
		d.model.Init(pick, now)
		if a.settings.HideInactive {
			for _, g := range groups {
				if g.app == pick {
					continue
				}
				for _, w := range g.windows {
					if !a.hidden(w) {
						leaving = append(leaving, w.HWND)
					}
				}
			}
		}
	}
	// Every window gets a still before it leaves, and the windows that
	// stay one too, for when they go.
	var rest []winapi.HWND
	for _, w := range a.windows {
		if !slices.Contains(leaving, w.HWND) {
			rest = append(rest, w.HWND)
		}
	}
	a.media.capture(leaving, false, false, 1500*time.Millisecond, func() {
		a.park.BeginEdgeZOrderBatch()
		defer a.park.EndEdgeZOrderBatch()
		for _, h := range leaving {
			a.parkWindow(h, false)
		}
		a.ready = true
		a.refresh()
		a.media.capture(rest, false, false, 5*time.Second, a.redraw)
	})
}

// refresh lists the windows again and brings strips and stages up to date.
func (a *App) refresh() {
	if a.refreshTimer != nil {
		a.refreshTimer.Stop()
		a.refreshTimer = nil
	}
	if a.peek != 0 && !winapi.IsWindow(a.peek) {
		// The end of the peek went unseen.
		a.peekEnd()
	}
	// Windows sent home are followed until they get there, whatever else
	// goes on.
	if !a.quitting {
		a.park.Chase()
	}
	// While a peek shows, the parked windows are home on purpose and must
	// not be taken for strays.
	if !a.ready || a.busy || a.quitting || a.peek != 0 || len(a.minimizing) != 0 {
		return
	}
	if a.regroupDue() { a.regroup() }
	if len(a.queued) == 0 && a.restageNext() { return }
	a.reparkEscaped()
	a.windows = a.cat.Windows()
	a.rememberZoomedWindows()
	a.refreshDragHints()
	a.updateParkingLayout()
	if a.followMoved() {
		return
	}
	now := time.Now()
	alive := map[winapi.HWND]bool{}
	for _, w := range a.windows {
		alive[w.HWND] = true
		if _, ok := a.seen[w.HWND]; !ok {
			a.seen[w.HWND] = now
		}
	}
	for h := range a.seen {
		if !alive[h] {
			delete(a.seen, h)
		}
	}
	for h := range a.excludedWindows {
		if !alive[h] {
			delete(a.excludedWindows, h)
		}
	}
	a.media.forget(alive)
	a.rescueLost(now)
	// Window moves, rescue, drag-state updates, and parking-layout changes
	// have settled for this pass. Reuse one display assignment across the
	// excluded-window scan, grouping, and floating-coverage checks below.
	windowsByDisplay := a.windowsByDisplay()
	var want []winapi.HWND
	if a.drag != nil && !winapi.IsWindow(a.drag.h) {
		// Closed mid-drag, with no end of the move to tell.
		a.drag = nil
	}
	dragging := a.drag != nil
	for _, d := range a.displays {
		if !a.managed(d) {
			d.sets, d.onStage = nil, nil
			continue
		}
		// An excluded app is deliberately outside Stage Manager, not an
		// app whose windows closed. Remove it from the stage model without
		// recording a recent stage or triggering the close/refill path.
		for _, w := range windowsByDisplay[d] {
			if a.excluded(w) && d.model.Exclude(a.groupKey(w), now) {
				d.refill = false
			}
		}
		groups := a.groupsOfDisplay(d, windowsByDisplay[d])
		visible := map[string]bool{}
		for _, g := range groups {
			if showing(a, g) {
				visible[g.app] = true
			}
		}
		// While a window is dragged, the display it left keeps its app:
		// the user may bring it back.
		if !dragging {
			if gone := d.model.Prune(func(app string) bool { return visible[app] }, now); len(gone) > 0 && d.model.Empty() {
				d.refill = true
			}
		}
		a.parkStrays(d, groups, now)
		a.arrange(d, groups, now)
		for _, s := range d.sets {
			for _, w := range s.stacked() {
				// Windows on the desktop change; refresh their stills now and then.
				// Not those of the stage's own card: the user is in them, and
				// a capture makes some apps flash. It keeps the still they left
				// with, and takes a fresh one as the pointer comes to the strip
				// (freshenStage).
				st := a.media.still(w.HWND)
				stale := st == nil || (!a.hidden(w) && !s.staged && time.Since(st.at) > 5*time.Second)
				if stale && !a.media.pending[w.HWND] && time.Since(a.media.tried[w.HWND]) > 3*time.Second {
					want = append(want, w.HWND)
				}
			}
			for _, g := range s.apps {
				a.media.icon(g.front())
			}
		}
		for _, g := range d.onStage {
			for _, w := range g.windows { a.media.icon(w) }
		}
		d.covered = a.coveredForDisplay(d, windowsByDisplay[d])
		debugf("display %s stage=%v strip=%d covered=%v", d.mon.Device, d.model.Stage(), len(d.sets), d.covered)
	}
	a.syncCalm()
	a.syncCBT()
	if len(want) > 0 {
		a.media.capture(want, false, false, 3*time.Second, a.redraw)
	}
	a.redraw()
	a.refill()
}

// refill brings back the apps a display's stage had before those that
// closed and left it empty, as macOS does. Windows usually does it for us:
// closing a window activates the one activated before it, which the stage
// follows. But a window the user went to from the taskbar, or that opened
// from another app, was activated after the taskbar or that app, and
// closing it hands the foreground back to them, not to the parked window
// it took the place of.
func (a *App) refill() {
	for _, d := range a.displays {
		if !d.refill {
			continue
		}
		if !d.model.Empty() || !a.managed(d) {
			d.refill = false
			continue
		}
		if a.fg.timer != nil {
			// The window Windows activated is yet to be followed; it may
			// fill the stage itself.
			a.refreshSoon()
			return
		}
		d.refill = false
		prev := d.model.Previous()
		if prev == nil {
			continue
		}
		// The apps come back in front only when nothing else is: a window
		// the foreground went to on another display keeps it.
		fg := catalog.RootOwner(winapi.Foreground())
		i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == fg })
		if i >= 0 && a.displayOf(a.windows[i]) == d {
			continue
		}
		debugf("refill %s with %v, activate=%v", d.mon.Device, prev, i < 0)
		a.switchStage(d, prev, 0, i < 0, false)
		return
	}
}

// regroupDue waits until no queued switch refers to old model identities.
func (a *App) regroupDue() bool { return len(a.queued) == 0 && !sameGrouping(a.grouping, a.settings) }
func sameGrouping(x, y settings.Settings) bool {
	return x.SeparateWindows == y.SeparateWindows && (!x.SeparateWindows || slices.Equal(x.KeepTogether, y.KeepTogether))
}
func (a *App) regroup() {
	old := a.grouping.Clone()
	a.grouping = a.settings.Clone()
	a.windows = a.cat.Windows()
	// Regroup does not move windows. Assign each fresh catalog entry to a
	// display once instead of repeating the native home/monitor lookup for
	// every display.
	windowsByDisplay := a.windowsByDisplay()
	now := time.Now()
	for _, d := range a.displays {
		if !a.managed(d) { continue }
		var ws []catalog.Window
		for _, w := range windowsByDisplay[d] { if !a.excluded(w) { ws = append(ws, w) } }
		d.model.Rekey(func(key string) []string {
			var out []string
			for _, w := range ws {
				if groupKeyFor(old, w) == key {
					next := groupKeyFor(a.settings, w)
					if !slices.Contains(out, next) { out = append(out, next) }
				}
			}
			if len(out) == 0 { return []string{key} }
			return out
		}, now)
		if !slices.Contains(a.restage, d) { a.restage = append(a.restage, d) }
	}
}
func (a *App) restageNext() bool {
	for len(a.restage) > 0 {
		d := a.restage[0]; a.restage = a.restage[1:]
		if a.live(d) {
			a.switchStage(d, d.model.Stage(), 0, false, false)
			return true
		}
	}
	return false
}

// refreshSoon coalesces the refreshes a burst of events asks for.
func (a *App) refreshSoon() {
	if a.refreshTimer == nil {
		a.refreshTimer = after(60*time.Millisecond, a.refresh)
	}
}

// parkStrays parks the windows of apps that are not on the stage but show
// on the desktop, as windows opened in the background do, once they have
// had a moment to take the foreground instead of it.
func (a *App) parkStrays(d *display, groups []*group, now time.Time) {
	if !a.settings.HideInactive || d.model.Settling(now) {
		return
	}
	var strays []winapi.HWND
	for _, g := range groups {
		if d.model.OnStage(g.app) {
			continue
		}
		for _, w := range g.windows {
			if !a.hidden(w) && !w.Foreground && now.Sub(a.seen[w.HWND]) > 1500*time.Millisecond {
				strays = append(strays, w.HWND)
			}
		}
	}
	if len(strays) == 0 {
		return
	}
	a.media.capture(strays, false, false, time.Second, func() {
		a.park.BeginEdgeZOrderBatch()
		defer a.park.EndEdgeZOrderBatch()
		for _, h := range strays {
			if fg := catalog.RootOwner(winapi.Foreground()); fg != h {
				a.parkWindow(h, false)
			}
		}
		a.refreshSoon()
	})
}

// reparkEscaped parks again the windows that came back onto the desktop
// while their app was off the stage.
func (a *App) reparkEscaped() {
	fg := winapi.Foreground()
	escaped := a.park.CollectEscaped()
	a.park.BeginEdgeZOrderBatch()
	defer a.park.EndEdgeZOrderBatch()
	for _, h := range escaped {
		// Snap Assist has brought this HWND back to its complementary snap
		// cell, but its debounced geometry/still transaction has not committed
		// the new stage membership yet. Do not race it back into parking.
		if a.snapAssistTimers[h] != nil {
			continue
		}
		i := slices.IndexFunc(a.windows, func(w catalog.Window) bool { return w.HWND == h })
		if i < 0 || h == fg || !a.settings.HideInactive {
			continue
		}
		w := a.windows[i]
		if d := a.displayOf(w); d != nil && a.managed(d) && !d.model.OnStage(a.groupKey(w)) {
			a.parkWindow(h, false)
		}
	}
}

// coverageWindows returns the visible windows that should make a floating
// sidebar yield: the stage, plus excluded windows that Stage Manager leaves
// alone but must not cover with its own UI.
func (a *App) coverageWindows(d *display) []catalog.Window {
	var windows []catalog.Window
	for _, w := range a.windows {
		if a.displayOf(w) == d {
			windows = append(windows, w)
		}
	}
	return a.coverageWindowsForDisplay(d, windows)
}

// coverageWindowsForDisplay adds excluded windows from an already
// display-filtered snapshot to the stage's visible windows.
func (a *App) coverageWindowsForDisplay(d *display, windows []catalog.Window) []catalog.Window {
	var out []catalog.Window
	for _, g := range d.onStage {
		out = append(out, g.windows...)
	}
	for _, w := range windows {
		if a.excluded(w) {
			out = append(out, w)
		}
	}
	return out
}

// covered reports whether a stage or excluded window overlaps a floating
// strip's cards.
func (a *App) covered(d *display) bool {
	return a.coveredWindows(d, a.coverageWindows(d))
}

// coveredForDisplay reuses the display-filtered snapshot built by refresh.
func (a *App) coveredForDisplay(d *display, windows []catalog.Window) bool {
	return a.coveredWindows(d, a.coverageWindowsForDisplay(d, windows))
}

func (a *App) coveredWindows(d *display, windows []catalog.Window) bool {
	if d.strip == nil || a.settings.Mode != settings.Floating {
		return false
	}
	band := d.strip.cardBand()
	if band.Empty() {
		return false
	}
	for _, w := range windows {
		if !a.hidden(w) && winapi.IsWindow(w.HWND) && !winapi.IsIconic(w.HWND) && winapi.FrameBounds(w.HWND).Intersects(band) {
			return true
		}
	}
	return false
}

// redraw asks every strip to draw again.
func (a *App) redraw() {
	for _, d := range a.displays {
		if d.strip != nil {
			d.strip.win.Invalidate()
		}
	}
}

// paintStrips has the strips draw the frames they asked for now. A window
// asks for a frame by invalidating itself, and Windows hands WM_PAINT to
// the top-most window waiting for one first: a flight layer animating above
// them always is, and the strips would not draw again until it stops, their
// cards frozen mid-slide and then jumping into place as the flights land.
func (a *App) paintStrips() {
	for _, d := range a.displays {
		if d.strip != nil && d.strip.visible {
			winapi.PaintNow(d.strip.hwnd)
		}
	}
}

// tr returns the words of the language the settings choose.
func (a *App) tr() *i18n.Strings {
	l := a.settings.Language
	if l == i18n.Auto {
		l = a.sysLang
	}
	return i18n.For(l)
}

// applySettings takes new settings from the settings window.
func (a *App) applySettings(s settings.Settings) {
	s = s.Normalize()
	if s.Equal(a.settings) {
		return
	}
	old := a.settings
	a.settings = s.Clone()
	if !slices.Equal(old.Games, s.Games) {
		for _, d := range a.displays {
			if d.strip != nil {
				// Re-evaluate against the new list immediately. Cancel a pending
				// debounced event first, so an older callback cannot race a
				// remove/re-add operation and leave stale suppression behind.
				d.strip.refreshGameFullscreenAfterSettingsChange()
			}
		}
	}
	if old.DWMContinuousCorrection || s.DWMContinuousCorrection {
		a.parkingLayoutDirty = true
	}
	if err := a.store.Save(a.settings); err != nil {
		log.Println("stagebar: saving settings:", err)
	}
	if old.HideInactive && !s.HideInactive {
		debugf("parking restore-all reason=settings HideInactive true->false")
		a.park.RestoreAll()
	}
	// Group identities are reconciled in place on the next refresh.
	if old.DWMContinuousCorrection != s.DWMContinuousCorrection &&
		old.HideInactive && s.HideInactive { a.updateParkingLayout() }
	if !sameGrouping(old, s) { a.refreshSoon() }
	if old.Tilt != s.Tilt && old.Tilt != 0 && s.Tilt != 0 {
		// Preserve the original nonzero-tilt refresh behavior.
		for _, d := range a.displays {
			if d.strip != nil {
				for key := range d.strip.line.cards {
					d.strip.dropCardThumbnails(key)
				}
			}
		}
	}
	if old.DWMContinuousCorrection != s.DWMContinuousCorrection {
		// The setting controls whether live DWM thumbnails exist at all.
		// Drop every registration immediately; when enabled again, the next
		// strip frame recreates the thumbnails required by the selected tilt.
		for _, d := range a.displays {
			if d.strip != nil {
				for key := range d.strip.line.cards {
					d.strip.dropCardThumbnails(key)
				}
			}
		}
	}
	if old.Quality != s.Quality || old.LightFlights != s.LightFlights {
		a.media.apply(s)
	}
	// Turned off, the red dot goes at once; turned on, it comes back if
	// the last check found a release, and a check looks again.
	if old.CheckUpdates != s.CheckUpdates {
		a.showUpdate()
		a.checkUpdate()
	}
	if old.Language != s.Language {
		// The menu, and the tooltip of a new version, say it in the new
		// words.
		a.showUpdate()
		if a.settingsUI != nil {
			a.settingsUI.win.SetTitle(a.tr().SettingsTitle)
		}
	}
	// syncDisplays below moves a strip to its new side; its cards turn the
	// other way as it draws again. The panel's size moves the cards too,
	// as where they sit and the list of the stage's windows do, and the accent is drawn on
	// the panels, the corner button and that list. The mark of the stage
	// last left is drawn on its card.
	if old.Language != s.Language || old.Tilt != s.Tilt || old.TiltSpeed != s.TiltSpeed || old.Spacing != s.Spacing || old.CardsAt != s.CardsAt || !maps.Equal(old.Sides, s.Sides) ||
		old.PanelWidth != s.PanelWidth || old.PanelHeight != s.PanelHeight || old.Accent != s.Accent ||
		old.PanelOpacity != s.PanelOpacity ||
		old.StageList != s.StageList || old.MarkPrevious != s.MarkPrevious ||
		old.AllStages != s.AllStages || old.StagedOpacity != s.StagedOpacity || old.StagedGray != s.StagedGray ||
		old.DWMContinuousCorrection != s.DWMContinuousCorrection {
		a.redraw()
	}
	if (old.Accent != s.Accent || old.PanelOpacity != s.PanelOpacity) && a.hint != nil && a.hint.visible {
		a.hint.win.Invalidate()
	}
	// The panel's glass blurs what it last caught behind it again.
	if old.PanelBlur != s.PanelBlur {
		for _, d := range a.displays {
			if d.strip != nil {
				d.strip.reblur()
			}
		}
	}
	if old.HideWhenCovered && !s.HideWhenCovered {
		for _, d := range a.displays {
			if d.strip == nil {
				continue
			}
			strip := d.strip
			// After disabling the setting, partial coverage no longer hides
			// the strip. Fully covered strips still use the original
			// auto-hide branch, so do not cancel their slide-out or its lock.
			fullyCovered := strip.d.covered && strip.fullyCovered()
			if strip.d.covered && !fullyCovered && strip.visible && !strip.away {
				strip.lastInside = time.Now()
				strip.setShown(true)
			}
			if !fullyCovered {
				strip.edgeRevealZOrder = false
			}
			strip.edgeRaise = false
			strip.zOrderKnown = false
			strip.syncZOrder()
		}
	}
	if old.Mode != s.Mode {
		for _, d := range a.displays {
			if d.strip == nil {
				continue
			}
			// Floating-only coverage/reveal state must not survive into Fixed
			// mode (or be reused stale when switching back to Floating).
			d.strip.edgeRevealZOrder = false
			d.strip.edgeRaise = false
			d.strip.edgeReveal = false
			d.strip.edgeSince = time.Time{}
			d.strip.coverageKnown = false
			d.strip.wasFullyCovered = false
			d.strip.zOrderKnown = false
			d.strip.syncZOrder()
		}
	}
	if old.Mode != s.Mode || old.Width != s.Width {
		for _, d := range a.displays {
			if d.strip != nil {
				d.strip.relayout()
			}
		}
	}
	// The corner button is hidden till the pointer comes near it, so it
	// shows while the settings size it.
	if old.CornerWidth != s.CornerWidth {
		a.showCorner()
	}
	a.syncDisplays()
	a.syncHooks()
	a.syncCalm()
	// Hiding again starts the stages with what shows on the displays.
	if !old.HideInactive && s.HideInactive && sameGrouping(old, s) {
		a.ready = false
		after(300*time.Millisecond, a.initStage)
	}
	a.refresh()
}

const quitSettle = 600 * time.Millisecond

// shutdown puts every window back and gives the work area back. It runs
// as the app quits and as the session ends, and only once; MyGo closes
// the strips' windows itself.
func (a *App) shutdown() {
	debugf("app shutdown requested quitting=%v", a.quitting)
	if a.quitting {
		return
	}
	a.quitting = true
	a.syncCalm()
	a.syncHooks()
	for h, target := range a.minimizing {
		target.stop()
		delete(a.minimizing, h)
	}
	if a.unhookWinDesktop != nil { a.unhookWinDesktop(); a.unhookWinDesktop = nil }
	if a.unhook != nil {
		a.unhook()
	}
	if a.stopPoll != nil {
		close(a.stopPoll)
	}
	a.syncWinTab()
	debugf("parking restore-all reason=app shutdown")
	a.park.Close()
	a.park.RestoreAll()
	// Nothing will follow the windows home after this: wait for them.
	a.park.Settle(quitSettle)
	// Apps may create owner windows while the restored stage settles.
	// Recheck those HWNDs after the settle interval, not only in RestoreAll.
	a.park.RestoreLateOwnedWindows()
	for _, d := range a.displays {
		if d.strip != nil {
			d.strip.bar.Remove()
		}
	}
}
