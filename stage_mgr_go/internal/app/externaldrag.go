package app

import (
	"math"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

const (
	externalDragStartDistance = 5
	externalDragHitSlop        = 6
	externalDragHoverDelay     = 500 * time.Millisecond
)

// pollExternalDrag observes external file drags without taking part in the
// drag session: it does not capture input, change window styles, handle OLE,
// or alter the normal card/window drag handlers. It mirrors only the transient
// card-hover state so external drags get the same visual feedback as a mouse.
// A gesture is eligible when its source GUI thread is outside a native
// move/size loop. All other gestures fail closed.
func (s *strip) pollExternalDrag(cur winapi.Point, now time.Time) {
	if !winapi.LeftButtonDown() {
		s.setExternalDragHover("", now)
		s.externalDragHoverTriggered = false
		s.externalDragButtonDown = false
		s.externalDragEligible = false
		s.externalDragStart = winapi.Point{}
		s.externalDragLastPointer = winapi.Point{}
		s.externalDragSource = 0
		return
	}

	if !s.externalDragButtonDown {
		s.setExternalDragHover("", now)
		s.externalDragHoverTriggered = false
		s.externalDragButtonDown = true
		s.externalDragStart = cur
		s.externalDragLastPointer = cur
		// A card drag starts on our own strip; a native window drag is
		// identified by the source GUI thread's move/size loop. Both are
		// rejected before this observer can request a stage switch.
		source, eligible := externalDragOrigin()
		s.externalDragSource = source
		s.externalDragEligible = eligible && !s.over(cur) &&
			s.a.cardDrag == nil && s.a.drag == nil
		return
	}
	if !s.externalDragEligible {
		s.setExternalDragHover("", now)
		return
	}
	// Keep watching the original source GUI thread after a stage switch
	// changes the foreground window. If it enters a native move/size loop,
	// this was a window move, not a file drag.
	if !externalDragSourceActive(s.externalDragSource) {
		s.externalDragEligible = false
		s.setExternalDragHover("", now)
		return
	}

	dx := float64(cur.X - s.externalDragStart.X)
	dy := float64(cur.Y - s.externalDragStart.Y)
	if math.Hypot(dx, dy) < externalDragStartDistance {
		return
	}
	// Keep the previous sample current even while this strip is hidden. This
	// prevents a later reveal from treating the whole off-strip journey as a
	// single synthetic sweep across its cards.
	previous := s.externalDragLastPointer
	s.externalDragLastPointer = cur
	if !s.visible || !s.shown || s.d.inOverview {
		s.setExternalDragHover("", now)
		return
	}
	// Update the logical hover target only when the pointer actually moves.
	// Re-hit-testing a stationary pointer on every animation frame lets cards
	// moving underneath the cursor look like fresh pointer entries, repeatedly
	// resetting the dwell/trigger state and causing consecutive stage picks.
	var hoverKey string
	if previous != cur {
		origin := winapi.Point{X: s.rect.Left, Y: s.rect.Top}
		fromKey, _ := externalDragHitAt(previous, origin, s.scale, s.hits, s.hitKeys)
		hoverKey, _ = externalDragHitAt(cur, origin, s.scale, s.hits, s.hitKeys)
		if fromKey != hoverKey {
			s.setExternalDragHover(hoverKey, now)
		} else {
			hoverKey = s.externalDragHoverKey
		}

		key, hit := externalDragEntry(previous, cur,
			winapi.Point{X: s.rect.Left, Y: s.rect.Top}, s.scale, s.hits, s.hitKeys)
		if debugOn && key != "" {
			debugf("External file drag entered card display=%s key=%q cursor={%d,%d} previous={%d,%d} hit=%+v",
				s.d.mon.Device, key, cur.X, cur.Y, previous.X, previous.Y, hit)
		}
	} else {
		// Keep the logical card stable while its rendered bounds animate.
		hoverKey = s.externalDragHoverKey
	}

	// Hover feedback starts immediately, but switching requires a continuous
	// 500ms dwell on the same card. Moving away or to another card resets it.
	if hoverKey == "" || s.externalDragHoverTriggered ||
		!externalDragHoverReady(s.externalDragHoverSince, now) {
		return
	}
	for _, target := range s.d.sets {
		if target.key != hoverKey {
			continue
		}
		s.externalDragHoverTriggered = true
		if !target.staged {
			if debugOn {
				debugf("External file drag dwell switch display=%s key=%q title=%q dwell=%v",
					s.d.mon.Device, hoverKey, target.title(), now.Sub(s.externalDragHoverSince))
			}
			s.a.request(actPick, s.d, target)
		}
		return
	}
}

// setExternalDragHover mirrors the card hover state for the external-drag
// observer. A real pointer transition to another card starts a new dwell
// period; stationary layout animation is not treated as a new entry.
func (s *strip) setExternalDragHover(key string, now time.Time) {
	if s.externalDragHoverKey == key {
		return
	}
	s.externalDragHoverKey = key
	s.externalDragHoverSince = time.Time{}
	s.externalDragHoverTriggered = false
	if key != "" {
		s.externalDragHoverSince = now
	}
	if s.win != nil {
		s.win.Invalidate()
	}
}

func externalDragHoverReady(since, now time.Time) bool {
	return !since.IsZero() && now.Sub(since) >= externalDragHoverDelay
}

// externalDragOrigin accepts a gesture from any foreground application,
// provided its GUI thread is not in a native window move/size loop. File
// drags are not specific to Explorer; the modal-loop guard keeps ordinary
// native window moves out of this observer.
func externalDragOrigin() (winapi.HWND, bool) {
	h := winapi.Foreground()
	return h, externalDragSourceActive(h)
}

func externalDragSourceActive(h winapi.HWND) bool {
	return h != 0 && winapi.IsWindow(h) && !winapi.MoveSizeActive(h)
}

// externalDragEntry returns the card entered between two pointer samples.
// Both points are tested against one rendered frame, so card animation alone
// cannot manufacture an entry. A segment test also catches a fast sweep whose
// two endpoints both lie outside the card.
func externalDragEntry(from, to, origin winapi.Point, scale float64, hits []ui.Rect, keys []string) (string, ui.Rect) {
	if from == to || scale <= 0 {
		return "", ui.Rect{}
	}
	fromKey, _ := externalDragHitAt(from, origin, scale, hits, keys)
	toKey, toRect := externalDragHitAt(to, origin, scale, hits, keys)
	if toKey != "" {
		if toKey != fromKey {
			return toKey, toRect
		}
		return "", ui.Rect{}
	}

	x0 := float64(from.X-origin.X) / scale
	y0 := float64(from.Y-origin.Y) / scale
	x1 := float64(to.X-origin.X) / scale
	y1 := float64(to.Y-origin.Y) / scale
	bestT := math.Inf(1)
	bestKey := ""
	var bestRect ui.Rect
	for i := len(hits)-1; i >= 0; i-- {
		if i >= len(keys) || keys[i] == "" || keys[i] == fromKey {
			continue
		}
		r := hits[i]
		t, ok := segmentRectEntry(x0, y0, x1, y1,
			float64(r.X)-externalDragHitSlop, float64(r.Y)-externalDragHitSlop,
			float64(r.X+r.W)+externalDragHitSlop, float64(r.Y+r.H)+externalDragHitSlop)
		if ok && !(fromKey != "" && t <= 1e-7) && t < bestT-1e-7 {
			bestT, bestKey, bestRect = t, keys[i], r
		}
	}
	return bestKey, bestRect
}

func externalDragHitAt(point, origin winapi.Point, scale float64, hits []ui.Rect, keys []string) (string, ui.Rect) {
	if scale <= 0 {
		return "", ui.Rect{}
	}
	x := float64(point.X-origin.X) / scale
	y := float64(point.Y-origin.Y) / scale
	for i := len(hits)-1; i >= 0; i-- {
		r := hits[i]
		if x < float64(r.X)-externalDragHitSlop || x >= float64(r.X+r.W)+externalDragHitSlop ||
			y < float64(r.Y)-externalDragHitSlop || y >= float64(r.Y+r.H)+externalDragHitSlop {
			continue
		}
		if i < len(keys) {
			return keys[i], r
		}
	}
	return "", ui.Rect{}
}

// segmentRectEntry returns the first parameter at which a segment enters a
// rectangle, using Liang-Barsky clipping.
func segmentRectEntry(x0, y0, x1, y1, left, top, right, bottom float64) (float64, bool) {
	dx, dy := x1-x0, y1-y0
	t0, t1 := 0.0, 1.0
	clip := func(p, q float64) bool {
		if p == 0 {
			return q >= 0
		}
		r := q / p
		if p < 0 {
			if r > t1 {
				return false
			}
			if r > t0 {
				t0 = r
			}
		} else {
			if r < t0 {
				return false
			}
			if r < t1 {
				t1 = r
			}
		}
		return true
	}
	if !clip(-dx, x0-left) || !clip(dx, right-x0) ||
		!clip(-dy, y0-top) || !clip(dy, bottom-y0) || t0 > t1 {
		return 0, false
	}
	return t0, true
}
