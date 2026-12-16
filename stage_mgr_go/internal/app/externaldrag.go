package app

import (
	"math"
	"strings"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

const (
	externalDragStartDistance = 5
	externalDragHitSlop        = 6
)

// pollExternalDrag is a read-only observer for Explorer file drags. It never
// captures input, changes window styles, handles OLE, or alters card hover or
// drag state. A gesture is eligible only when Explorer owns the foreground
// and its GUI thread is outside a native move/size loop.
// All other gestures fail closed.
func (s *strip) pollExternalDrag(cur winapi.Point) {
	if !winapi.LeftButtonDown() {
		s.externalDragButtonDown = false
		s.externalDragEligible = false
		s.externalDragStart = winapi.Point{}
		s.externalDragLastPointer = winapi.Point{}
		s.externalDragSource = 0
		return
	}

	if !s.externalDragButtonDown {
		s.externalDragButtonDown = true
		s.externalDragStart = cur
		s.externalDragLastPointer = cur
		// A card drag starts on our own strip; a native window drag is
		// identified by the source GUI thread's move/size loop. Both are
		// rejected before this observer can request a stage switch.
		source, eligible := explorerDragOrigin()
		s.externalDragSource = source
		over := s.over(cur)
		cardDrag, windowDrag := s.a.cardDrag != nil, s.a.drag != nil
		s.externalDragEligible = eligible && !over && !cardDrag && !windowDrag
		pid, _ := winapi.ProcessID(source)
		path := winapi.ProcessPath(pid)
		moving := source != 0 && winapi.MoveSizeActive(source)
		debugf("Explorer drag observer arm display=%s source=%x pid=%d path=%q eligible=%v moving=%v overStrip=%v cardDrag=%v windowDrag=%v cursor={%d,%d} visible=%v shown=%v rect=%+v",
			s.d.mon.Device, source, pid, path, s.externalDragEligible, moving, over, cardDrag, windowDrag,
			cur.X, cur.Y, s.visible, s.shown, s.rect)
		return
	}
	if !s.externalDragEligible {
		return
	}
	// Keep watching the original Explorer GUI thread after a stage switch
	// changes the foreground window. If that thread enters a native move/size
	// loop, this was an Explorer window move, not a file drag.
	if !explorerDragSourceActive(s.externalDragSource) {
		debugf("Explorer drag observer cancelled display=%s source=%x cursor={%d,%d}",
			s.d.mon.Device, s.externalDragSource, cur.X, cur.Y)
		s.externalDragEligible = false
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
	if !s.visible || !s.shown || s.d.inOverview || previous == cur {
		return
	}

	key, hit := externalDragEntry(previous, cur,
		winapi.Point{X: s.rect.Left, Y: s.rect.Top}, s.scale, s.hits, s.hitKeys)
	if key == "" {
		if s.rect.Contains(cur) {
			debugf("Explorer drag observer no card entry display=%s cursor={%d,%d} previous={%d,%d} scale=%.2f hits=%d keys=%d visible=%v shown=%v",
				s.d.mon.Device, cur.X, cur.Y, previous.X, previous.Y, s.scale, len(s.hits), len(s.hitKeys), s.visible, s.shown)
		}
		return
	}
	for _, target := range s.d.sets {
		if target.key != key {
			continue
		}
		debugf("Explorer file drag entered card display=%s key=%q title=%q cursor={%d,%d} previous={%d,%d} hit=%+v staged=%v",
			s.d.mon.Device, key, target.title(), cur.X, cur.Y, previous.X, previous.Y, hit, target.staged)
		if !target.staged {
			s.a.request(actPick, s.d, target)
		}
		return
	}
}

// explorerDragOrigin accepts only gestures whose foreground owner is
// Explorer and whose GUI thread is not moving a native window. This keeps
// native window moves out of the file-drag observer.
func explorerDragOrigin() (winapi.HWND, bool) {
	h := winapi.Foreground()
	return h, explorerDragSourceActive(h)
}

func explorerDragSourceActive(h winapi.HWND) bool {
	if h == 0 || !winapi.IsWindow(h) || winapi.MoveSizeActive(h) {
		return false
	}
	pid, _ := winapi.ProcessID(h)
	return pid != 0 && isExplorerProcess(winapi.ProcessPath(pid))
}

func isExplorerProcess(processPath string) bool {
	if processPath == "" {
		return false
	}
	base := processPath
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	return strings.EqualFold(base, "explorer.exe")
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
