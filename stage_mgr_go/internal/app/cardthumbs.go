package app

import (
	"math"
	"slices"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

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
// cardThumbnailPart is one disjoint destination rectangle for a live card
// window. Splitting around owner-drawn overlays lets those UI elements remain
// visible without changing the DWM destination HWND.
type cardThumbnailPart struct {
	t         winapi.Thumbnail
	dest, src winapi.Rect
	op        float64
	visible   bool
}

type cardThumbnailRegion struct {
	dest, src winapi.Rect
}

// cardThumbnailRegions clips a thumbnail to its card, then subtracts an
// optional overlay rectangle. Each remaining rectangle gets a proportional
// source crop, so DWM never paints over the overlay and the image is not
// rescaled or distorted.
func cardThumbnailRegions(dest, source, clip, overlay winapi.Rect) []cardThumbnailRegion {
	dest, source, ok := clipCardThumbnail(dest, source, clip)
	if !ok {
		return nil
	}
	cut := winapi.Rect{
		Left: max(dest.Left, overlay.Left), Top: max(dest.Top, overlay.Top),
		Right: min(dest.Right, overlay.Right), Bottom: min(dest.Bottom, overlay.Bottom),
	}
	if overlay.Empty() || cut.Right <= cut.Left || cut.Bottom <= cut.Top {
		return []cardThumbnailRegion{{dest: dest, src: source}}
	}
	candidates := [...]winapi.Rect{
		{Left: dest.Left, Top: dest.Top, Right: dest.Right, Bottom: cut.Top},
		{Left: dest.Left, Top: cut.Bottom, Right: dest.Right, Bottom: dest.Bottom},
		{Left: dest.Left, Top: cut.Top, Right: cut.Left, Bottom: cut.Bottom},
		{Left: cut.Right, Top: cut.Top, Right: dest.Right, Bottom: cut.Bottom},
	}
	regions := make([]cardThumbnailRegion, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Empty() {
			continue
		}
		partDest, partSource, ok := clipCardThumbnail(dest, source, candidate)
		if ok {
			regions = append(regions, cardThumbnailRegion{dest: partDest, src: partSource})
		}
	}
	return regions
}

func unregisterCardThumbnail(th *lineThumb) {
	if th == nil {
		return
	}
	if th.t != 0 {
		th.t.Unregister()
		th.t = 0
	}
	for i := range th.cardParts {
		if th.cardParts[i].t != 0 {
			th.cardParts[i].t.Unregister()
		}
	}
	th.cardParts = nil
	th.visible = false
}

func hideCardThumbnail(th *lineThumb) {
	if th == nil {
		return
	}
	if th.visible && th.t != 0 {
		th.t.Hide()
	}
	th.visible = false
	for i := range th.cardParts {
		if th.cardParts[i].visible && th.cardParts[i].t != 0 {
			th.cardParts[i].t.Hide()
		}
		th.cardParts[i].visible = false
	}
}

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

func (s *strip) showCardThumbnails(g *set, stack []ui.Rect, card, iconOverlay ui.Rect, originX, originY, verticalCompensation, lift, dx, dy, outerScale, opacity float32) bool {
	if s.line.cardOrderDirty {
		s.hideCardThumbnails(g.key)
		return false
	}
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
			unregisterCardThumbnail(th)
		}
		delete(s.line.cards, g.key)
		s.line.cardOrder[g.key] = order
	}
	thumbs := s.line.cards[g.key]
	if thumbs == nil {
		thumbs = make(map[winapi.HWND]*lineThumb)
		s.line.cards[g.key] = thumbs
	}
	// Work out every window's split before registering any of them. If one
	// window gains or loses a region, rebuild the whole card so DWM's global
	// registration order still follows the card's back-to-front window order.
	regionsByWindow := make(map[winapi.HWND][]cardThumbnailRegion, len(g.windows))
	for i, w := range g.windows {
		h := w.HWND
		if h == 0 || !winapi.IsWindow(h) || stack[i].W <= 0 || stack[i].H <= 0 {
			continue
		}
		frame, window := winapi.FrameBounds(h), winapi.WindowRect(h)
		if frame.Empty() || window.Empty() {
			continue
		}
		source := winapi.Rect{
			Left: frame.Left - window.Left, Top: frame.Top - window.Top,
			Right: frame.Right - window.Left, Bottom: frame.Bottom - window.Top,
		}
		bounds := cardThumbnailBounds(card, stack[i], originX, originY, verticalCompensation, lift, dx, dy, outerScale)
		clip := cardThumbnailBounds(card, ui.Rect{W: card.W, H: card.H},
			originX, originY, verticalCompensation, lift, dx, dy, outerScale)
		overlay := winapi.Rect{}
		if iconOverlay.W > 0 && iconOverlay.H > 0 {
			overlay = cardThumbnailBounds(card, iconOverlay, originX, originY, verticalCompensation, lift, dx, dy, outerScale)
		}
		regionsByWindow[h] = cardThumbnailRegions(bounds, source, clip, overlay)
	}
	partsChanged := false
	for h, regions := range regionsByWindow {
		if th := thumbs[h]; th != nil && (th.t != 0 || len(th.cardParts) > 0) &&
			1+len(th.cardParts) != len(regions) {
			partsChanged = true
			break
		}
	}
	if partsChanged {
		// Registration order is global to the destination HWND. Rebuilding
		// only this card would put its new pieces above every other card, so
		// hide all cards now and rebuild them in paint order next frame.
		s.line.cardOrderDirty = true
		for _, cardThumbs := range s.line.cards {
			for _, th := range cardThumbs {
				hideCardThumbnail(th)
			}
		}
		if s.win != nil {
			s.win.Invalidate()
		}
		return false
	}

	want := make(map[winapi.HWND]bool, len(g.windows))
	// Register from back to front so the front window remains the topmost
	// thumbnail, matching the existing still-image stack order.
	for i := len(g.windows) - 1; i >= 0; i-- {
		h := g.windows[i].HWND
		if h == 0 || !winapi.IsWindow(h) {
			if th := thumbs[h]; th != nil {
				unregisterCardThumbnail(th)
				delete(thumbs, h)
			}
			continue
		}
		want[h] = true
		th := thumbs[h]
		if th == nil {
			th = &lineThumb{}
			thumbs[h] = th
		}
		regions := regionsByWindow[h]
		if len(regions) == 0 {
			hideCardThumbnail(th)
			continue
		}
		op := float64(min(max(opacity, 0), 1))
		for j, region := range regions {
			var part *cardThumbnailPart
			if j == 0 {
				if th.t == 0 {
					t, ok := winapi.RegisterThumbnail(host, h)
					if !ok {
						continue
					}
					th.t = t
				}
			} else {
				for len(th.cardParts) < j {
					th.cardParts = append(th.cardParts, cardThumbnailPart{})
				}
				part = &th.cardParts[j-1]
				if part.t == 0 {
					t, ok := winapi.RegisterThumbnail(host, h)
					if !ok {
						continue
					}
					part.t = t
				}
			}
			dest := winapi.Rect{
				Left: int32(math.Round(float64(region.dest.Left) * s.scale)),
				Top: int32(math.Round(float64(region.dest.Top) * s.scale)),
				Right: int32(math.Round(float64(region.dest.Right) * s.scale)),
				Bottom: int32(math.Round(float64(region.dest.Bottom) * s.scale)),
			}
			if j == 0 {
				if th.visible && dest == th.dest && region.src == th.src && math.Abs(op-th.op) < 0.004 {
					visible = true
					continue
				}
				th.t.Show(dest, region.src, op)
				th.dest, th.src, th.op, th.visible = dest, region.src, op, op > 0
				visible = visible || th.visible
			} else {
				if part.visible && dest == part.dest && region.src == part.src && math.Abs(op-part.op) < 0.004 {
					visible = true
					continue
				}
				part.t.Show(dest, region.src, op)
				part.dest, part.src, part.op, part.visible = dest, region.src, op, op > 0
				visible = visible || part.visible
			}
		}
		th.visible = th.visible || slices.ContainsFunc(th.cardParts, func(part cardThumbnailPart) bool { return part.visible })
	}
	for h, th := range thumbs {
		if !want[h] {
			hideCardThumbnail(th)
		}
	}
	return visible
}

// dropCardThumbnails unregisters a card's DWM overlays immediately. A merge
// release uses this for both cards so the two independent live stacks cannot
// remain visible while the merge is being committed and reflowed.
func (s *strip) dropCardThumbnails(key string) {
	for _, th := range s.line.cards[key] {
		unregisterCardThumbnail(th)
	}
	delete(s.line.cards, key)
	delete(s.line.cardOrder, key)
}

// hideCardThumbnails keeps registrations for reuse but removes their pictures
// immediately while a card tilts, merges, drags, stages, or leaves the strip.
func (s *strip) hideCardThumbnails(key string) {
	for _, th := range s.line.cards[key] {
		hideCardThumbnail(th)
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
	for key, thumbs := range s.line.cards {
		if alive[key] {
			continue
		}
		for _, th := range thumbs {
			unregisterCardThumbnail(th)
		}
		delete(s.line.cards, key)
		delete(s.line.cardOrder, key)
	}
}

