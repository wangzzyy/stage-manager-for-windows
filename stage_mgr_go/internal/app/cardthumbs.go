package app

import (
	"math"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)


type mergeThumbnailAnimation struct {
	set *set
	from, to ui.Rect
	lift float32
	started time.Time
}

func (s *strip) beginMergeThumbnailAnimation(source, target *set, now time.Time) {
	if source == nil || target == nil || s.a.settings.Tilt != 0 {
		return
	}
	sourceState, targetState := s.d.cards[source.key], s.d.cards[target.key]
	if sourceState == nil || targetState == nil || sourceState.box.W <= 0 || targetState.box.W <= 0 {
		return
	}
	from := sourceState.box
	from.X += sourceState.ox
	from.Y += sourceState.oy
	to := targetState.box
	to.X += targetState.ox
	to.Y += targetState.oy
	s.mergeThumb = &mergeThumbnailAnimation{
		set: source, from: from, to: to,
		lift: max(sourceState.lift, float32(0.01)), started: now,
	}
	// At zero tilt the live thumbnails are hosted below the strip UI.
	// Keep the host above it only for the short merge-out animation.
	winapi.SetWindowPos(s.thumbHWND, winapi.HwndTopmost, 0, 0, 0, 0,
		winapi.SwpNoMove|winapi.SwpNoSize|winapi.SwpNoActivate)
}

func (s *strip) drawMergeThumbnailAnimation(c *ui.Context) {
	anim := s.mergeThumb
	if anim == nil {
		return
	}
	p := float32(c.Now().Sub(anim.started)) / float32(mergeReflow)
	p = min(max(p, 0), 1)
	eased := 1 - (1-p)*(1-p)*(1-p)
	centerX := anim.from.X + anim.from.W/2 + (anim.to.X+anim.to.W/2-anim.from.X-anim.from.W/2)*eased
	centerY := anim.from.Y + anim.from.H/2 + (anim.to.Y+anim.to.H/2-anim.from.Y-anim.from.H/2)*eased
	card := ui.Rect{X:centerX-anim.from.W/2, Y:centerY-anim.from.H/2, W:anim.from.W, H:anim.from.H}
	stack := s.a.stack(anim.set, ui.Rect{W:anim.from.W, H:anim.from.H}, s.right())
	scale := max(1-eased*0.94, float32(0.06))
	originY, _ := s.cardViewpoint(card, 0, 0)
	originX := (1 - turnSign(s.right())) / 2
	s.showCardThumbnails(anim.set, stack, card, originX, originY, 0,
		anim.lift, s.viewOffsetX, 0, scale, 1-eased)
	if p < 1 {
		c.AnimationFrame()
		return
	}
	s.dropCardThumbnails(anim.set.key)
	s.mergeThumb = nil
	winapi.SetWindowPos(s.thumbHWND, s.hwnd, 0, 0, 0, 0,
		winapi.SwpNoMove|winapi.SwpNoSize|winapi.SwpNoActivate)
}

// cardThumbnailBounds maps a window rectangle in the card's local layout to
// the strip client area. The card and its window group have independent scale
// origins; applying both transforms here keeps the DWM image registered to the
// existing card drawing without changing the card's hit testing or merge model.
func cardThumbnailBounds(card, window ui.Rect, originX, originY, verticalCompensation, lift, dx, dy, outerScale float32) winapi.Rect {
	innerX := originX*card.W + (window.X-originX*card.W)*lift
	innerY := -verticalCompensation + originY*card.H + (window.Y-originY*card.H)*lift
	x := card.X + card.W/2 + (innerX-card.W/2)*outerScale + dx
	y := card.Y + card.H/2 + (innerY-card.H/2)*outerScale + dy
	w := window.W * lift * outerScale
	h := window.H * lift * outerScale
	px := func(v float32) int32 { return int32(math.Round(float64(v))) }
	return winapi.Rect{Left: px(x), Top: px(y), Right: px(x+w), Bottom: px(y+h)}
}

// clipCardThumbnail keeps the native overlay inside the card's own layout slot.
// DWM composes thumbnails above the entire destination HWND, not just above the
// card. Clipping both destination and source prevents a lifted window from
// covering neighboring cards, the stage list, or strip controls. The source
// crop preserves the original image scale instead of squeezing it into the
// clipped destination.
func clipCardThumbnail(dest, source, clip winapi.Rect) (winapi.Rect, winapi.Rect, bool) {
	original := dest
	dest.Left = max(dest.Left, clip.Left)
	dest.Top = max(dest.Top, clip.Top)
	dest.Right = min(dest.Right, clip.Right)
	dest.Bottom = min(dest.Bottom, clip.Bottom)
	if dest.Right <= dest.Left || dest.Bottom <= dest.Top ||
		original.Right <= original.Left || original.Bottom <= original.Top {
		return winapi.Rect{}, winapi.Rect{}, false
	}
	sourceWidth := source.Right - source.Left
	sourceHeight := source.Bottom - source.Top
	destWidth := original.Right - original.Left
	destHeight := original.Bottom - original.Top
	leftCrop := int32(math.Round(float64(sourceWidth) * float64(dest.Left-original.Left) / float64(destWidth)))
	rightCrop := int32(math.Round(float64(sourceWidth) * float64(original.Right-dest.Right) / float64(destWidth)))
	topCrop := int32(math.Round(float64(sourceHeight) * float64(dest.Top-original.Top) / float64(destHeight)))
	bottomCrop := int32(math.Round(float64(sourceHeight) * float64(original.Bottom-dest.Bottom) / float64(destHeight)))
	source.Left += leftCrop
	source.Right -= rightCrop
	source.Top += topCrop
	source.Bottom -= bottomCrop
	if source.Right <= source.Left || source.Bottom <= source.Top {
		return winapi.Rect{}, winapi.Rect{}, false
	}
	return dest, source, true
}

// cardThumbnailBlendTarget enables the live DWM layer only when a card is
// almost flat. The actual opacity transition is time-based in stripview.go,
// so fading in and out always take the same amount of time regardless of the
// card spring's direction or velocity.
func cardThumbnailBlendTarget(tilt, restTilt float32) float32 {
	if restTilt == 0 {
		return 1
	}
	threshold := float32(math.Abs(float64(restTilt))) * 0.1
	if threshold < 1 {
		threshold = 1
	}
	if float32(math.Abs(float64(tilt))) <= threshold {
		return 1
	}
	return 0
}

func cardThumbnailDragAllowed(drag *cardDrag, d *display, key string) bool {
	return drag != nil && drag.from == d && drag.key == key &&
		(drag.aim == aimBack || drag.aim == aimSort || drag.aim == aimMerge)
}

// cardThumbnailMergeTargetAllowed keeps the receiving card's live DWM
// stack visible while the pointer is still held over it. The release path
// unregisters the target immediately; the source is retained for its merge-out animation.
func cardThumbnailMergeTargetAllowed(drag *cardDrag, d *display, key string) bool {
	return drag != nil && drag.from == d && drag.aim == aimMerge && drag.target == key
}

func cardThumbnailRegistrationOrder(windows []winapi.HWND) []winapi.HWND {
	order := make([]winapi.HWND, 0, len(windows))
	seen := make(map[winapi.HWND]bool, len(windows))
	for i := len(windows) - 1; i >= 0; i-- {
		h := windows[i]
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		order = append(order, h) // back-to-front registration order
	}
	return order
}

func (s *strip) showCardThumbnails(g *set, stack []ui.Rect, card ui.Rect, originX, originY, verticalCompensation, lift, dx, dy, outerScale, opacity float32) bool {
	host := cardThumbnailHost(s.a.settings.Tilt, s.hwnd, s.thumbHWND)
	if host == 0 || !s.visible || !s.shown || opacity <= 0 || len(stack) != len(g.windows) {
		s.hideCardThumbnails(g.key)
		return false
	}
	visible := false
	if s.line.cards == nil {
		s.line.cards = make(map[string]map[winapi.HWND]*lineThumb)
	}
	if s.line.cardOrder == nil {
		s.line.cardOrder = make(map[string][]winapi.HWND)
	}
	// DWM stacks thumbnails by registration order, not by the order of later
	// UpdateThumbnailProperties calls. A merged card can keep the target's old
	// registrations while acquiring the source's windows, so merely showing
	// them in the new order leaves the live images stacked incorrectly.
	// Re-register the whole card whenever its front-to-back HWND order changes.
	handles := make([]winapi.HWND, len(g.windows))
	for i, w := range g.windows {
		handles[i] = w.HWND
	}
	order := cardThumbnailRegistrationOrder(handles)
	order = slices.DeleteFunc(order, func(h winapi.HWND) bool { return !winapi.IsWindow(h) })
	oldOrder := s.line.cardOrder[g.key]
	orderChanged := len(oldOrder) != len(order)
	if !orderChanged {
		for i := range order {
			if oldOrder[i] != order[i] {
				orderChanged = true
				break
			}
		}
	}
	if orderChanged {
		for _, th := range s.line.cards[g.key] {
			th.t.Unregister()
		}
		delete(s.line.cards, g.key)
		s.line.cardOrder[g.key] = order
	}
	thumbs := s.line.cards[g.key]
	if thumbs == nil {
		thumbs = make(map[winapi.HWND]*lineThumb)
		s.line.cards[g.key] = thumbs
	}
	want := make(map[winapi.HWND]bool, len(g.windows))
	// Register from back to front so the front window remains the topmost
	// thumbnail, matching the existing still-image stack order.
	for i := len(g.windows) - 1; i >= 0; i-- {
		w := g.windows[i]
		h := w.HWND
		if h == 0 || !winapi.IsWindow(h) {
			if th := thumbs[h]; th != nil {
				th.t.Unregister()
				delete(thumbs, h)
			}
			continue
		}
		want[h] = true
		th := thumbs[h]
		if th == nil {
			t, ok := winapi.RegisterThumbnail(host, h)
			if !ok {
				continue
			}
			th = &lineThumb{t: t}
			thumbs[h] = th
		}
		frame, window := winapi.FrameBounds(h), winapi.WindowRect(h)
		if frame.Empty() || window.Empty() || stack[i].W <= 0 || stack[i].H <= 0 {
			th.t.Hide()
			th.visible = false
			continue
		}
		source := winapi.Rect{
			Left: frame.Left - window.Left, Top: frame.Top - window.Top,
			Right: frame.Right - window.Left, Bottom: frame.Bottom - window.Top,
		}
		bounds := cardThumbnailBounds(card, stack[i], originX, originY, verticalCompensation, lift, dx, dy, outerScale)
		// Clip to the card's actual transformed content bounds, not its
		// untransformed layout box. The window layer is lifted around the
		// same origin before the outer card transform; clipping to card.X/Y
		// alone cuts off the enlarged DWM image and makes it stop matching
		// the card during hover/lift.
		clip := cardThumbnailBounds(card, ui.Rect{W: card.W, H: card.H},
			originX, originY, verticalCompensation, lift, dx, dy, outerScale)
		bounds, source, ok := clipCardThumbnail(bounds, source, clip)
		if !ok {
			th.t.Hide()
			th.visible = false
			continue
		}
		dest := winapi.Rect{
			Left: int32(math.Round(float64(bounds.Left) * s.scale)),
			Top: int32(math.Round(float64(bounds.Top) * s.scale)),
			Right: int32(math.Round(float64(bounds.Right) * s.scale)),
			Bottom: int32(math.Round(float64(bounds.Bottom) * s.scale)),
		}
		op := float64(min(max(opacity, 0), 1))
		if th.visible && dest == th.dest && source == th.src && math.Abs(op-th.op) < 0.004 {
			visible = true
			continue
		}
		th.t.Show(dest, source, op)
		th.dest, th.src, th.op, th.visible = dest, source, op, op > 0
		visible = visible || th.visible
	}
	for h, th := range thumbs {
		if !want[h] && th.visible {
			th.t.Hide()
			th.visible = false
		}
	}
	return visible
}

// dropCardThumbnails unregisters a card's DWM overlays immediately. A merge
// release uses this for both cards so the two independent live stacks cannot
// remain visible while the merge is being committed and reflowed.
func (s *strip) dropCardThumbnails(key string) {
	for _, th := range s.line.cards[key] {
		th.t.Unregister()
	}
	delete(s.line.cards, key)
	delete(s.line.cardOrder, key)
}

// hideCardThumbnails keeps registrations for reuse but removes their pictures
// immediately while a card tilts, merges, drags, stages, or leaves the strip.
func (s *strip) hideCardThumbnails(key string) {
	for _, th := range s.line.cards[key] {
		if th.visible {
			th.t.Hide()
			th.visible = false
		}
	}
}

// keepCardThumbnails unregisters cards that no longer exist after refresh or
// a completed merge. Windows still in a merged card keep their own DWM handle.
func (s *strip) keepCardThumbnails(sets []*set) {
	if len(s.line.cards) == 0 {
		return
	}
	alive := make(map[string]bool, len(sets))
	for _, g := range sets {
		alive[g.key] = true
	}
	if s.mergeThumb != nil && s.mergeThumb.set != nil {
		alive[s.mergeThumb.set.key] = true
	}
	for key, thumbs := range s.line.cards {
		if alive[key] {
			continue
		}
		for _, th := range thumbs {
			th.t.Unregister()
		}
		delete(s.line.cards, key)
		delete(s.line.cardOrder, key)
	}
}

// cardThumbnailHost keeps legacy nonzero-tilt behavior on the strip HWND,
// but uses the dedicated below-UI host when the setting is explicitly zero.
func cardThumbnailHost(tilt int, strip, host winapi.HWND) winapi.HWND {
	if tilt == 0 && host != 0 {
		return host
	}
	return strip
}
