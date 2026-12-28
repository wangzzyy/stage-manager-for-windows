package app

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/i18n"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

// cardState is what a card remembers between frames.
type cardState struct {
	dx, dy   float32 // how far it is dragged
	dragging bool
	external          bool
	externalLayer     bool
	externalPresented bool // the strip has built a visible resting card frame
	externalAnimating bool
	externalReady     bool
	externalFrom      pose
	externalStarted   time.Time
	box                ui.Rect // current layout target
	visualBox          ui.Rect // last frame's transformed bounds, used for overlap z-order
	moved    bool // the press became a drag, so it is no click
	// poses are where the card's windows show on the flight layer while
	// it is dragged, and returning that it is on its way back.
	poses     map[winapi.HWND]pose
	returning bool
	// ox is how far across the card showed moved in the last frame, and
	// follow how it followed the pointer then: not at all, kept in the
	// strip, or out of it.
	ox, oy float32
	follow follow
	// tilt and lift are how the card's windows showed in the last frame,
	// for windows flying out of it to start from.
	tilt, lift float32
	// closeHover keeps the card hovered while its transformed close button
	// settles under the pointer, without interrupting the card animation.
	closeHover bool
	// arrive is where, on the screen, a card dragged in from another
	// display's strip was let go, for it to settle into its slot from
	// there rather than come in from the edge.
	arrive winapi.Rect
	// over is whether the pointer was on the card in the last frame, and
	// shook when the stage's card was last shaken (shakeGap).
	over  bool
	shook time.Time

	// mergeFrom and mergeTo are the card's layout bounds before and after
	// a merge. The strip interpolates them directly so the reflow does not
	// depend on the UI engine retaining an element transition across frames.
	mergeFrom, mergeTo ui.Rect
	mergeStarted      time.Time
	mergeAnimating    bool
	// Suppress the UI element transition on the merge target while the merge settles.
	mergeTargetUntil time.Time
	// Keep one trailing layout slot for each card absorbed by this card.
	// This preserves the strip's scale/origin after a merge, so the remaining
	// cards close the gap without resizing or shifting the leading cards.
	mergeLayoutSlots int
	// A card switches from its still to live DWM content only after
	// remaining hovered for the configured delay, independent of tilt.
	thumbDelayTimer      *time.Timer
	thumbDelayActive     bool
	thumbDelayReady      bool
	thumbDelayGeneration uint64
	// True while this card has an actually visible live DWM preview.
	// A hover-exit refreshes the still even if the DWM fade-in was not complete.
	thumbPreviewVisible bool
	// Cache hover geometry while its inputs are unchanged; animated poses invalidate naturally as they move.
	restHoverBoundsCache, animatedHoverBoundsCache cardHoverBoundsCache
	// Keep live DWM thumbnails off both cards through merge release and reflow.
	dwmSuppressedUntil time.Time
}

type cardIconOverlay struct {
	key string
	cardKey string
	rect ui.Rect
	icon *ui.Bitmap
	shadow *ui.Bitmap
	opacity float32
}

// cardIconOverlayKey identifies an icon by its owning card, app and concrete
// window. A merged card may contain multiple groups backed by the same EXE.
func cardIconOverlayKey(cardKey, app string, hwnd winapi.HWND) string {
	return fmt.Sprintf("%s:%s:%x", cardKey, app, hwnd)
}

// collectVisibleCardIconOverlays reuses the strip's membership map across frames.
func collectVisibleCardIconOverlays(overlays []cardIconOverlay, visible map[string]bool) map[string]bool {
	if visible == nil {
		visible = make(map[string]bool, len(overlays))
	} else {
		clear(visible)
	}
	for _, item := range overlays {
		visible[item.cardKey] = true
	}
	return visible
}

// thumbView draws only app icons in a transparent sibling window. DWM keeps
// rendering live thumbnails on the strip HWND; this view is layered above it.
func (s *strip) thumbView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	// DWM can disturb the sibling HWND's stacking during thumbnail updates,
	// card reordering and popup transitions. Restore it before painting; the
	// helper skips SetWindowPos when the overlay is already correctly placed.
	s.placeThumbOverlay()
	for _, item := range s.iconOverlays {
		if item.icon == nil || item.opacity <= 0 || item.rect.W <= 0 || item.rect.H <= 0 {
			continue
		}
		r := item.rect
		if item.shadow != nil {
			iw, ih := item.icon.Size()
			sw, sh := item.shadow.Size()
			if iw > 0 && ih > 0 {
				padX := float32(sw-iw) / float32(iw) * r.W / 2
				padY := float32(sh-ih) / float32(ih) * r.H / 2
				ui.Image(c.Key("icon-shadow:"+item.key), item.shadow).Absolute().
					Left(r.X-padX).Top(r.Y-padY).Size(r.W+2*padX, r.H+2*padY).Opacity(item.opacity)
			}
		}
		ui.Image(c.Key("icon:"+item.key), item.icon).Absolute().
			Left(r.X).Top(r.Y).Size(r.W, r.H).Opacity(item.opacity)
	}
	// DWM thumbnails are updated while the strip is being built, but this
	// sibling HWND is painted later. Do not let the first DWM frame become
	// visible until the matching icon overlay has actually been presented.
	if len(s.iconOverlayPending) > 0 {
		if s.iconOverlayPresented == nil {
			s.iconOverlayPresented = make(map[string]bool)
		}
		for key := range s.iconOverlayPending {
			s.iconOverlayPresented[key] = true
		}
		clear(s.iconOverlayPending)
		if s.win != nil {
			s.win.Invalidate()
		}
	}
}

type follow int8

const (
	followNone follow = iota
	followIn
	followOut
)

// catchUp is the spring that takes up the gap between a dragged card and
// the pointer as the card leaves its strip, which held it, or comes back:
// quick, for the card is under the pointer again before it goes far. The
// gap starts from rest: what velocity Jump would make of it, jumping, is
// none the card had.
var catchUp = ui.Animation{Spring: ui.SpringOptions{Duration: 200 * time.Millisecond, Velocity: 1e-6}}

// hoverCardLift keeps tilted cards at their resting size. Flat cards retain
// the established 1.1x hover enlargement.
func hoverCardLift(tilt int) float32 {
	if tilt == 0 {
		return 1.06
	}
	return 1
}

func (d *display) card(key string) *cardState {
	st := d.cards[key]
	if st == nil {
		st = &cardState{}
		d.cards[key] = st
	}
	return st
}

// landingOf reports whether windows are flying into a card, or are out in
// the overview: either way it holds still and shows nothing till they land.
func (d *display) landingOf(s *set) bool {
	if d.inOverview {
		return true
	}
	for _, g := range s.apps {
		if d.landing[g.app] {
			return true
		}
	}
	return false
}

var (
	white      = ui.RGB(255, 255, 255)
	pillColor  = ui.RGBA(18, 18, 22, 0.72)
	shadowSoft = ui.RGBA(0, 0, 0, 0.34)
	// Cards slide to their places and come in from the display's edge,
	// here the left one. They leave at once: a card that goes is either flying to the stage, where its
	// flight takes over, or an app that closed.
	cardMotion = ui.ElementTransition{
		Animation: &ui.Snappy,
		Enter:     &ui.Motion{X: -36, Scale: 0.86},
	}
	fadeQuick = ui.Animation{Duration: 160 * time.Millisecond}
	// mergeReflow is the time uninvolved cards take to settle into the
	// tighter layout after two cards become one.
	mergeReflow = 340 * time.Millisecond
	// ghostFade is how long the card of the apps on the stage takes to become
	// a ghost, or back to a card: as long as the windows take to leave it.
	ghostFade = ui.Animation{Duration: 320 * time.Millisecond}
	// shakeSize is how far, in DIPs, the stage's card is knocked aside when
	// clicked: the strip has the room, its cards keeping stripPadLeft and
	// stripPadRight from its edges. shakeSpring lets it swing back and forth
	// about its place, about 140 ms from side to side, as a shake does: a
	// spring that bounces a lot, which stills in half a second.
	shakeSize = float32(9)
	// shakeGap is the time before the pointer coming on the stage's card
	// shakes it again: the shake takes under a second, and has the card back
	// under the pointer, which is then no news.
	shakeGap    = 800 * time.Millisecond
	shakeSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 100 * time.Millisecond, Bounce: 0.8}}
	// The badge on the card of the stage is a small green button of glass, as
	// the checks of macOS and Windows settings are: lit from the upper left,
	// with a gloss on its top, a shadow it casts on the card, and a white check
	// standing on it. It is kept light, in minty greens that end at the system
	// green rather than in the dark ones that give a button weight: on a card
	// that is a ghost, a heavy one pulls the eye from the card, and the check is
	// all it has to say.
	badgeLight  = ui.RGB(178, 248, 196)
	badgeMid    = ui.RGB(98, 222, 132)
	badgeDeep   = ui.RGB(52, 199, 89)
	badgeEdge   = ui.RGBA(30, 150, 66, 0.35)
	badgeCast   = ui.RGBA(0, 60, 20, 0.3)
	badgeGloss  = ui.RGBA(255, 255, 255, 0.55)
	badgeCheck  = ui.RGB(255, 255, 255)
	badgeEmboss = ui.RGBA(16, 120, 50, 0.35)
	// badgeTurn is how much of the card's turn the badge takes, as a share,
	// and badgePerspective how far away, in DIPs, it is seen from: the
	// closer, the more the side turned from the eye shrinks.
	badgeTurn        = float32(0.25)
	badgePerspective = float32(160)
)

// stageBadge draws the badge of the card of the stage in r, grown to its size
// by pop, from 0 to 1, and turned about its own middle by turn degrees. It
// turns itself, rather than ride in the layer of the card's windows and be
// turned back there: MyGo does not undo a turn inside a turned layer, it only
// squeezes by another. It is built of what MyGo has, which is linear
// gradients, inset shadows and the shadow below: a disc that goes from light
// at its upper left to green at its lower right, a light rim inside its top
// edge and a faint dark one inside its bottom, the gloss of a pill of white
// fading downward across its top half, and the check, white, over a copy of
// itself in green a little below, which makes it stand off the disc.
func stageBadge(c *ui.Context, r ui.Rect, pop, turn float32) {
	d := r.W
	disc := ui.Box(c.Key("badge")).Absolute().Left(r.X).Top(r.Y).Size(d, d).Radius(d/2).Scale(pop, pop).RotateY(turn).Perspective(badgePerspective).
		LinearGradient(ui.LinearGradient{Angle: 155, Stops: []ui.GradientStop{{Color: badgeLight, At: 0}, {Color: badgeMid, At: 0.45}, {Color: badgeDeep, At: 1}}}).
		Border(max(d*0.03, 0.5), badgeEdge).
		Shadow(0, d*0.08, d*0.22, 0, badgeCast).
		InsetShadow(0, d*0.05, d*0.07, 0, ui.RGBA(255, 255, 255, 0.5)).
		InsetShadow(0, -d*0.07, d*0.12, 0, ui.RGBA(20, 140, 60, 0.22)).
		PassThrough()
	disc.Children(func() {
		ui.Box(c.Key("gloss")).Absolute().Left(d*0.13).Top(d*0.05).Size(d*0.74, d*0.44).Radius(d*0.22).
			Gradient(badgeGloss, ui.RGBA(255, 255, 255, 0), 180).PassThrough()
		// The check sits a little above the middle, where the eye puts it on a
		// lit disc, and its copy a little below it.
		mark := d * 0.6
		x, y := (d-mark)/2, (d-mark)/2+d*0.02
		ui.Text(c, "✓").Absolute().Left(x).Top(y + d*0.05).Size(mark, mark).FontSize(mark*0.9).TextColor(ui.RGB(16, 120, 50)).Bold().PassThrough()
		ui.Text(c, "✓").Absolute().Left(x).Top(y).Size(mark, mark).FontSize(mark*0.9).TextColor(badgeCheck).Bold().PassThrough()
	})
}

// mergeLayoutSlotCount counts absorbed card slots for every live logical
// card, including the card currently represented by the stage. A merged set
// keeps the same layout footprint as it switches on and off the stage.
// Stale cardState entries for apps no longer in either place do not count.
func mergeLayoutSlotCount(sets []*set, stage []string, cards map[string]*cardState) int {
	active := make(map[string]struct{}, len(sets)+len(stage))
	for _, card := range sets {
		if card != nil {
			active[card.key] = struct{}{}
		}
	}
	for _, app := range stage {
		active[app] = struct{}{}
	}
	total := 0
	for key, state := range cards {
		if _, ok := active[key]; ok && state != nil {
			total += state.mergeLayoutSlots
		}
	}
	return total
}

// cardLayout is the strip's resting card layout, including logical slots
// retained by in-flight merges but excluding cards that are not live.
func (s *strip) cardLayout(w, h float32) stripLayout {
	return s.cardLayoutWithLineupExtent(w, h, s.lineupFor(w, h).extent)
}

// cardLayoutWithLineupExtent lays out the cards using the lineup height
// already calculated for this view, without rebuilding the stage-window list.
func (s *strip) cardLayoutWithLineupExtent(w, h, lineupExtent float32) stripLayout {
	d := s.d
	count := len(d.sets) + mergeLayoutSlotCount(d.sets, d.model.Stage(), d.cards)
	l := layoutStrip(count, w, h, d.scroll, float32(s.a.settings.Spacing), s.a.panel(), lineupExtent, float32(s.a.settings.CardsAt), s.right())
	if len(l.cards) > len(d.sets) {
		l.cards = l.cards[:len(d.sets)]
	}
	return l
}

func (s *strip) restingLayout() stripLayout {
	return s.cardLayout(s.d.viewW,s.d.viewH)
}

// view draws a strip: the cards of the apps off the stage, over nothing.
func (s *strip) view(c *ui.Context) {
	a, d := s.a, s.d
	c.Root().Background(ui.Transparent)
	w, h := c.Size()
	d.viewW, d.viewH = w, h
	s.iconOverlays = s.iconOverlays[:0]
	if debugOn {
		t0 := time.Now()
		s.frames.frame(c.Now(), s.motion())
		s.frames.burst("strip " + d.mon.Device)
		defer func() { s.frames.built(time.Since(t0)) }()
	}
	right := s.right()
	gap, p, at := float32(a.settings.Spacing), a.panel(), float32(a.settings.CardsAt)
	// The cards keep below the list of the stage's windows.
	staged := s.stageWindows()
	line := layoutLineup(len(staged), w, h, right)
	l := s.cardLayoutWithLineupExtent(w, h, line.extent)
	if d.scroll > l.maxScroll(h) {
		d.scroll = l.maxScroll(h)
		l = s.cardLayoutWithLineupExtent(w, h, line.extent)
	}
	d.layout = l
	slots, n, order := s.room()
	shown := l
	if n != len(d.sets) {
		shown = layoutStrip(n, w, h, d.scroll, gap, p, line.extent, at, right)
	}

	root := ui.Box(c).Absolute().Left(0).Top(0).Size(w, h)
	// Keep the hidden position explicit. A native window may stop presenting
	// frames while hidden, and MyGo's first target starts at that target.
	revealStart := -(w + 32) * turnSign(right)
	out := float32(0)
	if !s.shown {
		// A floating strip slides out over its display's edge.
		out = revealStart
	}
	var x float32
	if s.revealFromHidden {
		// Draw one off-screen frame first. Invalidating here makes the next
		// frame start the animation from this position, independent of how
		// long the window was hidden or how quickly the pointer reached it.
		root.Jump("reveal", revealStart)
		s.revealFromHidden = false
		c.Invalidate()
		x = revealStart
	} else {
		revealMotion := ui.Snappy
		if s.revealFast {
			revealMotion = ui.Animation{Duration: 140 * time.Millisecond}
		}
		x = root.AnimateTo("reveal", out, revealMotion)
		if s.shown && root.Settled("reveal") {
			s.revealFast = false
		}
	}
	// Past where it goes, a strip sliding out is out of sight: it stops
	// there rather than bounce back out of sight for a second more, and
	// its window hides once a frame finds it stopped (strip.poll). The
	// frame that stops it has already asked for the next.
	stopped := false
	if !s.shown && x != out && x*out >= out*out {
		x, stopped = root.Jump("reveal", out), true
	}
	root.Translate(x, 0)
	s.viewOffsetX = x
	s.pointerValid = s.scale > 0
	s.pointerCardKey = ""
	if s.pointerValid {
		s.pointerX, s.pointerY = s.toLocal(winapi.Cursor())
		s.pointerCardKey = cardAtPointer(s.hits, s.hitKeys, s.pointerX, s.pointerY)
	}
	s.away = !s.shown && !stopped && root.Settled("reveal")
	root.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll {
			return false
		}
		d.scroll = min(max(d.scroll+ev.DY, 0), d.layout.maxScroll(d.viewH))
		return true
	})
	hits := s.hits[:0]
	hitKeys := s.hitKeys[:0]
	footer, list := ui.Rect{}, ui.Rect{}
	s.previous = s.previousStage()
	root.Children(func() {
		if n == 0 && a.ready {
			emptyHint(c, a.tr(), w, h)
		}
		// Draw the previously hovered card last so it sits above its
		// neighbours. The cached order is rebuilt only when the layout or
		// hovered card changes, not on every animation frame.
		for _, i := range s.cardDrawOrder(order) {
			if b := s.card(c, d.sets[i], shown.cards[slots[i]]); b.W > 0 {
				hits = append(hits, b)
				hitKeys = append(hitKeys, d.sets[i].key)
			}
		}
		s.keepCardThumbnails(d.sets)
		if a.ready && !d.inOverview && a.settings.ShowOverviewButton {
			footer = s.footer(c, w, h)
		} else {
			s.footState(false, false)
		}
		// Over the cards, should they scroll up to it. DWM draws the
		// pictures over the window, so they slide with it by hand.
		list = s.lineupView(c, line, staged, x)
	})
	s.hits, s.hitKeys, s.footerHit, s.lineupHit = hits, hitKeys, footer, list
	s.visibleIconOverlayCards = collectVisibleCardIconOverlays(s.iconOverlays, s.visibleIconOverlayCards)
	visibleOverlayCards := s.visibleIconOverlayCards
	for key := range s.iconOverlayPresented {
		if !visibleOverlayCards[key] {
			delete(s.iconOverlayPresented, key)
		}
	}
	for key := range s.iconOverlayPending {
		if !visibleOverlayCards[key] {
			delete(s.iconOverlayPending, key)
		}
	}
	if s.thumbWin != nil {
		s.thumbWin.Invalidate()
	}
}

// footer draws the panel at the bottom of the strip that opens the
// overview. It comes in as the pointer nears it (strip.approach), or for a
// moment as the settings size it, so the strip looks as it does on macOS
// until it is wanted. It returns where it takes the pointer, for hit
// testing. Joined to the corner button below it, it draws the top of the
// one button the two make.
func (s *strip) footer(c *ui.Context, w, h float32) ui.Rect {
	a, d := s.a, s.d
	p := a.panel()
	joined := s.joined
	band := footerBand(w, h, p, s.right())
	r := footerButton(w, h, p, s.right())
	if joined {
		band, r = jointBand(w, h, p), jointButton(w, h, p)
	}
	el := ui.Box(c.Key("overview")).Absolute().Left(band.X).Top(band.Y).Size(band.W, band.H).Cursor(ui.CursorPointer)
	hovered, pressed := el.Hovered(), el.Pressed()
	s.footState(hovered, pressed)
	now := time.Now()
	peek := now.Before(a.panelUntil)
	// The corner button joined to it lights it up, presses it and shows
	// it as it does itself.
	if hint := s.joint(); hint != nil {
		hovered, pressed = hovered || hint.hover, pressed || hint.pressing
		peek = peek || now.Before(hint.peek)
	}
	// A click lights the panel up and lets it go with a little pop, so it
	// is seen to take the click in the moment before the overview opens.
	if el.Clicked() {
		if debugOn {
			debugf("overview panel clicked on %s", d.mon.Device)
		}
		a.requestOverview(d)
		d.flashAt = now
		if hint := s.joint(); hint != nil {
			hint.redraw()
		}
	}
	flash := d.flash(now)
	if flash > 0 {
		c.AnimationFrame()
	}
	near := s.near
	if hovered || pressed || peek {
		near = 1
	}
	op := max(el.AnimateTo("shown", near, fadeQuick), flash)
	// The glass is taken as the panel comes in, while nothing of it
	// shows yet to be taken with what is behind it.
	if near > 0 && !s.frosted {
		s.frosted = true
		s.frost(s.buttonScreen(r))
	} else if near == 0 && op == 0 {
		s.frosted = false
	}
	hot := el.AnimateTo("hot", b2f(hovered), fadeQuick)
	down := el.AnimateTo("down", b2f(pressed), panelPress)
	press := el.AnimateTo("press", 1-0.08*b2f(pressed), ui.Snappy)
	lit := max(down, flash)
	accent, outlined := a.accent()
	// Under the pointer the border takes the accent, as the corner
	// button's does; otherwise the panel keeps the faint edge it rests
	// with.
	edge := panelEdge(hot, lit, accent, outlined)
	if joined {
		s.jointFooter(c, el, band, r, op, hot, lit, accent, edge)
	} else {
		// It grows into place as it comes in.
		scale := (0.9 + 0.1*op) * press * (1 + 0.04*flash)
		bg := panelFill(float32(a.settings.PanelOpacity), hot).Mix(accent, lit)
		// Its corners round as a window's do on Windows 11, less on a
		// thin panel.
		radius := min(8, r.H/4)
		el.Children(func() {
			if b := s.glass.bmp; b != nil {
				ui.Image(c, b).Absolute().Left(r.X-band.X).Top(r.Y-band.Y).Size(r.W, r.H).Fit(ui.FillBox).
					Radius(radius).Scale(scale, scale).Opacity(op)
			}
			pane := ui.Row(c).Absolute().Left(r.X-band.X).Top(r.Y-band.Y).Size(r.W, r.H).Center().
				Radius(radius).Background(bg).Border(1, edge).
				Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.28)).Scale(scale, scale).Opacity(op)
			pane.Children(func() {
				if g := min(16, r.H*0.42, r.W*0.6); g >= 8 {
					overviewGlyph(c, g, white)
				}
			})
		})
	}
	if !s.shown {
		return ui.Rect{}
	}
	return band
}

// jointFooter draws the panel as the top of one button with the corner
// button below it (corner.go): flush with the display's left edge and the
// taskbar, outlined and rounded all round with it, as one button, but not
// between the two, and the overview's mark centered on the two. Neither
// grows nor shrinks, which would part them.
func (s *strip) jointFooter(c *ui.Context, el ui.Element, band, r ui.Rect, op, hot, lit float32, accent, edge ui.Color) {
	bg := panelFill(float32(s.a.settings.PanelOpacity), hot).Mix(accent, lit)
	below := s.cornerHeight()
	g,gh,y:=jointGlyphBox(r.H,below,r.W)
	x0, y0 := r.X-band.X, r.Y-band.Y
	el.Children(func() {
		// The glass is the whole button's: the panel shows its top.
		if b := s.glass.bmp; b != nil {
			ui.Box(c).Absolute().Left(x0).Top(y0).Size(r.W, r.H).Radius(jointRadius, jointRadius, 0, 0).Clip().Opacity(op).Children(func() {
				ui.Image(c, b).Absolute().Left(0).Top(0).Size(r.W, r.H+below).Fit(ui.FillBox)
			})
		}
		ui.Box(c).Absolute().Left(x0).Top(y0).Size(r.W, r.H).
			Radius(jointRadius, jointRadius, 0, 0).Background(bg).BorderWidth(1, 1, 0, 1).BorderColor(edge).Opacity(op)
		if y+gh <= r.H && g >= 8 {
			ui.Box(c).Absolute().Left(r.X - band.X + (r.W-g)/2).Top(r.Y - band.Y + y).Opacity(op).Children(func() {
				overviewGlyph(c, g, white)
			})
		}
	})
}

var (
	// The press shows at once; the flash of a click fades as the overview
	// opens.
	panelPress = ui.Animation{Duration: 70 * time.Millisecond}
	panelFlash = ui.Animation{Duration: 420 * time.Millisecond}
)

func b2f(v bool) float32 {
	if v {
		return 1
	}
	return 0
}

// panel is the size of the overview's panel the settings give.
func (a *App) panel() panel {
	return panel{share: float32(a.settings.PanelWidth), h: float32(a.settings.PanelHeight)}
}

// panelPeek is how long the strips show the overview's panel after the
// settings size it, though the pointer is not there.
const panelPeek = 1500 * time.Millisecond

// showPanel shows the overview's panel on every strip for a moment, as the
// settings size it, and puts it away after.
func (a *App) showPanel() {
	a.panelUntil = time.Now().Add(panelPeek)
	a.redraw()
	after(panelPeek+20*time.Millisecond, a.redraw)
}

// overviewGlyph draws the mark of the overview: four windows side by side.
func overviewGlyph(c *ui.Context, size float32, color ui.Color) {
	h, g := size*glyphAspect, size*0.14
	cw, ch := (size-g)/2, (h-g)/2
	ui.Box(c).Size(size, h).Children(func() {
		for i := 0; i < 4; i++ {
			x, y := float32(i%2)*(cw+g), float32(i/2)*(ch+g)
			ui.Box(c.Key(i)).Absolute().Left(x).Top(y).Size(cw, ch).Radius(1.6).Background(color)
		}
	})
}

func emptyHint(c *ui.Context, tr *i18n.Strings, w, h float32) {
	ui.Column(c).Absolute().Left(0).Top(h/2-30).Size(w, 60).Center().Gap(4).Children(func() {
		ui.Text(c, tr.EmptyStrip).FontSize(13).TextColor(ui.RGBA(255, 255, 255, 0.78)).Bold()
		ui.Text(c, tr.EmptyStripHint).FontSize(11).TextColor(ui.RGBA(255, 255, 255, 0.55))
	})
}


// cardViewpoint keeps the card's vertical convergence centered while the
// slider controls perspective strength. Zero uses an effectively infinite
// perspective distance (no distortion); larger values bring the vanishing
// point closer to the card.
func (s *strip) cardViewpoint(card ui.Rect, tilt float32, level int) (originY, perspective float32) {
	if s.scale <= 0 {
		return 0.5, 1_000_000
	}
	work := s.d.mon.Work
	scale := float64(s.scale)
	centerY := float64(work.Top+work.Bottom) / 2
	localCenterY := (centerY - float64(s.rect.Top)) / scale
	originY = float32((localCenterY - float64(card.Y)) / float64(max(card.H, 1)))

	level = min(max(level, 0), settings.MaxTilt)
	// Keep the camera distance fixed: the slider changes the card's inward
	// rotation, and the perspective projection itself determines its visible
	// width. With no rotation, use an effectively infinite distance so the
	// card is exactly flat.
	if level == 0 {
		return originY, 1_000_000
	}
	return originY, cardPerspective
}

// cardDrawOrder follows the cards' rendered vertical positions, not their
// destination slots. During a reorder the layout order changes immediately,
// while the cards are still crossing one another; sorting by the last rendered
// bounds keeps the visually lower card above the upper one through that motion.
// A held card stays above its neighbours until release; a hovered card is
// raised above them as usual.
func (s *strip) cardDrawOrder(order []int) []int {
	if len(order) == 0 {
		return s.drawOrder[:0]
	}

	heldKey := ""
	if drag := s.a.cardDrag; drag != nil && drag.from == s.d && !drag.done && drag.sorts() {
		heldKey = drag.key
	}
	hoverKey := ""
	for _, i := range order {
		if i >= 0 && i < len(s.d.sets) {
			if st := s.d.cards[s.d.sets[i].key]; st != nil && st.over {
				hoverKey = s.d.sets[i].key
				break
			}
		}
	}

	s.drawOrder = s.drawOrder[:0]
	hoverIndex, heldIndex := -1, -1
	for _, i := range order {
		if i < 0 || i >= len(s.d.sets) {
			continue
		}
		key := s.d.sets[i].key
		if key == hoverKey {
			hoverIndex = i
			continue
		}
		if key == heldKey {
			heldIndex = i
			continue
		}
		s.drawOrder = append(s.drawOrder, i)
	}

	centerY := func(i int) float32 {
		st := s.d.cards[s.d.sets[i].key]
		if st == nil {
			if i < len(s.d.layout.cards) {
				b := s.d.layout.cards[i]
				return b.Y + b.H/2
			}
			return 0
		}
		b := st.visualBox
		if b.W <= 0 || b.H <= 0 {
			b = st.box
		}
		return b.Y + b.H/2
	}
	slices.SortStableFunc(s.drawOrder, func(i, j int) int {
		yi, yj := centerY(i), centerY(j)
		if yi < yj {
			return -1
		}
		if yi > yj {
			return 1
		}
		return 0
	})
	if hoverIndex >= 0 {
		s.drawOrder = append(s.drawOrder, hoverIndex)
	}
	if heldIndex >= 0 && heldIndex != hoverIndex {
		s.drawOrder = append(s.drawOrder, heldIndex)
	}
	return s.drawOrder
}

// mergeReflowBounds returns the card's current interpolated bounds. If
// the strip layout changes during a merge (for example, because the merged
// card is picked for the stage), it rebases the animation from the current
// visual bounds to the new layout target. This prevents an old merge target
// from being animated to first and corrected only when the animation ends.
func mergeReflowBounds(st *cardState, target ui.Rect, now time.Time) (ui.Rect, bool) {
	if st == nil || !st.mergeAnimating {
		return target, false
	}
	interpolate := func(from, to ui.Rect, progress float32) ui.Rect {
		return ui.Rect{
			X: from.X + (to.X-from.X)*progress,
			Y: from.Y + (to.Y-from.Y)*progress,
			W: from.W + (to.W-from.W)*progress,
			H: from.H + (to.H-from.H)*progress,
		}
	}
	progressAt := func(start time.Time) float32 {
		elapsed := now.Sub(start)
		p := float32(max(elapsed, time.Duration(0))) / float32(mergeReflow)
		p = min(max(p, 0), 1)
		// Ease out: cards move decisively at first and settle gently.
		return 1 - (1-p)*(1-p)*(1-p)
	}

	if st.mergeTo.W <= 0 || st.mergeTo.H <= 0 {
		st.mergeTo = target
	} else if st.mergeTo != target {
		// Preserve the exact currently rendered position before changing
		// destinations; do not restart from the original mergeFrom.
		current := interpolate(st.mergeFrom, st.mergeTo, progressAt(st.mergeStarted))
		st.mergeFrom = current
		st.mergeTo = target
		st.mergeStarted = now
	}

	if now.Sub(st.mergeStarted) >= mergeReflow {
		return target, false
	}
	return interpolate(st.mergeFrom, st.mergeTo, progressAt(st.mergeStarted)), true
}


func mergeAge(started, now time.Time) time.Duration {
	if started.IsZero() {
		return 0
	}
	return now.Sub(started).Round(time.Millisecond)
}

func mergeRemaining(started, now time.Time) time.Duration {
	if started.IsZero() {
		return 0
	}
	return max(time.Duration(0), mergeReflow-now.Sub(started)).Round(time.Millisecond)
}

func remainingUntil(until, now time.Time) time.Duration {
	if until.IsZero() || !until.After(now) {
		return 0
	}
	return until.Sub(now).Round(time.Millisecond)
}

// card draws the card of a set of apps and handles its input. It returns
// where the card showed, in DIPs of the window, for hit testing.
// cardHoverBounds returns the axis-aligned hit region of a card after its
// perspective turn and lift. It is deliberately a conservative rectangle:
// the pointer must not fall out of the hit region merely because the visible
// card narrows while it turns.
// cardHoverMargin is the edge allowance used by both projected and flat hover bounds.
const cardHoverMargin = float32(2)

type cardHoverBoundsCache struct {
	w, h, tilt, lift, originX, originY, perspective float32
	right bool
	valid bool
	bounds ui.Rect
}

func cachedCardHoverBounds(cache *cardHoverBoundsCache, w, h, tilt, lift, originX, originY, perspective float32, right bool) ui.Rect {
	if cache.valid && cache.w == w && cache.h == h && cache.tilt == tilt && cache.lift == lift &&
		cache.originX == originX && cache.originY == originY && cache.perspective == perspective && cache.right == right {
		return cache.bounds
	}
	bounds := cardHoverBounds(w, h, tilt, lift, originX, originY, perspective, right)
	*cache = cardHoverBoundsCache{
		w: w, h: h, tilt: tilt, lift: lift, originX: originX, originY: originY,
		perspective: perspective, right: right, valid: true, bounds: bounds,
	}
	return bounds
}

func cardHoverBounds(w, h, tilt, lift, originX, originY, perspective float32, right bool) ui.Rect {
	if w <= 0 || h <= 0 {
		return ui.Rect{}
	}
	if lift <= 0 {
		lift = 1
	}
	verticalCompensation := (0.5 - originY) * h * (lift - 1)
	points := [4][2]float32{{0, 0}, {w, 0}, {0, h}, {w, h}}
	sin, cos := math.Sincos(math.Abs(float64(tilt)) * math.Pi / 180)
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := -float32(math.MaxFloat32), -float32(math.MaxFloat32)
	for _, point := range points {
		// Match the actual element transform: scale around TransformOrigin,
		// then rotate in perspective around the card's outer edge. In
		// particular, perspective scales Y around originY, not h/2; those
		// differ for cards near the top or bottom of the display.
		x := originX*w + (point[0]-originX*w)*lift
		u := x
		if right {
			u = w - x
		}
		k := perspective / (perspective + u*float32(sin))
		projectedX := u * float32(cos) * k
		if right {
			projectedX = w - projectedX
		}
		originYInElement := originY * h
		projectedY := -verticalCompensation + originYInElement +
			(point[1]-originYInElement)*lift*k
		minX, minY = min(minX, projectedX), min(minY, projectedY)
		maxX, maxY = max(maxX, projectedX), max(maxY, projectedY)
	}
	// A small margin absorbs fractional-DIP rounding at the card edges.
	return ui.Rect{X: minX - cardHoverMargin, Y: minY - cardHoverMargin, W: maxX - minX + 2*cardHoverMargin, H: maxY - minY + 2*cardHoverMargin}
}

func cardHoverContains(r ui.Rect, x, y float32) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

// cardAtPointer returns the topmost card whose actual rendered bounds contain
// the pointer. The hit list is kept in draw order, so later entries are above
// earlier ones. This prevents a neighbouring card's broad resting hover zone
// from stealing a pointer that is already over another visible card.
func cardAtPointer(hits []ui.Rect, keys []string, x, y float32) string {
	for i := min(len(hits), len(keys)) - 1; i >= 0; i-- {
		if cardHoverContains(hits[i], x, y) {
			return keys[i]
		}
	}
	return ""
}

func (s *strip) card(c *ui.Context, g *set, box ui.Rect) ui.Rect {
	a, d := s.a, s.d
	st := d.card(g.key)
	layoutBox := box
	mergeFrame := st.mergeAnimating
	// The merge owns the card's position while it reflows. Stop any velocity
	// left in the drag-offset channels so their springs cannot keep moving
	// the card underneath the manually interpolated layout bounds.
	mergePositionLocked := mergeFrame || c.Now().Before(st.mergeTargetUntil)
	if mergeFrame {
		var animating bool
		box, animating = mergeReflowBounds(st, layoutBox, c.Now())
		if animating {
			c.AnimationFrame()
		} else {
			st.mergeAnimating = false
			st.mergeFrom, st.mergeTo = ui.Rect{}, ui.Rect{}
			st.mergeStarted = time.Time{}
		}
	}
	st.box = box
	// A newly converted stage window has no previous card box. Resolve its
	// first position now, using the real layout box, before drawing anything.
	if st.external && !st.externalReady && s.scale > 0 && box.W > 0 && box.H > 0 {
		cur := winapi.Cursor()
		x := float32(float64(cur.X-s.rect.Left) / s.scale)
		y := float32(float64(cur.Y-s.rect.Top) / s.scale)
		st.dx, st.dy = s.keepIn(box,
			x-(box.X+box.W/2), y-(box.Y+box.H/2), 1.08)
		st.ox, st.follow = st.dx, followIn
		st.externalReady = true
	}
	// A card that windows are flying into shows nothing until they land.
	// It enters where it lands rather than sliding in, so that it is in
	// place when they get there.
	landing := d.landingOf(g)
	right := s.right()
	sign := turnSign(right)
	motion := cardMotion
	// A window converted from a native drag is already under the pointer.
	// Do not run the card's normal enter/position transition while that
	// external drag is active; it would look like a stage-switch animation.
	if st.external {
		motion = ui.ElementTransition{}
	}
	if landing {
		motion.Enter = nil
	} else if right && motion.Enter != nil {
		enter := *motion.Enter
		enter.X = -enter.X
		motion.Enter = &enter
	}
	// The stage's own card, in a strip that lists every stage, is a ghost
	// holding the stage's slot: nothing comes of a click on it.
	cursor := ui.CursorPointer
	if g.staged {
		cursor = ui.CursorDefault
	}
	el := ui.Box(c.Key(g.key)).Absolute().Left(box.X).Top(box.Y).Size(box.W, box.H).
		Cursor(cursor)
	// The explicit rectangle interpolation above owns the merge frame.
	// Do not let a second element transition compete with those bounds.
	// The target is not part of the manual reflow, but its element transition
	// must not compete with the merge animation around it.
	suppressCardTransition := mergePositionLocked
	if !suppressCardTransition {
		el.Transition(motion)
	}

	// A card dragged goes where it is let go (carddrag.go): back, up or
	// down the strip, onto the stage or into another display's strip.
	// Dragged tells whether the card is held, wherever the pointer is;
	// Pressed only while it is over the card.
	dx, dy, held := el.Dragged()
	if held {
		s.drag(g, st, dx, dy)
	} else if !st.external && (st.dragging || st.dx != 0 || st.dy != 0) {
		s.letGo(g, st, box)
	}
	if el.Clicked() && !st.moved {
		// Record the exact card identity and the geometry/animation state used
		// by this frame's hit test. During merge reflow, layoutBox, box and
		// visualBox can differ; that distinction is essential when diagnosing
		// a rapid click that appears to select the neighbouring card.
		if debugOn {
			queued := a.queued[d]
			var queuedNext []string
			if queued != nil {
				queuedNext = slices.Clone(queued.next)
			}
			var runningNext []string
			if a.running != nil && a.running.d == d {
				runningNext = slices.Clone(a.running.next)
			}
			debugf("card click hit display=%s key=%q title=%q apps=%v hwnds=%v staged=%v modifiers=%v moved=%v held=%v hovered=%v merge_frame=%v merge_animating=%v merge_age=%v merge_remaining=%v merge_from=%v merge_to=%v merge_target_remaining=%v layout_box=%v hit_box=%v visual_box_prev=%v stage=%v heading=%v busy=%v running_next=%v queued_next=%v",
				d.mon.Device, g.key, g.title(), g.names(), hwnds(g.windows), g.staged,
				el.ClickModifiers(), st.moved, held, el.Hovered(), mergeFrame,
				st.mergeAnimating, mergeAge(st.mergeStarted, c.Now()), mergeRemaining(st.mergeStarted, c.Now()),
				st.mergeFrom, st.mergeTo, remainingUntil(st.mergeTargetUntil, c.Now()),
				layoutBox, box, st.visualBox, d.model.Stage(), a.heading(d), a.busy, runningNext, queuedNext)
		}
		switch {
		case g.staged:
			// Nothing to switch to, and a click that does nothing looks like
			// one that was missed: the card shakes its head, as the login
			// box of macOS does for a wrong password.
			el.Jump("shake", shakeSize)
			st.shook = c.Now()
		case el.ClickModifiers()&ui.Shift != 0 && !d.model.Empty():
			// Shift-click adds the card to the stage, as on macOS.
			a.request(actJoin, d, g)
		default:
			a.request(actPick, d, g)
		}
	}
	if !held {
		st.moved = false
	}

	// The card's idle pose and its last rendered animation pose both remain
	// valid hover targets. Using their union prevents the pointer from
	// repeatedly leaving a card as its perspective width changes at the edge.
	restTilt, hoverTilt := cardTilts(a.settings.Tilt)
	originX := (1 - sign) / 2
	originY, perspective := s.cardViewpoint(box, restTilt, a.settings.Tilt)
	restHoverBounds := cachedCardHoverBounds(&st.restHoverBoundsCache, box.W, box.H, restTilt, 1, originX, originY, perspective, right)
	// At zero tilt and unit lift, the horizontal projection is the
	// untransformed card width regardless of perspective or transform origin.
	// Keep the same 2-DIP edge margin as cardHoverBounds without projecting
	// four corners and evaluating trigonometry a second time.
	restHoverBounds.X = -cardHoverMargin
	restHoverBounds.W = box.W + 2*cardHoverMargin
	animatedTilt, animatedLift := st.tilt, st.lift
	if animatedLift <= 0 {
		animatedTilt, animatedLift = restTilt, 1
	}
	animatedHoverBounds := cachedCardHoverBounds(&st.animatedHoverBoundsCache, box.W, box.H, animatedTilt, animatedLift, originX, originY, perspective, right)
	pointerX, pointerY := s.pointerX, s.pointerY
	frameBox := st.visualBox
	if frameBox.W <= 0 || frameBox.H <= 0 {
		frameBox = st.box
	}
	if frameBox.W <= 0 || frameBox.H <= 0 {
		frameBox = box
	}
	localPointerX, localPointerY := pointerX, pointerY
	if frameBox.W > 0 && frameBox.H > 0 {
		localPointerX = (pointerX-frameBox.X)/frameBox.W*box.W
		localPointerY = (pointerY-frameBox.Y)/frameBox.H*box.H
	}
	inRecognitionZone := s.pointerValid && (s.pointerCardKey == "" || s.pointerCardKey == g.key) &&
		(cardHoverContains(restHoverBounds, localPointerX, localPointerY) ||
			cardHoverContains(animatedHoverBounds, localPointerX, localPointerY))
	// A card being landed in holds still for its flights, but takes clicks:
	// one turns them back. While a card is dragged, the others take no
	// notice of the pointer passing over them as they make room: they
	// would lift, and capture their windows at full size for a switch that
	// will not come, holding the main thread up mid-drag.
	hovered := (st.closeHover || st.dragging || (el.Hovered() || inRecognitionZone || s.externalDragHoverKey == g.key) && a.cardDrag == nil) && !landing && !mergeFrame
	// The pointer coming onto the stage's card shakes it too, as a click
	// does: it has nothing to bring, and it says so before the click that
	// would ask. The shake moves the card from under the pointer and back, so
	// that it comes on it again: not within shakeGap of the last, or it would
	// shake on forever at the card's edge.
	over := hovered && !st.dragging
	wasOver := st.over
	wasThumbPreviewVisible := st.thumbPreviewVisible
	if g.staged && over && !st.over && c.Now().Sub(st.shook) > shakeGap {
		el.Jump("shake", shakeSize)
		st.shook = c.Now()
	}
	st.over = over
	// No switch follows a click on the stage's own card, so the pointer over
	// it neither turns nor lifts it, nor takes the pictures of its windows,
	// which the user is in; held and moved, it is a card like the others.
	live := hovered && (!g.staged || st.dragging)
	previewing := live && !st.dragging && !g.staged
	if previewing {
		// A switch may follow: take the pictures its flights need now, at
		// the size the card cannot show.
		a.media.preview(g.windows)
	}
	tilt := restTilt
	if live {
		tilt = hoverTilt
	}
	tiltAnimation := ui.Smooth
	tiltAnimation.Spring.Duration = time.Duration(float64(tiltAnimation.Spring.Duration) / max(a.settings.TiltSpeed, settings.MinTiltSpeed))
	if !mergeFrame {
		tilt = el.AnimateTo("tilt", tilt, tiltAnimation)
	}
	lift := float32(1)
	switch {
	case held && !st.moved && !g.staged:
		lift = 0.96
	case st.dragging:
		lift = 1.08
		if drag := a.cardDrag; drag != nil && drag.from == d && drag.key == g.key && drag.aim == aimMerge {
			lift = 0.86
		}
	case live:
		lift = hoverCardLift(a.settings.Tilt)
	}
	// Make the card being merged into visibly receive the dragged card.
	if drag := a.cardDrag; drag != nil && drag.from == d && drag.aim == aimMerge && drag.target == g.key {
		lift = 1.12
	}
	if mergeFrame {
		lift = 1
	} else {
		lift = el.AnimateTo("lift", lift, tiltAnimation)
	}
	st.tilt, st.lift = tilt, lift
	var ox, oy float32
	// Moved up or down the strip, the card stays in it, whatever way the
	// pointer strays across: the strip is hardly wider than the card. Once
	// it heads for the stage or another display, it follows the pointer
	// out. Either way it moves with the pointer, frame for frame: a spring
	// chasing it would trail behind as long as it moves. Only the gap the
	// strip's edge made between them, as the card leaves or comes back, a
	// spring takes up.
	sorting := st.dragging && a.cardDrag.sorts()
	if st.dragging {
		tx, ty := st.dx, st.dy
		mode := followOut
		if sorting {
			tx, ty = s.keepIn(box, tx, ty, lift)
			mode = followIn
		}
		if mode != st.follow {
			st.follow = mode
			el.Jump("gap", st.ox-tx)
		}
		ox, oy = el.Jump("dx", tx+el.AnimateTo("gap", 0, catchUp)), el.Jump("dy", ty)
	} else {
		st.follow = followNone
		if mergePositionLocked {
			// The merge reflow supplies the position directly. Jump both
			// offsets to zero on every frame, clearing any velocity retained
			// by the drag springs before it can leak into the reflow.
			ox, oy = el.Jump("dx", 0), el.Jump("dy", 0)
		} else {
			ox = el.AnimateTo("dx", 0, ui.Smooth)
			oy = el.AnimateTo("dy", 0, ui.Smooth)
		}
	}
	st.ox = ox
	st.oy = oy
	// The flight covers the card as it lands, so the card shows at once
	// underneath; fading it in once the flight is gone would blink. The
	// icons come in on the flight layer, above the flights.
	shown, iconOp := float32(1), float32(1)
	if landing {
		shown, iconOp = 0, 0
	}
	op := float32(1)
	if st.dragging && a.flights != nil {
		if sorting && s.holds(box, ox, oy, lift) {
			// Moved up or down the strip, the card shows here, in the same
			// frames as the cards making way for it: on the flight layer,
			// a window of its own drawn at its own times, it would lag
			// behind them and the pointer.
			if st.poses != nil {
				st.poses = nil
				a.flights.endDrag(d, 0)
			}
		} else if st.poses = s.dragPoses(g, box, ox, oy, lift, tilt); len(st.poses) > 0 {
			// Out of it, toward the stage or another display, it shows
			// on the flight layer, which reaches beyond the strip; here
			// it leaves its place empty.
			op = 0
		}
	}
	if s.leaving(g) {
		ox, oy, op = el.Jump("dx", 0), el.Jump("dy", 0), 0
	}
	if st.returning && el.Settled("dx") && el.Settled("dy") {
		st.returning = false
	}
	// Transform the real card, not a duplicate on the flight layer. Its
	// destination is recomputed from the current card box and pointer offset
	// every frame, so moving the mouse during the shrink changes the endpoint.
	// Only the card currently represented by the full-display landing
	// overlay participates in its handoff; other cards keep their own shake.
	var landingLayer *layer
	if a.flights != nil {
		if l := a.flights.layers[d.mon.Device]; l != nil && l.landing != nil && l.landing.d == d && l.landing.key == g.key {
			landingLayer = l
		}
	}
	// Reset any previous hover/click shake on the first visible handoff
	// frame. The full-display landing image has no shake transform.
	if landingLayer != nil && !st.externalLayer && !st.externalPresented {
		el.Jump("shake", 0)
	}
	shake := el.AnimateTo("shake", 0, shakeSpring)
	// The full-display landing image has no shake transform. Keep the real
	// card's handoff pose identical so a leftover shake cannot create a
	// one-pixel horizontal jump when the overlay disappears.
	if st.externalAnimating || st.externalLayer {
		shake = 0
	}
	translateX, translateY, scale := ox+shake, oy, float32(1)
	if st.externalAnimating && st.externalReady && st.externalFrom.w > 0 && s.scale > 0 {
		if st.externalStarted.IsZero() {
			st.externalStarted = c.Now()
		}
		p := min(float64(c.Now().Sub(st.externalStarted))/float64(dragIntoCardDuration), 1)
		e := flightEase(p)
		toW, toH := float64(box.W)*s.scale, float64(box.H)*s.scale
		if toW > 0 && toH > 0 {
			// The layout box is card-sized; enlarge it to the sampled window
			// dimensions first, then animate down to its resting size.
			startScale := math.Max(st.externalFrom.w/toW, st.externalFrom.h/toH)
			startScale = math.Max(startScale, 0.01)
			scale = float32(startScale + (1-startScale)*e)
			fromX := st.externalFrom.x + st.externalFrom.w/2
			fromY := st.externalFrom.y + st.externalFrom.h/2
			toX := float64(s.rect.Left) + float64(box.X+ox+box.W/2)*s.scale
			toY := float64(s.rect.Top) + float64(box.Y+oy+box.H/2)*s.scale
			centerX := fromX + (toX-fromX)*e
			centerY := fromY + (toY-fromY)*e
			translateX += float32((centerX-toX)/s.scale)
			translateY += float32((centerY-toY)/s.scale)
		}
		if p < 1 {
			c.AnimationFrame()
		} else {
			st.externalAnimating = false
			st.externalFrom = pose{}
			st.externalStarted = time.Time{}
		}
	}
	if st.externalLayer {
		op = 0
	}
	el.TransformOrigin(0.5, 0.5).Translate(translateX, translateY).Scale(scale, scale).Opacity(op)
	// The original card icons inherit op from the card element and iconOp
	// from their own overlay. The sibling overlay must use that same effective
	// opacity explicitly because it does not inherit the card element's opacity.
	iconOpacity := op * iconOp
	// Once the flight layer has exposed the real card, acknowledge only
	// after this strip frame has been built. The overlay waits for this
	// signal before removing its final image.
	if landingLayer != nil && !st.externalLayer && !st.externalPresented {
		post(func() {
			if !st.externalLayer && !st.externalPresented && landingLayer.landing != nil &&
				landingLayer.landing.d == d && landingLayer.landing.key == g.key {
				st.externalPresented = true
				landingLayer.win.Invalidate()
			}
		})
	}

	el.ContextMenu(func(m *ui.Menu) {
		tr := a.tr()
		if !g.staged {
			if m.Item(tr.PickStage).Chosen() {
				a.request(actPick, d, g)
			}
			if !d.model.Empty() && m.Item(tr.JoinStage).Chosen() {
				a.request(actJoin, d, g)
			}
		}
		if len(g.apps) > 1 && m.Item(tr.SplitSet).Chosen() {
			a.request(actSplit, d, g)
		}
		if !g.staged || len(g.apps) > 1 { m.Separator() }
		if a.settings.SeparateWindows {
			keep := func(m *ui.Menu, label string, app *group) { if exe := app.front().Exe; exe != "" && m.Item(label).Checked(a.settings.KeptTogether(exe)).Chosen() { a.request(actKeepTogether, d, newSet([]*group{app})) } }
			var apps []*group
			for _, app := range g.apps { if exe := app.front().Exe; exe != "" && !slices.ContainsFunc(apps, func(other *group) bool { return strings.EqualFold(other.front().Exe, exe) }) { apps = append(apps, app) } }
			if len(apps) == 1 { keep(m, tr.KeepTogetherLabel, apps[0]) } else if len(apps) > 1 { m.Submenu(tr.KeepTogetherLabel, func(m *ui.Menu) { for _, app := range apps { keep(m, app.name, app) } }) }
			if len(apps) > 0 { m.Separator() }
		}
		label := tr.CloseWindow
		if len(g.windows) > 1 {
			label = tr.CloseWindows
		}
		if m.Item(tr.ExcludeWindow).Chosen() {
			// Defer model and window mutations until the context-menu
			// callback has returned; refreshing here can invalidate the
			// strip while it is still being painted.
			post(func() { a.exclude(g, true) })
		}
		if m.Item(tr.ExcludeWindowSession).Chosen() {
			post(func() { a.exclude(g, false) })
		}
		if m.Item(label).Chosen() {
			a.request(actClose, d, g)
		}
	})

	// The card scales and turns about its outer edge, the one by the
	// display's edge.
	local := ui.Rect{W: box.W, H: box.H}
	stack := a.stack(g, local, right)
	// Scaling about the screen's vertical midpoint moves cards above and
	// below it in opposite directions. Counter that scale-only displacement
	// so hovering enlarges a card in place instead of pulling it toward the
	// midpoint.
	verticalCompensation := (0.5 - originY) * box.H * (lift - 1)
	// The stage's own card fades to a ghost as its apps come on the stage,
	// and back as they leave it; the icons, which tell the app, stay more
	// plainly there than its windows.
	ghost := el.AnimateTo("ghost", b2f(g.staged), ghostFade)
	fade := 1 - ghost*(1-float32(a.settings.StagedOpacity))
	gray := ghost * float32(a.settings.StagedGray)
	iconOp *= 1 - ghost*(1-float32(a.settings.StagedOpacity))/2
	// Flat cards with continuous correction are live immediately below:
	// their thumbnail blend is forced to 1, so arming the hover timer here
	// only schedules a redundant repaint and cannot affect visibility.
	// Other flat-card modes retain the original hover delay.
	flatMode := a.settings.Tilt == 0
	flatAlwaysLive := a.settings.DWMContinuousCorrection && flatMode
	if flatMode && live && !flatAlwaysLive {
		st.thumbDelayActive = true
		if !st.thumbDelayReady && st.thumbDelayTimer == nil {
			st.thumbDelayGeneration++
			generation := st.thumbDelayGeneration
			delay := cardThumbnailHoverDelayFor(a.settings.TiltSpeed)
			st.thumbDelayTimer = after(delay, func() {
				if st.thumbDelayGeneration != generation {
					return
				}
				st.thumbDelayTimer = nil
				if d.cards[g.key] == st && st.thumbDelayActive {
					st.thumbDelayReady = true
					if s.win != nil {
						s.win.Invalidate()
					}
				}
			})
		}
	} else if st.thumbDelayActive || st.thumbDelayReady || st.thumbDelayTimer != nil {
		st.thumbDelayGeneration++
		st.thumbDelayActive = false
		st.thumbDelayReady = false
		if st.thumbDelayTimer != nil {
			st.thumbDelayTimer.Stop()
			st.thumbDelayTimer = nil
		}
	}
	dwmSuppressed := st.dwmSuppressedUntil.After(c.Now())
	if !dwmSuppressed {
		st.dwmSuppressedUntil = time.Time{}
	}
	thumbTarget := cardThumbnailBlendTarget(tilt, restTilt)
	if flatMode {
		thumbTarget = cardThumbnailFlatBlendTarget(st.thumbDelayReady)
	}
	// With correction enabled and zero inward rotation, every visible card
	// keeps its live DWM image fully opaque without waiting for hover.
	// Nonzero tilt retains the existing hover/tilt transition behavior.
	if flatAlwaysLive {
		thumbTarget = 1
	} else if dwmSuppressed {
		// The UI element's layout spring is not visible to DWM. During a
		// reorder keep its native layer at zero until the still has settled.
		thumbTarget = 0
	}
	thumbFadeDuration := 600 * time.Millisecond
	if thumbTarget == 0 {
		thumbFadeDuration = 180 * time.Millisecond
	}
	// Keep thumbnail fades on the same speed multiplier as the card's tilt
	// spring, so changing TiltSpeed scales both motions together.
	thumbFadeDuration = time.Duration(float64(thumbFadeDuration) /
		max(a.settings.TiltSpeed, settings.MinTiltSpeed))
	thumbBlend := el.AnimateTo("thumbBlend", thumbTarget,
		ui.Animation{Duration: thumbFadeDuration})
	if flatAlwaysLive {
		thumbBlend = 1
	}
	draggingCard := st.dragging && cardThumbnailDragAllowed(a.cardDrag, d, g.key)
	mergeTargetCard := cardThumbnailMergeTargetAllowed(a.cardDrag, d, g.key)
	idleCard := !st.dragging && a.cardDrag == nil
	thumbOpacity := op * shown * fade * thumbBlend
	// During a held merge, keep the source card's live DWM stack and hide
	// the receiving card's stack. This exposes the dragged source above the
	// target without unregistering/re-registering it just to change DWM order.
	// The target's still image remains underneath as the merge destination.
	if (mergeTargetCard) {
		s.hideCardThumbnails(g.key)
	}

	// The icon copy lives in a sibling HWND, so its first paint trails this
	// strip frame. Arm a one-time handoff barrier before exposing DWM.
	iconOverlayEligible := a.settings.DWMContinuousCorrection && a.settings.Tilt == 0 &&
		!st.externalLayer && !g.staged && !landing &&
		(idleCard || draggingCard || mergeTargetCard) && !mergeFrame && thumbOpacity > 0
	if iconOverlayEligible && !s.iconOverlayPresented[g.key] {
		if s.iconOverlayPending == nil {
			s.iconOverlayPending = make(map[string]bool)
		}
		s.iconOverlayPending[g.key] = true
	}

	// Refresh the still on the actual hover-exit edge once the live DWM
	// preview has been visible. Do not require its fade-in to have completed:
	// even a partially visible DWM image must hand off to a fresh still.
	if wasOver && !over && wasThumbPreviewVisible && a.settings.DWMContinuousCorrection {
		hs := make([]winapi.HWND, 0, len(g.windows))
		for _, w := range g.windows {
			if winapi.IsWindow(w.HWND) {
				hs = append(hs, w.HWND)
			}
		}
		if len(hs) > 0 {
			// A hover-preview capture may still be in flight. capture() bumps
			// each HWND's sequence, so this newer exit capture supersedes it.
			a.media.capture(hs, false, false, 2*time.Second, a.redraw)
		}
	}

	st.thumbPreviewVisible = false
	if !a.settings.DWMContinuousCorrection {
		// Disabled means no live DWM registrations, not merely hidden images.
		s.dropCardThumbnails(g.key)
	} else if (!dwmSuppressed || flatAlwaysLive) && !g.staged && !landing &&
		(idleCard || draggingCard) && !mergeFrame &&
		!st.externalLayer && !st.externalAnimating && thumbBlend > 0 && !s.iconOverlayPending[g.key] {
		// Bounds is the previous frame's transformed card rectangle. The
		// element tree applies cardMotion to the still image, but DWM does not
		// inherit that transition. Use the same rendered pose for the native
		// thumbnail instead of the new layout target, which can be several
		// slots away during a reorder.
		thumbCard, needsCorrection := cardThumbnailPose(el.Bounds(), box, a.settings.DWMContinuousCorrection)
		if needsCorrection && s.win != nil {
			s.win.Invalidate()
		}
		thumbOriginY, _ := s.cardViewpoint(thumbCard, restTilt, a.settings.Tilt)
		thumbVerticalCompensation := (0.5 - thumbOriginY) * thumbCard.H * (lift - 1)
		st.thumbPreviewVisible = s.showCardThumbnails(g, stack, thumbCard, originX, thumbOriginY, thumbVerticalCompensation,
			lift, 0, 0, 1, thumbOpacity)
	} else {
		s.hideCardThumbnails(g.key)
	}
	el.Children(func() {
		// The windows fade as one picture: an element's opacity is that of
		// each shape it draws, so the stacked windows of a ghost would show
		// through each other. A cached layer is drawn as one image, at the
		// opacity of what holds it.
		shell := ui.Box(c).Absolute().Left(0).Top(0).Size(box.W, box.H).Opacity(shown * fade)
		shell.Children(func() {
			windows := ui.Box(c).Absolute().Left(0).Top(-verticalCompensation).Size(box.W, box.H).
				TransformOrigin(originX, originY).Scale(lift, lift).RotateY(tilt * sign).Perspective(perspective)
			if ghost > 0 {
				windows.Cache()
			}
			windows.Children(func() {
				s.previousMark(c, g, stack)
				for i := len(stack) - 1; i >= 0; i-- {
					h := g.windows[i].HWND
					preserveAspect := landingLayer != nil && landingLayer.landing != nil && landingLayer.landing.hwnd == h
					s.windowStill(c, g, i, stack[i], gray, preserveAspect)
				}
				// Put the close button on the window furthest toward the
				// display's outer edge, regardless of which window is in front.
				closing := el.AnimateTo("close", b2f(live && !st.dragging), fadeQuick)
				if closing > 0 {
					f := outermostWindow(stack, right)
					label := a.tr().CloseWindow
					if len(g.windows) > 1 {
						label = a.tr().CloseWindows
					}
					b := closeButton(c, cardCloseSize, cardCloseRest, label, func() { a.request(actClose, d, g) })
					// Keep the card hovered while its close button moves
					// toward the pointer's final hover pose. The card itself
					// can keep animating; no pose is frozen here.
					st.closeHover = b.Hovered() || (st.closeHover && el.Hovered())
					buttonX := f.X + f.W - cardCloseSize/2
					if right {
						// On a right-side card, put the close button at
						// the top-left corner of its leftmost window.
						buttonX = f.X - cardCloseSize/2
					}
					b.Absolute().Left(buttonX).Top(f.Y-cardCloseSize/2).
						Shadow(0, 1, 4, 0, ui.RGBA(0, 0, 0, 0.3)).Opacity(closing)
				}
			})
			if debugOn {
				// Red outlines show the resting and previous-frame animated
				// recognition zones used by the hover union above.
				ui.Box(c.Key("card-hover-rest-debug:"+g.key)).Absolute().
					Left(restHoverBounds.X).Top(restHoverBounds.Y).Size(restHoverBounds.W, restHoverBounds.H).
					Border(1, ui.RGB(255, 0, 0)).PassThrough()
				ui.Box(c.Key("card-hover-animated-debug:"+g.key)).Absolute().
					Left(animatedHoverBounds.X).Top(animatedHoverBounds.Y).Size(animatedHoverBounds.W, animatedHoverBounds.H).
					Border(1, ui.RGB(255, 0, 0)).PassThrough()
			}
		})
		// The icons of a set's apps overlap a little, the first on top.
		// For a window combination, anchor them to the card's lower corner,
		// not the front (most recently active) window: the windows may be
		// arranged anywhere within the card.
		iconBase := stack[0]
		if len(g.windows) > 1 {
			iconBase = local
		}
		row := iconRow(iconBase, local, len(g.apps), float32(a.settings.IconScale), right)
		ir := row[len(row)-1]
		// In flat live-preview mode, DWM covers the strip HWND's own
		// drawing. Mirror only the app icons into the transparent sibling
		// overlay, using the same transformed card pose as the thumbnails.
		if iconOverlayEligible && iconOpacity > 0 {
			overlayCard, _ := cardThumbnailPose(el.Bounds(), box, true)
			overlayOriginY, _ := s.cardViewpoint(overlayCard, restTilt, a.settings.Tilt)
			overlayVertical := (0.5 - overlayOriginY) * overlayCard.H * (lift - 1)
			for i, r := range row {
				w := g.apps[i].front()
				app := a.media.iconKey(w)
				icon := a.media.icon(w)
				if icon == nil {
					continue
				}
				bounds := cardThumbnailBounds(overlayCard, r, originX, overlayOriginY, overlayVertical, lift, 0, 0, 1)
				s.iconOverlays = append(s.iconOverlays, cardIconOverlay{
					key: cardIconOverlayKey(g.key, app, w.HWND), cardKey: g.key,
					rect: ui.Rect{X: float32(bounds.Left), Y: float32(bounds.Top), W: float32(bounds.W()), H: float32(bounds.H())},
					icon: icon, shadow: a.media.iconShadows[app], opacity: iconOpacity,
				})
			}
		}
		// The overlay spans the card, above the windows: it lets the
		// pointer through to them, or the button that closes them would
		// not know it is under the pointer, nor take its click.
		// The stage's card wears a green check, which is what makes the ghost
		// read as the one that is open, and is not faded with its windows. It
		// sits where the card's corner shows once the card is turned
		// (turnedPoint), and lifts with the card. A disc turned as far as the
		// card is squeezes to an oval that looks nothing like a button, and
		// one that lies flat beside a card at an angle looks pasted on: it
		// turns about itself by a share of the card's turn (badgeTurn), which
		// is not what the geometry says, and looks right. It pops in as the
		// ghost comes. Built for every card, so that the ones after it keep
		// their place in the tree as the stage comes and goes.
		badge := ui.Box(c).Absolute().Left(0).Top(-verticalCompensation).Size(box.W, box.H).
			TransformOrigin(originX, originY).Scale(lift, lift).Perspective(perspective).Opacity(shown * ghost).PassThrough()
		badge.Children(func() {
			// Anchor the stage mark to the card itself, not to the most
			// recently active window in the group. The mark stays at the
			// card's lower-left corner even when its windows are arranged
			// side by side or offset from one another.
			b := stageBadgeRect(local, float32(a.settings.IconScale), right)
			x, y := turnedPoint(b.X+b.W/2, b.Y+b.H/2, box.W, box.H, tilt, perspective, right)
			stageBadge(c, ui.Rect{X: x - b.W/2, Y: y - b.H/2, W: b.W, H: b.H}, 0.5+0.5*ghost, badgeTurn*tilt*sign)
		})
		overlay := ui.Box(c).Absolute().Left(0).Top(-verticalCompensation).Size(box.W, box.H).TransformOrigin(originX, originY).Scale(lift, lift).Perspective(perspective).Opacity(iconOp).PassThrough()
		overlay.Children(func() {
			for i := len(row) - 1; i >= 0; i-- {
				w := g.apps[i].front()
				app := a.media.iconKey(w)
				icon := a.media.icon(w)
				if icon == nil {
					continue
				}
				r := row[i]
				// Draw the pre-blurred alpha mask first. Its transparent
				// pixels preserve the icon's silhouette, including cutouts.
				// When the DWM-covered icon copy is active, draw each icon
				// only in the sibling HWND. Keeping the native copy underneath
				// would composite its shadow with the sibling shadow as DWM
				// reveals the strip again at the end of a card animation.
				if shadow := a.media.iconShadows[app]; shadow != nil {
					iw, ih := icon.Size()
					sw, sh := shadow.Size()
					if iw > 0 && ih > 0 {
						padX := float32(sw-iw) / float32(iw) * r.W / 2
						padY := float32(sh-ih) / float32(ih) * r.H / 2
						shadowImage := ui.Image(c.Key("icon-shadow:"+g.apps[i].app), shadow).Absolute().
							Left(r.X-padX).Top(r.Y-padY).Size(r.W+2*padX, r.H+2*padY)
						if iconOverlayEligible {
							shadowImage.Opacity(0)
						}
					}
				}
				iconImage := ui.Image(c.Key(g.apps[i].app), icon).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H)
				if iconOverlayEligible {
					iconImage.Opacity(0)
				}
			}
			// The name follows the icons toward the stage, when enabled.
			if a.settings.ShowCardTitles {
				label := ui.Text(c, g.title()).FontSize(12).Bold().TextColor(white).MaxLines(1).
					Absolute().Top(ir.Y+ir.H-30).Background(pillColor).Padding(3, 9).Radius(11)
				if right {
					label.Right(box.W - ir.X + 4).MaxWidth(max(ir.X, 60))
				} else {
					end := ir.X + ir.W
					label.Left(end + 4).MaxWidth(max(box.W-end, 60))
				}
				op := float32(0)
				if hovered && !st.dragging {
					op = 1
				}
				label.Opacity(label.AnimateTo("label", op, fadeQuick))
			}
		})
	})
	visualBox := el.Bounds()
	st.visualBox = visualBox
	if !s.shown {
		return ui.Rect{}
	}
	s.acknowledgeCardLanding(g, landing)
	return visualBox
}

// acknowledgeCardLanding lets the flight layer retire each departing image
// only after this strip frame has built the corresponding real card. This
// prevents the final, resting flight pose from lingering underneath a card
// that has already begun its pointer-hover tilt animation.
func (s *strip) acknowledgeCardLanding(g *set, landing bool) {
	if landing || g == nil || s.a.flights == nil {
		return
	}
	l := s.a.flights.layers[s.d.mon.Device]
	if l == nil || l.trip == nil {
		return
	}
	t := l.trip
	if t.phase != tripLanded || t.handoff != nil {
		return
	}
	var presented []winapi.HWND
	for _, fl := range l.list {
		if fl.lands || t.cardPresented[fl.hwnd] {
			continue
		}
		for _, w := range g.windows {
			if w.HWND == fl.hwnd {
				presented = append(presented, fl.hwnd)
				break
			}
		}
	}
	if len(presented) == 0 {
		return
	}
	post(func() {
		if l.trip != t || t.phase != tripLanded || t.handoff != nil {
			return
		}
		if t.cardPresented == nil {
			t.cardPresented = make(map[winapi.HWND]bool)
		}
		changed := false
		for _, hwnd := range presented {
			if !t.cardPresented[hwnd] {
				t.cardPresented[hwnd] = true
				changed = true
			}
		}
		if changed {
			// This is a one-shot removal, not another animation frame. The
			// invalidation already schedules the layer to clear its old pixels;
			// asking the pacer as well would enqueue a second full-display paint
			// after DwmFlush, competing with the card's hover animation.
			l.win.Invalidate()
		}
	})
}


// outermostWindow returns the window nearest the display's outer edge.
// A left strip's outer edge is the smallest X; a right strip's is the
// largest right edge. Keep the close button attached to that actual window,
// rather than to the union of the windows or whichever one is in front.
func outermostWindow(windows []ui.Rect, right bool) ui.Rect {
	if len(windows) == 0 {
		return ui.Rect{}
	}
	outer := windows[0]
	for _, r := range windows[1:] {
		// The card's outer edge is away from the stage: right edge on
		// a left strip, left edge on a right strip.
		if (!right && r.X+r.W > outer.X+outer.W) || (right && r.X < outer.X) {
			outer = r
		}
	}
	return outer
}

// The button that closes a card's windows: grey and see-through, so that
// it shows over a window of any color without hiding much of it.
const cardCloseSize = 20

var cardCloseRest = ui.RGBA(60, 60, 66, 0.6)

// previousStage returns the first app of the set the stage last left, as
// its card is marked (settings.MarkPrevious), or "" for none. Any way off
// the stage counts, a click on a card, Alt+Tab, the taskbar or the
// wallpaper: whichever way the user went off on a detour, the mark shows
// the way back.
func (s *strip) previousStage() string {
	if !s.a.settings.MarkPrevious {
		return ""
	}
	if prev := s.d.model.Previous(); len(prev) > 0 {
		return prev[0]
	}
	return ""
}

// previousMark draws a dashed outline around a card's windows if its set
// is the stage last left, fading in and out as the mark moves to another
// card. It is drawn with the windows, so it turns and lifts as they do,
// and shows no sooner than they land.
func (s *strip) previousMark(c *ui.Context, g *set, stack []ui.Rect) {
	marked := s.previous != "" && slices.ContainsFunc(g.apps, func(app *group) bool { return app.app == s.previous })
	r, radius := markRect(stack)
	color := s.outline(markColor)
	el := ui.Box(c.Key("previous")).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
		Radius(radius).Border(markWidth, color).BorderStyle(ui.BorderDashed)
	el.Opacity(el.AnimateTo("shown", b2f(marked), markFade))
}

// outline is the color of a thin line drawn on the strip: the accent the
// panel and the corner take, or fallback when the user turned the accent off.
func (s *strip) outline(fallback ui.Color) ui.Color {
	accent, on := s.a.accent()
	if !on {
		return fallback
	}
	// A saturated accent such as purple or blue is dark to the eye on the
	// strip's black, so a thin line of it nearly vanishes: lighten it.
	return accent.Mix(ui.RGB(255, 255, 255), markLighten)
}

var (
	// markColor is the dashed outline of the stage last left when the user
	// has turned the accent off: white, as the cards' labels are. Otherwise
	// the outline takes the accent, like the panel and the corner do.
	markColor = ui.RGBA(255, 255, 255, 0.85)
	// markWidth is the outline's width; MyGo sizes a dash at about three
	// times it, so a thicker line also has longer dashes.
	markWidth = float32(2)
	// markLighten is how far the accent is mixed toward white for the outline.
	markLighten = float32(0.4)
	markFade    = ui.Animation{Duration: 240 * time.Millisecond}
)

// motion says what moves in the strip, for the debug log.
func (s *strip) motion() string {
	c := s.a.cardDrag
	switch {
	case s.dragging:
		return "card dragged"
	case c != nil && c.done && c.to == s.d:
		return "card let go"
	case c != nil && c.to == s.d:
		return "card dragged in"
	case s.d.inOverview:
		return "overview"
	case s.a.busy:
		return "switch"
	}
	return "cards"
}

// dragPoses puts the stills of a dragged card's windows on the flight
// layer where the card shows, offset by the drag, and returns where.
func (s *strip) dragPoses(g *set, box ui.Rect, ox, oy, lift, tilt float32) map[winapi.HWND]pose {
	right := s.right()
	card := ui.Rect{X: box.X + ox, Y: box.Y + oy, W: box.W, H: box.H}
	stack := s.a.stack(g, card, right)
	poses := map[winapi.HWND]pose{}
	var list []flight
	for i := len(stack) - 1; i >= 0; i-- {
		w := g.windows[i]
		st := s.a.media.still(w.HWND)
		if st == nil {
			continue
		}
		x, y, pw, ph := s.toScreen(lifted(card, stack[i], lift, right))
		p := pose{x: x, y: y, w: pw, h: ph, tilt: tilt * turnSign(right)}
		poses[w.HWND] = p
		list = append(list, flight{still: st.fly, from: p})
	}
	if len(list) > 0 {
		s.a.flights.dragged(s.d, list)
	}
	return poses
}

// grayOver keys the gray copy of a window's still, drawn over it.
type grayOver struct{ h winapi.HWND }

// frosted is the softly translucent pane used when a window has no still.
func frosted(c *ui.Context,key any) ui.Element {
	return ui.Column(c.Key(key)).
		Background(ui.RGBA(250,250,252,0.2)).
		Border(1,ui.RGBA(255,255,255,0.3))
}

// windowStill draws the i-th window of a card: its still, or while it has
// none, a frosted pane with its app's icon. Gray, from 0 to 1, is how far
// the still goes gray: the built-in grayscale is all or nothing, so a gray
// copy of it is drawn over it, that much opaque.
func (s *strip) windowStill(c *ui.Context, g *set, i int, r ui.Rect, gray float32, preserveAspect bool) {
	w := g.windows[i]
	radius := stillRadius(r.H)
	if st := s.a.media.still(w.HWND); st != nil {
		x, y, width, height := r.X, r.Y, r.W, r.H
		if preserveAspect {
			if iw, ih := st.card.Size(); iw > 0 && ih > 0 {
				scale := min(float64(r.W)/float64(iw), float64(r.H)/float64(ih))
				width, height = float32(float64(iw)*scale), float32(float64(ih)*scale)
				x += (r.W - width) / 2
				y += (r.H - height) / 2
			}
		}
		img := cardShade(r.H).cast(ui.Image(c.Key(w.HWND), st.card).Absolute().Left(x).Top(y).Size(width, height).Radius(radius))
		if !preserveAspect {
			img.Fit(ui.FillBox)
		}
		if gray > 0.005 {
			grayImg := ui.Image(c.Key(grayOver{w.HWND}), st.card).Absolute().Left(x).Top(y).Size(width, height).
				Radius(radius).Grayscale().Opacity(gray)
			if !preserveAspect {
				grayImg.Fit(ui.FillBox)
			}
		}
		return
	}
	pane := cardShade(r.H).cast(frosted(c,w.HWND)).Absolute().Left(r.X).Top(r.Y).Size(r.W,r.H).Radius(radius).Center().Gap(4).Padding(6)
	pane.Children(func() {
		if icon := s.a.media.icon(w); icon != nil && i < len(g.apps) {
			sz := min(r.H*0.38, 48)
			ui.Image(c, icon).Size(sz, sz).Opacity(0.85)
		}
		if i < len(g.apps) && r.H > 60 {
			ui.Text(c, w.Title).FontSize(10).TextColor(ui.RGBA(255, 255, 255, 0.8)).MaxLines(1).TextAlign(ui.Center)
		}
	})
}

// isFloating reports whether strips float over the desktop.
func (a *App) isFloating() bool { return a.settings.Mode == settings.Floating }
