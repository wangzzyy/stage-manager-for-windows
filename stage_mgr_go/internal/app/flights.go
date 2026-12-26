package app

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	// flightTime is how long windows fly between a card and the stage at
	// the speed the settings start with (App.flightSpan).
	flightTime = 520 * time.Millisecond
	// A window the user left by way of the system fades where it is: as
	// quickly as the system's own animation of the window they went to,
	// so that the two do not linger over each other.
	fadeTime = 200 * time.Millisecond
	// The flights and the real windows overlap for a moment at each end:
	// both show the same picture, so the overlap cannot be seen, while
	// swapping them within one frame can. Their shadows differ, so a flight
	// casts none while the real window under it casts its own.
	takeOffDelay = 40 * time.Millisecond
	landingDelay = 70 * time.Millisecond
	// How far into a flight the icons of the cards it lands in fade in, so
	// that they are in place by the time the windows are.
	iconRevealPoint = 0.3
	// How long a switch waits for its flights to be drawn before it hands
	// the real windows over anyway.
	flightTimeout = 1500 * time.Millisecond
)

// flightSpan is how long windows fly between a card and the stage, at
// the speed the settings give them.
func (a *App) flightSpan() time.Duration {
	return time.Duration(float64(flightTime) / a.settings.FlightSpeed)
}

// flightEase is a critically damped spring launched at its target and
// normalised to land on exactly 1: brisk at the start, most of the way
// early, and settling without overshoot.
func flightEase(p float64) float64 {
	const stiffness, launch = 7.5, 0.6
	spring := func(x float64) float64 { return 1 - (1+(1-launch)*x)*math.Exp(-x) }
	return spring(stiffness*min(max(p, 0), 1)) / spring(stiffness)
}

// pose is where a window shows, in screen pixels, and how far it is turned.
type pose struct {
	x, y, w, h float64
	tilt       float32
	// originY and perspective carry the card's exact projection into the
	// flight, so its final frame is geometrically identical to the card.
	originX, originY, perspective float32
}

func poseOf(r winapi.Rect) pose {
	return pose{x: float64(r.Left), y: float64(r.Top), w: float64(r.W()), h: float64(r.H()), originY: 0.5, perspective: cardPerspective}
}

// shade is the shadow under a flight: a tight ambient glow around the
// window, plus a key shadow dropped below it from the outline shrunk by
// keyInset, so that it reaches far down but hardly past the sides. Blurs
// are CSS blurs in DIPs, twice the standard deviation.
type shade struct {
	ambient, ambientBlur         float32
	key, keyBlur, keyY, keyInset float32
}

// cardShade is the shadow of a card h DIPs tall; it grows less than the card.
func cardShade(h float32) shade {
	return shade{key: 0.34, keyBlur: min(h*0.16, h*0.04+14), keyY: min(h*0.05, h*0.02+4)}
}

// windowShade matches the native DWM shadow under a real window. Windows 11
// uses the larger, lower shadow; Windows 10 uses its tighter, subtler frame
// shadow. Active frames are a little darker on both versions.
func windowShade(active bool) shade {
	if winapi.IsWindows11() {
		if active {
			return shade{ambient: 0.176, ambientBlur: 28.4, key: 0.235, keyBlur: 40.2, keyY: 37.9, keyInset: 5.7}
		}
		return shade{ambient: 0.119, ambientBlur: 14, key: 0.164, keyBlur: 42, keyY: 38.1, keyInset: 7.6}
	}
	if active {
		return shade{ambient: 0.08, ambientBlur: 8, key: 0.22, keyBlur: 12, keyY: 4, keyInset: 1.5}
	}
	return shade{ambient: 0.05, ambientBlur: 6, key: 0.16, keyBlur: 10, keyY: 3, keyInset: 2}
}

// castsShadow reports whether DWM draws a shadow around window h on the
// stage: none while it is maximized, nor around a window shaped by a
// region, as apps that draw a frame and shadow of their own are.
func castsShadow(h winapi.HWND) bool {
	maximized := winapi.IsZoomed(h)
	if winapi.IsIconic(h) {
		_, maximized, _ = winapi.RestoredRect(h)
	}
	return !maximized && winapi.CastsFrameShadow(h)
}

// arrivalShade carries a card's shadow into the flight only when the
// real window will cast a DWM frame shadow on the stage. Windows without
// one either have their own shadow drawn separately or have no shadow.
func arrivalShade(card shade, casts bool) shade {
	if !casts {
		return shade{}
	}
	return card
}

// ownShade is the shadow a window casts on the stage, if it casts one.
func ownShade(casts, active bool) shade {
	if !casts {
		return shade{}
	}
	return windowShade(active)
}

func lerpShade(a, b shade, t float32) shade {
	l := func(a, b float32) float32 { return a + (b-a)*t }
	return shade{
		ambient: l(a.ambient, b.ambient), ambientBlur: l(a.ambientBlur, b.ambientBlur),
		key: l(a.key, b.key), keyBlur: l(a.keyBlur, b.keyBlur), keyY: l(a.keyY, b.keyY), keyInset: l(a.keyInset, b.keyInset),
	}
}

// cast gives el the shadow; the zero shade casts none.
func (sh shade) cast(el ui.Element) ui.Element {
	if sh.ambient > 0 {
		el = el.Shadow(0, 0, sh.ambientBlur, 0, ui.RGBA(0, 0, 0, sh.ambient))
	}
	if sh.key > 0 {
		el = el.Shadow(0, sh.keyY, sh.keyBlur, -sh.keyInset, ui.RGBA(0, 0, 0, sh.key))
	}
	return el
}

// flight carries one window's still between the strip and the stage.
type flight struct {
	still          *ui.Bitmap
	stillAt        time.Time // capture time of the bitmap currently used by this flight
	hwnd           winapi.HWND
	from, to       pose
	shade, toShade shade
	// How opaque it shows at its from and its to. A flight with no slot of
	// its own to land in fades away; one turned back mid-way starts as
	// faded as it was.
	fromOp, toOp float32
	fadeIn       bool // comes from nowhere: it fades in early on the way
	// It fades where it is, done pace times as fast as the trip.
	fadeOut bool
	pace    float64
	// It starts over its real window, which casts its own shadow until the
	// flight takes off.
	holdsShadow bool
	// It lands as its real window, casting the shadow that window casts:
	// none unless casts, darker while its frame is drawn active, which is
	// only known once its activation comes in. A window that draws its own
	// frame, as Chromium's do, never draws it active.
	lands, casts bool
	own          *ownShadow // the shadow its app draws it in, if it draws one
	traceStep    int        // next progress milestone to log for this flight
}

// badge is an app's icon on a card that flights land in, in screen pixels.
type badge struct {
	app     string
	icon    *ui.Bitmap
	at      pose
	covered bool // a returning stage window will occupy this icon's area
}

func (f *flight) refreshStill(m *media) bool {
	if f == nil || m == nil {
		return false
	}
	st := m.still(f.hwnd)
	if st == nil || !st.at.After(f.stillAt) {
		return false
	}
	still := st.fly
	if still == nil {
		still = st.card
	}
	if still == nil {
		return false
	}
	f.still = still
	f.stillAt = st.at
	return true
}

func flightStillTime(st *still) time.Time {
	if st == nil {
		return time.Time{}
	}
	return st.at
}

// toward is the shadow f casts where it lands, as things stand now, with
// fg in the foreground: only that window may have its frame drawn active.
func (f *flight) toward(fg winapi.HWND) shade {
	switch {
	case !f.lands:
		return f.toShade
	case !f.casts:
		return shade{}
	}
	return windowShade(f.hwnd == fg && winapi.HasActiveFrame(f.hwnd))
}

// opacity is how opaque f shows p of its flight time in, e of the way.
func (f *flight) opacity(p, e float64) float32 {
	switch {
	case f.fadeIn:
		e = min(p*3, 1)
	case f.fadeOut:
		// Eased out, with no tail to linger.
		q := min(p*f.pace, 1)
		e = 1 - (1-q)*(1-q)
	}
	return f.fromOp + (f.toOp-f.fromOp)*float32(e)
}

type tripPhase uint8

const (
	tripPending tripPhase = iota
	tripHolding
	tripFlying
	tripArrived
	tripLanded
	tripStopped
	tripDone
)

var tripNext = map[tripPhase]map[tripPhase]bool{
	tripPending: {tripHolding:true,tripFlying:true},
	tripHolding: {tripFlying:true},
	tripFlying: {tripArrived:true,tripStopped:true,tripLanded:true},
	tripArrived: {tripStopped:true,tripLanded:true},
	tripLanded: {tripDone:true},
	tripStopped: {tripDone:true},
}

func (p tripPhase) String() string {
	return [...]string{"pending","holding","flying","arrived","landed","stopped","done"}[p]
}
func (p tripPhase) leadsTo(next tripPhase) bool { return tripNext[p][next] }
func (p *tripPhase) to(next tripPhase) bool {
	if !p.leadsTo(next) { return false }
	*p=next
	return true
}
func (p tripPhase) flown() bool {
	// A stopped trip is still in flight: main kept t.flying true while
	// holding its poses for the queued switch, including its shadows.
	return p == tripFlying || p == tripArrived || p == tripStopped || p == tripLanded || p == tripDone
}
func (p tripPhase) down() bool { return p==tripLanded || p==tripDone }

// trip is the course of one switch's flights: they show at their start,
// take off once they cover the real windows, and land.
type trip struct {
	phase tripPhase
	// cardPresented records which departing flights have been replaced by
	// their real strip cards. Keep each flight visible until its own card
	// has actually been built, then remove it before the card's hover
	// transform can diverge from the landing pose.
	cardPresented map[winapi.HWND]bool
	hold time.Duration
	start time.Time
	stoppedAt float64
	span time.Duration
	stats frameStats
	handoff func()
	takeOff, land, stop func()
	cancel func()
}

// progress is how far into its flight time a trip is at now.
// draws keeps a departing flight over its destination until the strip has
// built the matching card. Arriving flights still cover their native HWNDs
// through the DWM handoff delay.
func (t *trip) draws(fl flight) bool {
	if t == nil || t.phase != tripLanded || t.handoff != nil || fl.lands {
		return true
	}
	return !t.cardPresented[fl.hwnd]
}

func (t *trip) progress(now time.Time) float64 {
	switch t.phase {
	case tripStopped:
		return t.stoppedAt
	case tripPending,tripHolding:
		return 0
	}
	if t.start.IsZero() { return 0 }
	return min(float64(now.Sub(t.start))/float64(t.span),1)
}

// aloft is where a flight stopped mid-way shows, the shadow it casts and
// how opaque it is.
type aloft struct {
	at    pose
	shade shade
	op    float32
}

// at is where f shows e of the way, eased, from its from to its to.
func (f *flight) at(e float64) pose { return lerpPose(f.from, f.to, e) }

// lerpPose is e of the way from a to b.
func lerpPose(a, b pose, e float64) pose {
	// Preserve exact endpoints. Besides avoiding float32 rounding, this is
	// important for zero-sized placeholder poses whose pivot cannot be
	// reconstructed from a rectangle during interpolation.
	if e <= 0 {
		return a
	}
	if e >= 1 {
		return b
	}
	p := pose{
		x: lerp(a.x, b.x, e), y: lerp(a.y, b.y, e),
		w: lerp(a.w, b.w, e), h: lerp(a.h, b.h, e),
		tilt: a.tilt + (b.tilt-a.tilt)*float32(e),
		// Interpolate the pivot in screen coordinates, not as a fraction
		// of each independently moving window. This keeps every window in a
		// merged card on the same rotation axis throughout the flight.
		perspective: lerpPerspective(a.perspective, b.perspective, e),
	}
	pivotX := lerp(a.x+a.w*float64(a.originX), b.x+b.w*float64(b.originX), e)
	pivotY := lerp(a.y+a.h*float64(a.originY), b.y+b.h*float64(b.originY), e)
	if p.w != 0 {
		p.originX = float32((pivotX - p.x) / p.w)
	}
	if p.h != 0 {
		p.originY = float32((pivotY - p.y) / p.h)
	}
	return p
}

func lerpPerspective(a, b float32, e float64) float32 {
	// Preserve exact endpoint values: reciprocal interpolation can round
	// when converted back to float32 (for example, 1/(1/120) = 119.99999).
	if e <= 0 {
		return a
	}
	if e >= 1 {
		return b
	}
	if a <= 0 || b <= 0 {
		return a + (b-a)*float32(e)
	}
	strength := float64(1/a) + (float64(1/b)-float64(1/a))*e
	if strength <= 0 {
		return a + (b-a)*float32(e)
	}
	return float32(1 / strength)
}

// layer is a transparent window over a whole display, the strip included,
// that lets every click through. It shows the flights while a switch runs,
// and the windows of a card dragged out of the strip, which the strip's own
// window could not show beyond its edge. Another such window right under
// it, under, shows the shadows apps draw in windows of their own.
type cardLanding struct {
	d       *display
	key     string
	hwnd    winapi.HWND
	still   *ui.Bitmap
	from    pose
	started       time.Time
	handoff       func(done func(bool))
	rollback      func()
	handoffPosted bool
	handoffDone   bool
	cancelled     bool
}

type layer struct {
	owner   *flights
	landing *cardLanding
	win     *mygo.Window
	hwnd    winapi.HWND
	under   *mygo.Window
	uhwnd   winapi.HWND
	rect    winapi.Rect
	scale   float64
	shown   bool
	low     bool     // under a window rather than above all
	list    []flight // flying, from their from to their to
	badges  []badge  // the icons of the cards they land in, over them
	trip    *trip
	drag    []flight // held where their from is, under the pointer
	dragGen int
	// framed runs after each frame the layer draws, for the strips below
	// it to draw theirs (App.paintStrips).
	framed func()
	// hole is the window the flights stay clear of, rather than show
	// over, while the layer is above all.
	hole winapi.HWND
	// name is its display's, and frames measures the frames of a card
	// dragged on it, for the debug log.
	name   string
	dropped bool
	frames frameStats
	pace   pacer
}

// flights runs the flights of switches, on a layer per display.
type flights struct {
	a      *App
	layers map[string]*layer
}

func newFlights(a *App) *flights { return &flights{a: a, layers: map[string]*layer{}} }

func (f *flights) drop(device string) bool {
	l := f.layers[device]
	if l == nil {
		return false
	}
	delete(f.layers, device)
	l.dropped = true
	hadTrip := l.trip != nil
	l.release()
	for _, fl := range l.drag {
		if fl.own != nil {
			fl.own.release()
		}
	}
	if landing := l.landing; landing != nil {
		landing.cancelled = true
		l.landing = nil
		clearLandingCardState(landing)
		// Before the first overlay frame, the native handoff has not begun:
		// it is safe to roll the model transaction back immediately. Once
		// posted, its completion callback owns recovery of the real HWND.
		if !landing.handoffPosted && landing.rollback != nil {
			landing.rollback()
		}
	}
	if l.trip != nil && l.trip.cancel != nil {
		l.trip.cancel()
	}
	if l.win != nil {
		l.win.Destroy()
	}
	if l.under != nil {
		l.under.Destroy()
	}
	return hadTrip
}

// clearLandingCardState releases the hidden-card flags when its flight layer
// is retired, so re-enabling that display cannot leave an invisible card.
func clearLandingCardState(landing *cardLanding) {
	if landing == nil || landing.d == nil || landing.d.cards == nil {
		return
	}
	if st := landing.d.cards[landing.key]; st != nil {
		st.externalLayer = false
		st.externalPresented = false
		st.externalAnimating = false
		st.externalFrom = pose{}
		st.externalStarted = time.Time{}
	}
}

// recoverDroppedLanding returns a completed handoff to the desktop when its
// destination display disappeared before the overlay could finish presenting.
func (f *flights) recoverDroppedLanding(landing *cardLanding, ok bool) {
	if landing == nil {
		return
	}
	if !ok {
		if landing.rollback != nil {
			landing.rollback()
		}
		return
	}
	a := f.a
	if a == nil || !winapi.IsWindow(landing.hwnd) {
		return
	}
	// A successful in-drag handoff may still own its native drag session
	// until Windows posts MOVE-SIZE-END. The destination no longer exists,
	// so retire that session before asking the restore path to run.
	if g := a.drag; g != nil && g.h == landing.hwnd && g.toStrip {
		if g.dwell != nil {
			g.dwell.Stop()
		}
		a.drag = nil
	}
	restored := false
	if a.park != nil && a.park.IsParked(landing.hwnd) {
		restored = a.park.UnparkUnder(0, landing.hwnd)[landing.hwnd]
	}
	if state, exists := a.dragRestore[landing.hwnd]; exists {
		// The native restore transaction knows how to adapt maximized,
		// snapped and fullscreen placement to a surviving monitor. Do not
		// move its HWND with an ordinary rectangle while that retry is owned.
		a.restoreCardWindowMode(landing.hwnd, state, restored, 0)
	} else if frame := winapi.FrameBounds(landing.hwnd); winapi.MostlyOffscreen(frame) {
		bringOnScreen(landing.hwnd, frame)
	}
	delete(a.dropHomes, landing.hwnd)
	a.refreshSoon()
}

func (f *flights) layer(d *display) *layer {
	l := f.layers[d.mon.Device]
	if l != nil {
		return l
	}
	l = &layer{owner: f, framed: f.a.paintStrips, name: d.mon.Device}
	pane := func(view func(*ui.Context)) (*mygo.Window, winapi.HWND) {
		win := mygo.NewFlyout(mygo.FlyoutOptions{Tray: f.a.tray, Hidden: true, Width: 400, Height: 400, Content: ui.View(view)})
		h := winapi.HWND(win.NativeHandle())
		win.OnClose(func(e *mygo.CloseEvent) {
			if !f.a.quitting {
				e.PreventDefault()
			}
		})
		winapi.SetLayered(h)
		winapi.SetExStyleBits(h, winapi.WsExTransparent, 0)
		winapi.SetTransitionsDisabled(h, true)
		return win, h
	}
	l.win, l.hwnd = pane(l.view)
	l.under, l.uhwnd = pane(func(c *ui.Context) { c.Root().Background(ui.Transparent) })
	f.layers[d.mon.Device] = l
	return l
}

// raise puts the layer above every other window, the strip included, and
// its under window right beneath it.
func (l *layer) raise() {
	const flags = winapi.SwpNoActivate | winapi.SwpNoMove | winapi.SwpNoSize
	winapi.SetWindowPos(l.hwnd, winapi.HwndTopmost, 0, 0, 0, 0, flags)
	winapi.SetWindowPos(l.uhwnd, l.hwnd, 0, 0, 0, 0, flags)
	l.low = false
}

// lower puts the layer right under window h, and its under window beneath
// it. Ordered after a window that is not topmost, it is no longer topmost
// either, until raised.
func (l *layer) lower(h winapi.HWND) {
	const flags = winapi.SwpNoActivate | winapi.SwpNoMove | winapi.SwpNoSize
	winapi.SetWindowPos(l.hwnd, h, 0, 0, 0, 0, flags)
	winapi.SetWindowPos(l.uhwnd, l.hwnd, 0, 0, 0, 0, flags)
	l.low = true
}

// release lets go of the shadows the flights show of their apps' own.
func (l *layer) release() {
	for _, fl := range l.list {
		if fl.own != nil {
			fl.own.release()
		}
	}
}

// ownShadow is the shadow an app draws around one of its windows in a
// window of its own (catalog.ShadowWindow), which only that window's own
// picture matches: it may be darker below than on the sides and change as
// the window is activated. DWM shows it on the layer's under window as it
// is, one thumbnail per side outside the frame, so it never covers a flight.
type ownShadow struct {
	frame  winapi.Rect // the window's frame as the flight begins
	insets winapi.Rect // how far the shadow reaches past each edge
	w, h   int32       // the size of the shadow's window
	sides  [4]winapi.Thumbnail
}

func newOwnShadow(under, h winapi.HWND) *ownShadow {
	src, insets, ok := catalog.ShadowWindow(h)
	if !ok {
		return nil
	}
	r := winapi.WindowRect(src)
	o := &ownShadow{frame: winapi.FrameBounds(h), insets: insets, w: r.W(), h: r.H()}
	for i := range o.sides {
		t, ok := winapi.RegisterThumbnail(under, src)
		if !ok {
			o.release()
			return nil
		}
		o.sides[i] = t
	}
	return o
}

// show draws the shadow around a flight at at, scaled as the flight is
// from the window's frame. Coordinates are relative to origin, where the
// under window is.
func (o *ownShadow) show(origin winapi.Rect, at pose, opacity float64) {
	if opacity <= 0 || o.frame.Empty() {
		o.hide()
		return
	}
	kx, ky := at.w/float64(o.frame.W()), at.h/float64(o.frame.H())
	x, y := at.x-float64(origin.Left), at.y-float64(origin.Top)
	px := func(v float64) int32 { return int32(math.Round(v)) }
	in := o.insets
	left, top, right, bottom := px(x), px(y), px(x+at.w), px(y+at.h)
	outL, outT := px(x-float64(in.Left)*kx), px(y-float64(in.Top)*ky)
	outR, outB := px(x+at.w+float64(in.Right)*kx), px(y+at.h+float64(in.Bottom)*ky)
	// The top and bottom take the corners along.
	o.sides[0].Show(winapi.Rect{Left: outL, Top: outT, Right: outR, Bottom: top},
		winapi.Rect{Right: o.w, Bottom: in.Top}, opacity)
	o.sides[1].Show(winapi.Rect{Left: outL, Top: bottom, Right: outR, Bottom: outB},
		winapi.Rect{Top: o.h - in.Bottom, Right: o.w, Bottom: o.h}, opacity)
	o.sides[2].Show(winapi.Rect{Left: outL, Top: top, Right: left, Bottom: bottom},
		winapi.Rect{Top: in.Top, Right: in.Left, Bottom: o.h - in.Bottom}, opacity)
	o.sides[3].Show(winapi.Rect{Left: right, Top: top, Right: outR, Bottom: bottom},
		winapi.Rect{Left: o.w - in.Right, Top: in.Top, Right: o.w, Bottom: o.h - in.Bottom}, opacity)
}

func (o *ownShadow) hide() {
	for _, t := range o.sides {
		if t != 0 {
			t.Hide()
		}
	}
}

func (o *ownShadow) release() {
	for i, t := range o.sides {
		if t != 0 {
			t.Unregister()
			o.sides[i] = 0
		}
	}
}

// cardPoses returns where the given windows show in a display's strip, as
// it is laid out now. Live poses are the cards as last drawn, turned and
// lifted by the pointer over them; otherwise the cards at rest.
func (f *flights) cardPoses(d *display, ws []catalog.Window, live bool) map[winapi.HWND]pose {
	s := d.strip
	out := map[winapi.HWND]pose{}
	if s == nil || !s.visible || d.viewW == 0 {
		return out
	}
	want := map[winapi.HWND]bool{}
	for _, w := range ws {
		// A card dropped on the stage flies on from where it was let go.
		if p, ok := d.dropPoses[w.HWND]; ok {
			out[w.HWND] = p
			continue
		}
		want[w.HWND] = true
	}
	right := s.right()
	l:=s.restingLayout()
	rest, _ := cardTilts(f.a.settings.Tilt)
	for i, set := range d.sets {
		st := d.cards[set.key]
		tilt, lift := rest, float32(1)
		if live && st != nil && st.lift > 0 {
			tilt, lift = st.tilt, st.lift
		}
		card := l.cards[i]
		originY, perspective := s.cardViewpoint(card, rest, f.a.settings.Tilt)
		verticalCompensation := (0.5 - originY) * card.H * (lift - 1)
		pivotY := card.Y - verticalCompensation + originY*card.H
		pivotX := card.X
		if right {
			pivotX += card.W
		}
		if live && st != nil {
			pivotX += st.ox
		}
		for j, r := range f.a.stack(set, card, right) {
			if h := set.windows[j].HWND; want[h] {
				shown := lifted(card, r, lift, right)
				if live && st != nil {
					// The card itself is translated after its lift/scale.
					// Include that exact animated offset so the landing
					// follows the card rather than its resting layout box.
					shown.X += st.ox
					shown.Y += st.oy
				}
				x, y, w, ht := s.toScreen(shown)
				windowOriginX := float32((pivotX-shown.X)/max(shown.W, 1))
				windowOriginY := float32((float64(pivotY)-float64(shown.Y))/float64(max(shown.H, 1)))
				out[h] = pose{
					x: x, y: y, w: w, h: ht,
					tilt: tilt * turnSign(right), originX: windowOriginX, originY: windowOriginY, perspective: perspective,
				}
			}
		}
	}
	return out
}

// landingIcons returns the icons of the cards windows are flying into,
// where the strip shows them at rest, the first app's last so it is on top.
func (f *flights) landingIcons(d *display) []badge {
	s := d.strip
	if s == nil || !s.visible || d.viewW == 0 {
		return nil
	}
	right := s.right()
	l:=s.restingLayout()
	var out []badge
	for i, set := range d.sets {
		if !d.landingOf(set) {
			continue
		}
		card := l.cards[i]
		// Match the strip's card rendering: icons for a window combination
		// belong to the card, not to its most recently active window. This
		// keeps the landing flight aligned with the final card position.
		iconBase := f.a.stack(set, card, right)[0]
		if len(set.windows) > 1 {
			iconBase = card
		}
		row := iconRow(iconBase, card, len(set.apps), float32(f.a.settings.IconScale), right)
		for j := len(row) - 1; j >= 0; j-- {
			g := set.apps[j]
			if icon := f.a.media.icon(g.front()); icon != nil {
				x, y, w, h := s.toScreen(row[j])
				out = append(out, badge{app: g.app, icon: icon, at: pose{x: x, y: y, w: w, h: h}})
			}
		}
	}
	return out
}

// run plays a switch: the departing windows fly into their cards, the
// arriving ones out of theirs (from) and home. takeOff runs once the flights
// cover the real windows, land as they are drawn where they land, and done
// once they are gone. Should another switch take over mid-way, stop runs
// instead of land and done and its flights carry on from where they are.
// With fade, the departing windows fade where they are instead of flying
// into their cards; with below, the layer shows right under that window
// rather than above all. With hole, the layer stays above all and the
// flights show nowhere over that window, as if they flew under it. With
// nothing to fly, or with reduced motion, it all runs at once.
func (f *flights) run(d *display, departing, arriving []catalog.Window, from map[winapi.HWND]pose, fade bool, below, hole winapi.HWND, takeOff, land, stop, done func()) {
	f.runWithAir(d, departing, arriving, from, f.airborne(d), fade, below, hole, takeOff, land, stop, done)
}

const iconFly = 96 // fallback icon still size in DIPs

// runWithAir uses the flight poses captured when the previous switch was
// interrupted. The old layer trip is cleared as soon as its stop callback
// starts the queued switch, while that switch may still be waiting for
// still captures; querying airborne again later would lose those poses.
func (f *flights) runWithAir(d *display, departing, arriving []catalog.Window, from map[winapi.HWND]pose, air map[winapi.HWND]aloft, fade bool, below, hole winapi.HWND, takeOff, land, stop, done func()) {
	scale := d.mon.Scale()
	cardShadeAt := func(p pose) shade { return cardShade(float32(p.h / scale)) }
	// A window with no slot of its own in its card, as the fourth of an
	// app, shrinks into the card's front window and fades on the way.
	front := map[string]winapi.HWND{}
	want := slices.Clone(departing)
	for _, set := range d.sets {
		for _, g := range set.apps {
			front[g.app] = set.front().HWND
		}
		want = append(want, set.front())
	}
	to := f.cardPoses(d, want, false)
	// The flights are drawn in turn, the last on top: the windows, given
	// front first, go in from the back so that they overlap as on the
	// desktop and in the cards.
	var list []flight
	for _, w := range slices.Backward(departing) {
		st := f.a.media.still(w.HWND)
		var still *ui.Bitmap
		if st!=nil { still=st.fly } else { still=f.a.media.icon(w) }
		if still==nil { continue }
		casts := castsShadow(w.HWND)
		start:=poseOf(w.Frame)
		if st==nil {
			size:=min(float64(iconFly),start.w,start.h)
			start=pose{x:start.x+(start.w-size)/2,y:start.y+(start.h-size)/2,w:size,h:size}
		}
		fl := flight{still: still, stillAt: flightStillTime(st), hwnd: w.HWND, from: start, shade: ownShade(casts, winapi.HasActiveFrame(w.HWND)), casts: casts, holdsShadow: true, fromOp: 1, toOp: 1}
		// A window handed from a native move into its card flies from the
		// actual drop point, not the stale catalog frame from before the drag.
		if p, ok := d.dropPoses[w.HWND]; ok {
			fl.from = p
		}
		if target, ok := to[w.HWND]; ok {
			fl.to = target
		} else if p, ok := to[front[f.a.groupKey(w)]]; ok {
			fl.to, fl.toOp = p, 0
		} else {
			fl.to, fl.toOp = f.collapse(d, fl.from), 0
		}
		fl.toShade = cardShadeAt(fl.to)
		if a, ok := air[w.HWND]; ok {
			// Turned back on its way home: its real window is long gone.
			fl.from, fl.shade, fl.fromOp, fl.holdsShadow = a.at, a.shade, a.op, false
		}
		if fade {
			// Its shadow goes with it.
			fl.to, fl.toOp, fl.toShade, fl.fadeOut = fl.from, 0, fl.shade, true
		}
		list = append(list, fl)
	}
	// Keep separate directions: departing (shrinking) flights must be drawn above
	// arriving (growing) flights, because the last flight drawn is on top.
	var arrivingFlights []flight
	fg := winapi.Foreground()
	for _, w := range slices.Backward(arriving) {
		st := f.a.media.still(w.HWND)
		var still *ui.Bitmap
		if st!=nil { still=st.fly } else { still=f.a.media.icon(w) }
		if still==nil { continue }
		home := poseOf(f.a.home(w))
		start, ok := from[w.HWND]
		if st==nil&&!ok {
			size:=min(float64(iconFly),home.w,home.h)
			start=pose{x:home.x+(home.w-size)/2,y:home.y+(home.h-size)/2,w:size,h:size}
			ok=true
		}
		casts := castsShadow(w.HWND)
		fl := flight{still: still, stillAt: flightStillTime(st), hwnd: w.HWND, from: start, to: home, shade: arrivalShade(cardShadeAt(start), casts), lands: true, casts: casts, fromOp: 1, toOp: 1}
		if a, aloft := air[w.HWND]; aloft {
			// Turned back on its way into its card.
			fl.from, fl.shade, fl.fromOp = a.at, a.shade, a.op
		} else if !ok {
			// Not in a card: it grows in place.
			fl.from = pose{x: home.x + home.w*0.03, y: home.y + home.h*0.03, w: home.w * 0.94, h: home.h * 0.94}
			fl.shade, fl.fromOp, fl.fadeIn = fl.toward(fg), 0, true
		}
		arrivingFlights = append(arrivingFlights, fl)
	}
	// The layer draws flights in order, last on top. Put arriving flights
	// first and departing flights last so shrinking stays above growing.
	list = append(arrivingFlights, list...)
	if debugOn {
		for i, fl := range list {
			stillW, stillH := 0, 0
			if fl.still != nil {
				stillW, stillH = fl.still.Size()
			}
			debugf("flight plan index=%d hwnd=%x still=%v still_size=%dx%d from=%+v to=%+v from_op=%.3f to_op=%.3f fade_out=%v fade_in=%v holds_shadow=%v casts=%v lands=%v", i, fl.hwnd, fl.still != nil, stillW, stillH, fl.from, fl.to, fl.fromOp, fl.toOp, fl.fadeOut, fl.fadeIn, fl.holdsShadow, fl.casts, fl.lands)
		}
	}
	if len(list) == 0 || mygo.Theme.Preferences().ReduceMotion {
		d.dropPoses = nil
		f.endDrag(d, 0)
		takeOff()
		land()
		done()
		return
	}
	sw := newStopwatch()
	l := f.show(d)
	sw.lap("show layer")
	l.hole = hole
	if below != 0 && winapi.IsWindow(below) {
		l.lower(below)
	} else {
		// Above the strip, which a floating strip that just came out may be.
		l.raise()
	}
	// When the layer is above the stage, keep the strip immediately
	// above it. A followed switch deliberately lowers the layer beneath
	// the target window; inserting it after the TOPMOST strip here would
	// promote it back into the TOPMOST band and undo that ordering.
	if d.strip != nil && below == 0 {
		d.strip.raiseAboveFlight(l.hwnd)
	}
	// Record the actual desktop Z order after the layer and strip have been
	// positioned. In particular, a deferred foreground HWND must be below
	// the flight layer or its real surface can hide its still.
	if debugOn {
		tracked := map[winapi.HWND]string{l.hwnd: "flight-layer", l.uhwnd: "flight-under"}
		for _, fl := range list {
			tracked[fl.hwnd] = fmt.Sprintf("flight-%x", fl.hwnd)
		}
		if fg := winapi.Foreground(); fg != 0 {
			tracked[fg] = "foreground"
		}
		var desktopOrder []winapi.HWND
		winapi.EnumWindows(func(hwnd winapi.HWND) bool {
			desktopOrder = append(desktopOrder, hwnd)
			return true
		})
		var zorder []string
		for i, hwnd := range desktopOrder {
			if _, ok := tracked[hwnd]; !ok {
				continue
			}
			lo, hi := max(0, i-1), min(len(desktopOrder), i+2)
			for j := lo; j < hi; j++ {
				h := desktopOrder[j]
				zorder = append(zorder, fmt.Sprintf("%d:%x:%s:%08x:%q", j, h, tracked[h], winapi.ExStyle(h), winapi.Title(h)))
			}
		}
		debugf("flight z-order foreground=%x layer=%x under=%x windows=%v", winapi.Foreground(), l.hwnd, l.uhwnd, zorder)
	}
	l.release()
	sw.lap("order layer")
	for i := range list {
		// Without a shadow from DWM, a window may have one its app draws.
		if fl := &list[i]; !fl.casts {
			fl.own = newOwnShadow(l.uhwnd, fl.hwnd)
		}
	}
	sw.lap("app shadows")
	defer sw.report("flights: setting off")
	t := &trip{hold: takeOffDelay, span: f.a.flightSpan()}
	if !slices.ContainsFunc(list, func(fl flight) bool { return !fl.fadeOut }) {
		t.span = fadeTime
	}
	for i := range list {
		list[i].pace = float64(t.span) / float64(fadeTime)
	}
	if len(air) > 0 && !slices.ContainsFunc(list, func(fl flight) bool { return fl.holdsShadow }) {
		// Turned back mid-way, they cover no real windows: they fly on
		// at once rather than stop in the air.
		t.hold = 0
	}
	finish := func() {
		if t.phase==tripDone { return }
		t.phase=tripDone // also permits cancelling a trip dropped with its display
		if l.trip == t {
			if !l.dropped {
				l.release()
				l.win.Invalidate()
				f.hideLater(l)
			}
			l.trip, l.list, l.badges = nil, nil, nil
		}
		done()
	}
	t.cancel = finish
	t.takeOff = func() {
		if !t.phase.leadsTo(tripFlying) || l.trip!=t || l.dropped {
			return
		}
		takeOff()
		// The windows that left took the shadows their apps draw along, so
		// the flights show them from where the windows were.
		for _, fl := range list {
			if fl.own != nil && fl.holdsShadow {
				fl.own.show(l.rect, fl.from, 1)
			}
		}
		t.phase.to(tripFlying)
		l.win.Invalidate()
		// A switch requested meanwhile takes over now that every window
		// is on the layer; the next transaction reuses the in-air state.
		if f.a.queued[d] != nil {
			t.stop()
		}
	}
	t.stop = func() {
		// Before take-off the real windows are still where they were, and
		// once landed they are home again: the switch after picks up as
		// this one takes off or is done.
		at:=t.progress(time.Now())
		if !t.phase.to(tripStopped) || l.dropped { return }
		t.stoppedAt=at
		l.badges = nil
		l.win.Invalidate()
		stop()
		// Keep the stopped flights on the layer while the queued switch
		// captures its stills. The next run replaces this list and trip
		// atomically; clearing them here exposes an empty layer for the
		// duration of the capture wait.
	}
	t.land = func() {
		if !t.phase.to(tripLanded) || l.dropped { return }
		// First present a frame without flight shadows. Only then reveal the
		// real windows, whose DWM shadows take over without being doubled.
		for _, fl := range list {
			if fl.own != nil {
				fl.own.hide()
			}
		}
		t.handoff = func() {
			if l.dropped { return }
			land()
			l.win.Invalidate()
			after(landingDelay, finish)
		}
		l.win.Invalidate()
	}
	l.list, l.trip = list, t
	l.badges = f.landingIcons(d)
	l.drag = nil // a dropped card's windows fly on from where they are
	d.dropPoses = nil
	l.win.Invalidate()
	// Should the layer not draw, the windows still change places.
	after(takeOffDelay+t.span+flightTimeout, func() {
		if l.trip==t && t.phase!=tripDone && t.phase!=tripStopped {
			if debugOn {
				debugf("flights: timed out, phase=%s",t.phase)
			}
			t.takeOff()
			t.land()
		}
	})
}

// interrupt stops the switch in flight on a display, for the one asked for
// meanwhile (App.queued) to fly its windows on from where they are. One on
// another display runs its course.
func (f *flights) interrupt(d *display) {
	if l := f.layers[d.mon.Device]; l != nil && l.trip != nil && l.trip.phase!=tripStopped && l.trip.phase!=tripDone {
		l.trip.stop()
	}
}

// airborne returns where the flights of a display's stopped switch hold.
func (f *flights) airborne(d *display) map[winapi.HWND]aloft {
	out := map[winapi.HWND]aloft{}
	l := f.layers[d.mon.Device]
	if l == nil || l.trip == nil || l.trip.phase != tripStopped {
		return out
	}
	p := l.trip.stoppedAt
	e := flightEase(p)
	fg := winapi.Foreground()
	for _, fl := range l.list {
		out[fl.hwnd] = aloft{at: fl.at(e), shade: lerpShade(fl.shade, fl.toward(fg), float32(e)), op: fl.opacity(p, e)}
	}
	return out
}

// collapse is where a window with no card to land in goes: a small copy of
// it at the middle of the edge of the display its strip keeps to.
func (f *flights) collapse(d *display, p pose) pose {
	work := winapi.MonitorInfo(d.mon.Handle).Work
	w, h := p.w/6, p.h/6
	x := float64(work.Left)
	if f.a.right(d) {
		x = float64(work.Right) - w
	}
	return pose{x: x, y: float64(work.Top) + (float64(work.H())-h)/2, w: w, h: h}
}

// show puts a display's layer over the whole display: the flights go into
// and come out of the strip, which a fixed strip keeps out of the work area.
func (f *flights) show(d *display) *layer {
	l := f.layer(d)
	if l.shown {
		return l
	}
	area := winapi.MonitorInfo(d.mon.Handle).Monitor
	// One pixel short of the display, so that Windows never takes the
	// layer for an app in full screen.
	area.Bottom--
	l.rect, l.scale, l.shown, l.low = area, d.mon.Scale(), true, false
	l.win.ShowInactive()
	l.under.ShowInactive()
	winapi.SetWindowPos(l.hwnd, winapi.HwndTopmost, area.Left, area.Top, area.W(), area.H(), winapi.SwpNoActivate)
	winapi.SetWindowPos(l.uhwnd, l.hwnd, area.Left, area.Top, area.W(), area.H(), winapi.SwpNoActivate)
	return l
}

// layerLinger is how long a layer stays out, empty, once nothing shows on
// it. Showing one over a whole display holds the main thread up for some
// 10 ms, and hiding it as long: switches one after another, and a card
// dragged to and fro over the edge of two displays, would pay it every
// time, right as their frames begin.
const layerLinger = 2 * time.Second

// hideLater hides a layer once it has been empty for layerLinger, unless
// it shows something again meanwhile. While a card is dragged it waits on:
// the card may come back over its display.
func (f *flights) hideLater(l *layer) {
	after(layerLinger, func() {
		if l.dropped || l.list != nil || l.drag != nil || l.landing != nil || !l.shown {
			return
		}
		if f.a.cardDrag != nil {
			f.hideLater(l)
			return
		}
		l.shown = false
		l.win.Hide()
		l.under.Hide()
	})
}

// standBy makes a display's layer and shows it, empty, ahead of what will
// show on it; it goes again once it has been left empty for layerLinger.
// Showing a layer holds the main thread up for some 15 ms, and the first
// time some 50 ms on a 5K display, as the GPU sets its buffers up: not in
// the middle of an animation.
func (f *flights) standBy(d *display) {
	if l := f.layer(d); !l.shown {
		f.show(d)
		f.hideLater(l)
	}
}

// standByAll has the layer of every display with a strip out, for a card
// about to be dragged out of one: it may reach any of them.
func (f *flights) standByAll() {
	for _, d := range f.a.displays {
		if d.strip != nil {
			f.standBy(d)
		}
	}
}

// dragged shows the windows of a card being dragged out of display d's
// strip where they are now: on d's layer, and on that of every other
// display they reach, as they are dragged toward its strip.
// dragIntoCard flies a captured window from its live drag position into the
// card's current layout pose. The target is measured from the strip layout,
// never from a fixed screen coordinate.
// Keep the drag-to-card landing on the same spring curve as click-driven
// flights, but use a slightly shorter duration for direct-manipulation drops.
// The handoff barrier still completes before this animation clock starts.
const dragIntoCardDuration = 720 * time.Millisecond

// dragIntoCardSpan uses the same speed multiplier as click-driven flights.
func dragIntoCardSpan(speed float64) time.Duration {
	if speed <= 0 {
		speed = 1
	}
	return time.Duration(float64(dragIntoCardDuration) / speed)
}

func (f *flights) dragIntoCard(d *display, w catalog.Window, from pose, handoff func(done func(bool)), rollback func()) bool {
	if d == nil || d.strip == nil || from.w <= 0 || from.h <= 0 {
		return false
	}
	st := f.a.media.still(w.HWND)
	if st == nil || st.fly == nil {
		if debugOn {
			debugf("drag into card: no captured still for %v", w.HWND)
		}
		return false
	}
	l := f.show(d)
	// The strip normally sits above the flight layer. For this handoff the
	// full-display layer must cover the strip too, otherwise its card-sized
	// client area clips the window-sized starting frame.
	d.strip.raiseAboveFlight(l.hwnd)
	l.raise()
	cs := d.card(f.a.groupKey(w))
	cs.externalLayer = true
	cs.externalPresented = false
	cs.externalAnimating = false
	cs.externalFrom = pose{}
	cs.externalStarted = time.Time{}
	l.landing = &cardLanding{d: d, key: f.a.groupKey(w), hwnd: w.HWND, still: st.fly, from: from, handoff: handoff, rollback: rollback}
	// Lock the strip below the landing layer until the real card has been
	// presented. Pointer movement must not toggle it in and out of the
	// topmost band while the shrink is running.
	d.strip.zOrderKnown = false
	d.strip.syncZOrder()
	l.win.Invalidate()
	l.pace.frame(l.win)
	return true
}
// dragged shows the windows of a card being dragged out of display d's
// strip where they are now: on d's layer, and on that of every other
// display they reach, as they are dragged toward its strip.
func (f *flights) dragged(d *display, list []flight) {
	reach := winapi.Rect{Left: math.MaxInt32, Top: math.MaxInt32, Right: math.MinInt32, Bottom: math.MinInt32}
	for _, fl := range list {
		p := fl.from
		reach.Left, reach.Top = min(reach.Left, int32(p.x)), min(reach.Top, int32(p.y))
		reach.Right, reach.Bottom = max(reach.Right, int32(p.x+p.w)), max(reach.Bottom, int32(p.y+p.h))
	}
	for _, o := range f.a.displays {
		if o != d && !o.mon.Monitor.Intersects(reach) {
			f.clearDrag(o, 0)
			continue
		}
		if o != d && f.layers[o.mon.Device] == nil {
			continue
		}
		l := f.show(o)
		if l.low {
			l.raise()
		}
		l.hole = 0
		l.drag = list
		l.dragGen++
		// At the pace the display shows it: the strip draws a frame for
		// every move of the pointer, many more.
		l.pace.frame(l.win)
	}
}

// endDrag takes a dragged card's windows away: after delay on the layer
// of display d, the one it was dragged out of, and at once on the others.
// A switch may take them over meanwhile to fly them on, or a new drag
// begin.
func (f *flights) endDrag(d *display, delay time.Duration) {
	if f == nil {
		return
	}
	for _, o := range f.a.displays {
		if o != d {
			f.clearDrag(o, 0)
		}
	}
	f.clearDrag(d, delay)
}

// clearDrag takes the windows of a dragged card off display d's layer
// after delay.
func (f *flights) clearDrag(d *display, delay time.Duration) {
	l := f.layers[d.mon.Device]
	if l == nil || l.drag == nil {
		return
	}
	gen := l.dragGen
	clear := func() {
		if l.dragGen == gen && l.drag != nil {
			l.drag = nil
			l.win.Invalidate()
			f.hideLater(l)
		}
	}
	if delay <= 0 {
		clear()
		return
	}
	after(delay, clear)
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

func (l *layer) view(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	if l.framed != nil {
		// Posted, it runs once this frame is done.
		post(l.framed)
	}
	if debugOn {
		t0 := time.Now()
		if t := l.trip; t != nil && t.phase.flown() {
			defer func() { t.stats.built(time.Since(t0)) }()
		}
		if len(l.drag) > 0 {
			// A card dragged out of a strip shows here, frame by frame.
			l.frames.frame(c.Now(), "card dragged")
			l.frames.burst("flight layer " + l.name)
			defer func() { l.frames.built(time.Since(t0)) }()
		}
	}
	// A bounded capture can finish after the switch timeout and after the
	// flight has started. Rebind its bitmap when that newer result arrives.
	if l.owner != nil && l.owner.a != nil {
		for i := range l.list {
			l.list[i].refreshStill(l.owner.a.media)
		}
	}
	for i, f := range l.drag {
		l.draw(c, i+len(l.list), f.still, f.from, 1, cardShade(float32(f.from.h/l.scale)), 0, 0)
	}
	// Draw the window-to-card shrink on the full-display layer. The real
	// strip card is hidden until the final frame, avoiding client-area
	// clipping and a double image during the handoff.
	if landing := l.landing; landing != nil {
		d, st := landing.d, landing.d.card(landing.key)
		if d.strip != nil && d.strip.scale > 0 && st.box.W > 0 && st.box.H > 0 {
			if landing.started.IsZero() {
				logWindowDragState("flight/first-overlay-frame", landing.hwnd, c.Now(), nil)
				// The native move loop keeps moving the real HWND while the
				// window-specific screenshot is captured. Sample its frame
				// only when the first overlay frame is actually built; using
				// the earlier strip-entry position makes the still flash at
				// the window's stale drag position before the handoff.
				if live := winapi.FrameBounds(landing.hwnd); !live.Empty() {
					landing.from = poseOf(live)
				}
				landing.started = c.Now()
			}
			// Do not spend the shrink animation while the native HWND is
			// still being cancelled, parked and synchronized with DWM. Those
			// operations can take several compositor frames; advancing the
			// wall-clock animation underneath them makes the first presented
			// moving frame jump straight toward the card.
			p := 0.0
			if landing.handoffDone {
				p = min(float64(c.Now().Sub(landing.started))/float64(dragIntoCardSpan(l.owner.a.settings.FlightSpeed)), 1)
			}
			e := flightEase(p)
			// Use the same projected slot geometry as the strip card itself.
			// This includes its lift, tilt, perspective and exact window slot;
			// independently rebuilding a rectangle here makes the overlay
			// finish at a subtly different size/position from the real card.
			var to pose
			if targets := l.owner.cardPoses(d, []catalog.Window{{HWND: landing.hwnd}}, true); targets != nil {
				to = targets[landing.hwnd]
			}
			if to.w <= 0 || to.h <= 0 {
				// The strip may not have completed its first layout yet.
				// Keep the landing alive and try again on the next frame.
				l.pace.frame(l.win)
				return
			}
			// windowStill contains the bitmap in its slot without cropping.
			// Match that same contained rectangle, while preserving the
			// transformed card's pivot and perspective.
			if iw, ih := landing.still.Size(); iw > 0 && ih > 0 {
				pivotX := to.x + float64(to.originX)*to.w
				pivotY := to.y + float64(to.originY)*to.h
				aspect := float64(iw) / float64(ih)
				if to.w/to.h > aspect {
					fitW := to.h * aspect
					to.x += (to.w - fitW) / 2
					to.w = fitW
				} else {
					fitH := to.w / aspect
					to.y += (to.h - fitH) / 2
					to.h = fitH
				}
				to.originX = float32((pivotX - to.x) / to.w)
				to.originY = float32((pivotY - to.y) / to.h)
			}
			at := lerpPose(landing.from, to, e)
			l.draw(c, -9001, landing.still, at, 1, cardShade(float32(at.h/l.scale)), 0, 0)
			// This is the first complete overlay frame at the window's old
			// position. Only after it has been built may the native window
			// disappear; post runs after this frame, not when Invalidate is
			// merely requested.
			if landing.handoff != nil && !landing.handoffPosted {
				landing.handoffPosted = true
				handoff := landing.handoff
				post(func() {
					handoff(func(ok bool) {
						post(func() {
							if landing.cancelled || l.dropped {
								clearLandingCardState(landing)
								l.owner.recoverDroppedLanding(landing, ok)
								return
							}
							if l.landing != landing {
								return
							}
							if !ok {
								if landing.rollback != nil {
									landing.rollback()
								}
								st.externalLayer = false
								st.externalPresented = false
								if d.strip != nil {
									d.strip.win.Invalidate()
								}
								l.landing = nil
								if d.strip != nil {
									d.strip.zOrderKnown = false
									d.strip.syncZOrder()
								}
								l.win.Invalidate()
								if l.owner != nil {
									l.owner.hideLater(l)
								}
								return
							}
							logWindowDragState("flight/handoff-committed", landing.hwnd, time.Now(), nil)
							// Start the 720 ms shrink only after the real HWND is
							// safely parked and the handoff callback has completed.
							landing.started = time.Now()
							landing.handoffDone = true
							l.win.Invalidate()
							l.pace.frame(l.win)
						})
					})
				})
			}
			// Keep the overlay's exact final frame until the strip confirms
			// that its real card has rendered the matching resting pose. The
			// two UI windows do not necessarily present on the same frame.
			if p < 1 || !landing.handoffDone {
				l.pace.frame(l.win)
			} else if st.externalLayer {
				// Reveal the real card and request its next frame. It will
				// acknowledge from post() after building that visible frame.
				logWindowDragState("flight/reveal-real-card", landing.hwnd, time.Now(), nil)
				st.externalLayer = false
				st.externalPresented = false
				d.strip.win.Invalidate()
				l.pace.frame(l.win)
			} else if !st.externalPresented {
				l.pace.frame(l.win)
			} else {
				st.externalPresented = false
				l.landing = nil
				if d.strip != nil {
					d.strip.zOrderKnown = false
					d.strip.syncZOrder()
				}
				// The strip has already presented the real card; now clear
				// the overlay without exposing an intermediate frame.
				l.win.Invalidate()
				if l.owner != nil {
					l.owner.hideLater(l)
				}
			}
		}
		return
	}
	if len(l.list) == 0 || l.trip == nil {
		return
	}
	t := l.trip
	now := c.Now()
	p := 0.0
	switch t.phase {
	case tripPending:
		// The flights show where they start; once they surely cover
		// the real windows, those may go.
		t.phase.to(tripHolding)
		after(t.hold,t.takeOff)
	case tripStopped:
		p=t.stoppedAt
	case tripFlying,tripArrived,tripLanded:
		// The clock starts with the first frame that moves, so a late
		// frame cannot eat into the flight and make it jump.
		if t.phase==tripFlying&&t.start.IsZero(){t.start=now}
		p=t.progress(now)
		if debugOn { t.stats.frame(now,progress(p)) }
		if p<1 {
			l.pace.frame(l.win)
		} else if t.phase.to(tripArrived) {
			if debugOn { l.reportTrip(t) }
			post(t.land)
		}
	}
	e := flightEase(p)
	fg := winapi.Foreground()
	hole, cut := l.holeRect()
	type still struct {
		at pose
		op float32
		sh shade
	}
	stills := make([]still, len(l.list))
	for i, f := range l.list {
		at := f.at(e)
		op := f.opacity(p, e)
		var sh shade
		casting := !t.phase.down() && (t.phase.flown() || !f.holdsShadow)
		if casting {
			sh = lerpShade(f.shade, f.toward(fg), float32(e))
		}
		if f.own != nil {
			// The app's own shadow shows the more, the nearer the flight
			// is to the window's size and place. Its window is under the
			// layer, above the hole's: none shows while there is one.
			near := 0.0
			switch {
			case !casting || cut:
			case f.lands:
				near = e
			default:
				near = 1 - e
			}
			f.own.show(l.rect, at, near*float64(op))
		}
		stills[i] = still{at, op, sh}
	}
	// Sample each flight at five progress milestones. This records the
	// actual pose and opacity computed for the frame, without changing its
	// animation or draw order. A delayed frame may cross several milestones;
	// in that case each crossed milestone is recorded with the same actual
	// frame progress so the log does not imply an unobserved intermediate pose.
	if debugOn {
		tracePoints := [...]float64{0, 0.25, 0.5, 0.75, 1}
		for i := range l.list {
			fl, shown := &l.list[i], stills[i]
			for fl.traceStep < len(tracePoints) && p >= tracePoints[fl.traceStep] {
				milestone := tracePoints[fl.traceStep]
				w, h := 0, 0
				if fl.still != nil {
					w, h = fl.still.Size()
				}
				if debugOn {
					debugf("flight draw hwnd=%v draw_order=%d milestone=%.2f progress=%.3f at={x:%.1f y:%.1f w:%.1f h:%.1f} opacity=%.3f fade_in=%v fade_out=%v still_size=%dx%d",
					fl.hwnd, i, milestone, p, shown.at.x, shown.at.y, shown.at.w, shown.at.h, shown.op, fl.fadeIn, fl.fadeOut, w, h)
				}
				fl.traceStep++
			}
		}
	}
	if !cut {
		for i, s := range stills {
			if !t.draws(l.list[i]) {
				continue
			}
			l.draw(c, i, l.list[i].still, s.at, s.op, s.sh, 0, 0)
		}
	} else {
		// The flights show in the bands around the hole, each clipping
		// them to itself.
		for b, r := range around(ui.Rect{W: float32(float64(l.rect.W()) / l.scale), H: float32(float64(l.rect.H()) / l.scale)}, hole) {
			ui.Box(c.Key(-1-b)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Clip().Children(func() {
				for i, s := range stills {
					if !t.draws(l.list[i]) {
						continue
					}
					l.draw(c, i, l.list[i].still, s.at, s.op, s.sh, r.X, r.Y)
				}
			})
		}
	}
	// The icons fade in part of the way and hold until the strip draws its own.
	iconOp := float32(min(max((p-iconRevealPoint)*float64(t.span)/float64(fadeQuick.Duration), 0), 1))
	if iconOp > 0 {
		for _, b := range l.badges {
			x := float32((b.at.x - float64(l.rect.Left)) / l.scale)
			y := float32((b.at.y - float64(l.rect.Top)) / l.scale)
			ui.Image(c.Key(b.app), b.icon).Absolute().Left(x).Top(y).Size(float32(b.at.w/l.scale), float32(b.at.h/l.scale)).Opacity(iconOp)
		}
	}
	// post runs after this shadowless frame has been built, rather than
	// when Invalidate merely requests it. The real windows can now appear.
	if t.phase==tripLanded && t.handoff != nil {
		handoff := t.handoff
		t.handoff = nil
		post(handoff)
	}
}

// holeRect is where the hole's window shows on the layer, in its DIPs, and
// whether the flights must stay clear of it now. It follows the window as
// it is dragged, frame by frame.
func (l *layer) holeRect() (ui.Rect, bool) {
	if l.hole == 0 || !winapi.IsWindow(l.hole) {
		return ui.Rect{}, false
	}
	r := winapi.FrameBounds(l.hole)
	if r.Empty() || !r.Intersects(l.rect) {
		return ui.Rect{}, false
	}
	k := float32(l.scale)
	return ui.Rect{
		X: float32(r.Left-l.rect.Left) / k, Y: float32(r.Top-l.rect.Top) / k,
		W: float32(r.W()) / k, H: float32(r.H()) / k,
	}, true
}

// around splits area less hole into the bands above and below the hole,
// full width, and those left and right of it; empty ones are left out.
func around(area, hole ui.Rect) []ui.Rect {
	x0, y0 := max(hole.X, area.X), max(hole.Y, area.Y)
	x1, y1 := min(hole.X+hole.W, area.X+area.W), min(hole.Y+hole.H, area.Y+area.H)
	bands := []ui.Rect{
		{X: area.X, Y: area.Y, W: area.W, H: y0 - area.Y},
		{X: area.X, Y: y1, W: area.W, H: area.Y + area.H - y1},
		{X: area.X, Y: y0, W: x0 - area.X, H: y1 - y0},
		{X: x1, Y: y0, W: area.X + area.W - x1, H: y1 - y0},
	}
	return slices.DeleteFunc(bands, func(r ui.Rect) bool { return r.W <= 0 || r.H <= 0 })
}

// reportTrip logs how evenly the flights of trip t drew, and what they
// drew: the size of the stills, and of the layer.
func (l *layer) reportTrip(t *trip) {
	px := 0
	for _, fl := range l.list {
		if fl.still != nil {
			w, h := fl.still.Size()
			px += w * h
		}
	}
	t.stats.report(fmt.Sprintf("flights: %d windows, %.1f MP of stills, layer %dx%d, low=%v hole=%v",
		len(l.list), float64(px)/1e6, l.rect.W(), l.rect.H(), l.low, l.hole != 0))
}

// draw shows a window's still at a pose given in screen pixels, casting
// sh; the zero shade casts none. ox and oy are where the element it is
// drawn in sits on the layer.
func (l *layer) draw(c *ui.Context, key int, still *ui.Bitmap, at pose, op float32, sh shade, ox, oy float32) {
	x := float32((at.x-float64(l.rect.Left))/l.scale) - ox
	y := float32((at.y-float64(l.rect.Top))/l.scale) - oy
	w, h := float32(at.w/l.scale), float32(at.h/l.scale)
	radius := stillRadius(h)
	img := sh.cast(ui.Image(c.Key(key), still).Absolute().Left(x).Top(y).Size(w, h).Fit(ui.FillBox).Radius(radius))
	// Cards turn about their outer edge: a negative tilt is a card of a
	// strip on the right, turned about its right edge.
	// A flight uses the card's shared pivot, expressed in this
	// window's local coordinates. Using the outer edge of each window
	// independently would open gaps between side-by-side windows.
	originX := at.originX
	originY, perspective := at.originY, at.perspective
	// Poses that are not card landings (for example, a collapsing flight)
	// keep the original centered projection.
	if perspective <= 0 {
		originY, perspective = 0.5, cardPerspective
	}
	img.TransformOrigin(originX, originY).RotateY(at.tilt).Perspective(perspective).Opacity(op)
}
