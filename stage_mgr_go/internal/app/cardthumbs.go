package app

import (
	"math"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

// cardThumbnailSourceBounds returns the visible DWM frame in source-window
// coordinates, which is the coordinate space DwmUpdateThumbnailProperties
// expects. Re-read both rectangles after parking: maximized/restored windows
// can have a different live frame from the pre-drag snapshot.
func cardThumbnailSourceBounds(frame, window winapi.Rect) (winapi.Rect, bool) {
	if frame.Empty() {
		frame = window
	}
	if frame.Empty() {
		return winapi.Rect{}, false
	}
	source := winapi.Rect{
		Left: frame.Left - window.Left, Top: frame.Top - window.Top,
		Right: frame.Right - window.Left, Bottom: frame.Bottom - window.Top,
	}
	return source, !source.Empty()
}

// refreshCardThumbnailSource reapplies the live source rectangle to any
// existing card thumbnail registrations for h. It deliberately preserves
// each registration and its visibility: re-registering every thumbnail would
// change DWM's stacking order and can introduce a blank frame.
func (a *App) refreshCardThumbnailSource(h winapi.HWND) bool {
	if !a.settings.DWMContinuousCorrection || !winapi.IsWindow(h) {
		return false
	}
	window, frame := winapi.WindowRect(h), winapi.FrameBounds(h)
	source, ok := cardThumbnailSourceBounds(frame, window)
	if !ok {
		if debugOn {
			debugf("card thumbnail refresh: invalid source bounds hwnd=%x window=%+v frame=%+v", h, window, frame)
		}
		return false
	}
	found := false
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for key, thumbs := range d.strip.line.cards {
			th := thumbs[h]
			if th == nil {
				continue
			}
			found = true
			if th.t.Refresh(th.dest, source, th.op, th.visible) {
				th.src = source
				if debugOn {
					debugf("card thumbnail refresh: hwnd=%x card=%q window=%+v frame=%+v source=%+v visible=%v",
					h, key, window, frame, source, th.visible)
				}
			} else {
				if debugOn {
					debugf("card thumbnail refresh: DwmUpdateThumbnailProperties failed hwnd=%x card=%q", h, key)
				}
			}
		}
	}
	if !found {
		// A newly handed-off window may not have a DWM thumbnail yet: the
		// first card paint creates it after the flight layer releases the card.
		// The caller can retry once after that paint instead of treating this
		// expected registration gap as a failed refresh.
		if debugOn {
			debugf("card thumbnail refresh: no existing registration yet hwnd=%x", h)
		}
	}
	return found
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

// cardThumbnailPose keeps the rendered thumbnail bounds identical in both modes.
// The switch controls only whether another frame is requested while the card moves.
func cardThumbnailPose(rendered, target ui.Rect, continuousCorrection bool) (ui.Rect, bool) {
	if rendered.W <= 0 || rendered.H <= 0 {
		rendered = target
	}
	return rendered, continuousCorrection && cardThumbnailNeedsCorrection(rendered, target)
}

// cardThumbnailNeedsCorrection reports whether the rendered card center is still
// moving toward its layout target. Center-only comparison deliberately ignores
// scale-only animation; sub-half-pixel differences cannot change rounded DWM bounds.
func cardThumbnailNeedsCorrection(rendered, target ui.Rect) bool {
	if rendered.W <= 0 || rendered.H <= 0 || target.W <= 0 || target.H <= 0 {
		return false
	}
	dx := float64(rendered.X+rendered.W/2-target.X-target.W/2)
	dy := float64(rendered.Y+rendered.H/2-target.Y-target.H/2)
	return math.Abs(dx) > 0.5 || math.Abs(dy) > 0.5
}

// cardThumbnailHoverDelay is how long a card must remain hovered before
// its live DWM image replaces the still. TiltSpeed scales this delay along
// with the thumbnail fade, so the setting controls the whole transition.
const cardThumbnailHoverDelay = 250 * time.Millisecond

func cardThumbnailHoverDelayFor(speed float64) time.Duration {
	return time.Duration(float64(cardThumbnailHoverDelay) / max(speed, settings.MinTiltSpeed))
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

// cardThumbnailFlatBlendTarget delays live DWM only for the zero-tilt mode.
func cardThumbnailFlatBlendTarget(delayElapsed bool) float32 {
	if delayElapsed {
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
// unregisters both source and target synchronously before committing merge.
func cardThumbnailMergeTargetAllowed(drag *cardDrag, d *display, key string) bool {
	return drag != nil && drag.from == d && drag.aim == aimMerge && drag.target == key
}

func cardThumbnailRegistrationOrder(windows []catalog.Window) []winapi.HWND {
	order := make([]winapi.HWND, 0, len(windows))
	seen := make(map[winapi.HWND]bool, len(windows))
	for i := len(windows) - 1; i >= 0; i-- {
		h := windows[i].HWND
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		order = append(order, h) // back-to-front registration order
	}
	return order
}

// sameCardThumbnailOrder reports whether two back-to-front registration
// orders are identical. DWM fixes thumbnail stacking at registration time;
// matching membership is insufficient when the real windows change Z order.
func sameCardThumbnailOrder(a, b []winapi.HWND) bool {
	return slices.Equal(a, b)
}

// prepareCardThumbnailStack registers a complete replacement stack without
// disturbing the currently visible registrations. If any registration fails,
// the partial replacement is discarded and the caller can keep the old stack.
func prepareCardThumbnailStack(
	order []winapi.HWND,
	register func(winapi.HWND) (winapi.Thumbnail, bool),
	unregister func(winapi.Thumbnail),
) (map[winapi.HWND]*lineThumb, bool) {
	thumbs := make(map[winapi.HWND]*lineThumb, len(order))
	registered := make([]winapi.Thumbnail, 0, len(order))
	for _, h := range order {
		t, ok := register(h)
		if !ok {
			// A map iteration would make rollback order nondeterministic.
			// Keep the acquisition order so every partial stack is torn down
			// predictably before the old visible stack is retained.
			for _, partial := range registered {
				unregister(partial)
			}
			return nil, false
		}
		registered = append(registered, t)
		thumbs[h] = &lineThumb{t: t}
	}
	return thumbs, true
}

func (s *strip) showCardThumbnails(g *set, stack []ui.Rect, card ui.Rect, originX, originY, verticalCompensation, lift, dx, dy, outerScale, opacity float32) bool {
	// Keep the original strip HWND as the DWM destination. The dedicated
	// thumb window is not a drop-in replacement: changing hosts disrupts the
	// live thumbnail composition and updates.
	host := s.hwnd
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
	// UpdateThumbnailProperties calls. Rebuild when either membership or
	// front-to-back order changes; otherwise the thumbnail stack can disagree
	// with the live Z order captured for the card.
	order := cardThumbnailRegistrationOrder(g.windows)
	// Validate each unique HWND once per paint. The registration-order filter
	// and the drawing loop use the same snapshot, avoiding a second Win32
	// IsWindow call for every card window on every frame.
	live := make(map[winapi.HWND]bool, len(order))
	order = slices.DeleteFunc(order, func(h winapi.HWND) bool {
		ok := winapi.IsWindow(h)
		live[h] = ok
		return !ok
	})
	oldOrder := s.line.cardOrder[g.key]
	orderChanged := !sameCardThumbnailOrder(oldOrder, order)
	oldThumbs := s.line.cards[g.key]
	thumbs := oldThumbs
	replacingStack := false
	if orderChanged {
		if debugOn {
			debugf("card thumbnail order changed: card=%q old=%x new=%x", g.key, oldOrder, order)
		}
		replacement, ok := prepareCardThumbnailStack(order,
			func(h winapi.HWND) (winapi.Thumbnail, bool) { return winapi.RegisterThumbnail(host, h) },
			func(t winapi.Thumbnail) { t.Unregister() })
		if ok {
			thumbs = replacement
			replacingStack = true
		} else {
			// Keep the old, visible stack intact. The next paint retries the
			// replacement because cardOrder is deliberately left unchanged.
			if debugOn {
				debugf("card thumbnail rebuild deferred: card=%q; retaining old stack", g.key)
			}
		}
	}
	if thumbs == nil {
		thumbs = make(map[winapi.HWND]*lineThumb)
		if !replacingStack {
			s.line.cards[g.key] = thumbs
		}
	}
	// The card clip and opacity are shared by every window in this card.
	// Calculate them once per paint instead of repeating identical geometry
	// and clamping work for each thumbnail.
	clip := cardThumbnailBounds(card, ui.Rect{W: card.W, H: card.H},
		originX, originY, verticalCompensation, lift, dx, dy, outerScale)
	op := float64(min(max(opacity, 0), 1))
	// Register from back to front so the front window remains the topmost
	// thumbnail, matching the existing still-image stack order.
	for i := len(g.windows) - 1; i >= 0; i-- {
		w := g.windows[i]
		h := w.HWND
		if h == 0 || !live[h] {
			if th := thumbs[h]; th != nil {
				th.t.Unregister()
				delete(thumbs, h)
			}
			continue
		}
		th := thumbs[h]
		if th == nil {
			t, ok := winapi.RegisterThumbnail(host, h)
			if !ok {
				if debugOn {
					debugf("card thumbnail register: DwmRegisterThumbnail failed hwnd=%x card=%q host=%x", h, g.key, host)
				}
				continue
			}
			th = &lineThumb{t: t}
			thumbs[h] = th
			if debugOn {
				debugf("card thumbnail register: created hwnd=%x card=%q host=%x", h, g.key, host)
			}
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
		if th.visible && dest == th.dest && source == th.src && math.Abs(op-th.op) < 0.004 {
			visible = true
			continue
		}
		th.t.Show(dest, source, op)
		th.dest, th.src, th.op, th.visible = dest, source, op, op > 0
		visible = visible || th.visible
	}
	for h, th := range thumbs {
		// live contains exactly the nonzero HWNDs retained from this card's
		// registration order, so it also serves as the current membership set.
		if !live[h] && th.visible {
			th.t.Hide()
			th.visible = false
		}
	}
	if replacingStack {
		// The new stack is now fully registered and has its final geometry.
		// Publish it before unregistering the old stack so DWM never composes
		// an empty/intermediate stack between the two.
		s.line.cards[g.key] = thumbs
		s.line.cardOrder[g.key] = order
		for _, th := range oldThumbs {
			th.t.Unregister()
		}
	}
	if orderChanged && replacingStack {
		// Merge and split rebuild the DWM thumbnail stack. Reassert the
		// sibling icon HWND's position after that rebuild so the newly
		// registered DWM visuals cannot leave it behind the strip content.
		s.placeThumbOverlay()
	}
	return visible
}

// dropCardThumbnails unregisters a card's DWM overlays immediately. A merge
// release uses this for both cards so the two independent live stacks cannot
// remain visible while the merge is being committed and reflowed.
func (s *strip) dropCardThumbnails(key string) {
	if len(s.line.cards[key]) > 0 {
		if debugOn {
			debugf("card thumbnail drop: card=%q count=%d", key, len(s.line.cards[key]))
		}
	}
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

// keepCardThumbnails hides registrations for cards temporarily absent from
// this strip's set list (for example, the card currently on the stage). Keep
// those registrations while any source HWND is still alive so switching back
// does not destroy and recreate the DWM stack. Explicit merge/drop paths still
// unregister immediately; dead HWND groups are pruned here.
const cardThumbnailPruneInterval = 250 * time.Millisecond

func (s *strip) keepCardThumbnails(sets []*set) {
	if len(s.line.cards) == 0 {
		return
	}
	alive := make(map[string]bool, len(sets))
	for _, g := range sets {
		alive[g.key] = true
	}
	now := time.Now()
	pruneDead := s.lastCardThumbnailPrune.IsZero() || now.Sub(s.lastCardThumbnailPrune) >= cardThumbnailPruneInterval
	if pruneDead {
		s.lastCardThumbnailPrune = now
	}
	for key, thumbs := range s.line.cards {
		if alive[key] {
			continue
		}
		hasLiveWindow := !pruneDead
		for h, th := range thumbs {
			// Hiding is presentation-critical and remains immediate. Checking
			// whether an absent card's HWND has died is cleanup work, so bound
			// those native calls instead of repeating them on every paint.
			if th.visible {
				th.t.Hide()
				th.visible = false
			}
			if pruneDead && h != 0 && winapi.IsWindow(h) {
				hasLiveWindow = true
			}
		}
		if hasLiveWindow {
			continue
		}
		if debugOn {
			debugf("card thumbnail prune: card=%q count=%d", key, len(thumbs))
		}
		for _, th := range thumbs {
			th.t.Unregister()
		}
		delete(s.line.cards, key)
		delete(s.line.cardOrder, key)
	}
}

