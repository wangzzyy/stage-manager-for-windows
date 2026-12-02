//go:build windows

package parking

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// EdgeWindow describes a window that may be parked on a managed display.
// Home is its desktop rectangle, even when the window is currently parked.
type EdgeWindow struct {
	Handle  winapi.HWND
	Home    winapi.Rect
	Display winapi.Rect
	Right   bool
}

type edgeGroupKey struct {
	display winapi.Rect
	right   bool
}

type edgeSlot struct {
	home    winapi.Rect
	spot    winapi.Point
	group   edgeGroupKey
	rank    int
}

type edgeWindowGroup struct {
	key     edgeGroupKey
	windows []EdgeWindow
}

// layoutEdgeWindows assigns a stable 2px edge position to every eligible
// window. Each later window starts 5px below the previous one, leaving the
// previous title-bar edge visible. If the display is too short, the spacing
// is compressed to at least one physical pixel so earlier windows cannot be
// completely covered by later ones.
func layoutEdgeWindows(windows []EdgeWindow) map[winapi.HWND]edgeSlot {
	groups := make(map[edgeGroupKey]*edgeWindowGroup)
	for _, w := range windows {
		if w.Handle == 0 || w.Home.Empty() || w.Display.Empty() {
			continue
		}
		key := edgeGroupKey{display: w.Display, right: w.Right}
		g := groups[key]
		if g == nil {
			g = &edgeWindowGroup{key: key}
			groups[key] = g
		}
		g.windows = append(g.windows, w)
	}

	out := make(map[winapi.HWND]edgeSlot, len(windows))
	for _, g := range groups {
		slices.SortFunc(g.windows, func(a, b EdgeWindow) int {
			switch {
			case a.Home.Top < b.Home.Top:
				return -1
			case a.Home.Top > b.Home.Top:
				return 1
			case a.Home.Left < b.Home.Left:
				return -1
			case a.Home.Left > b.Home.Left:
				return 1
			case a.Home.H() > b.Home.H():
				return -1
			case a.Home.H() < b.Home.H():
				return 1
			case a.Handle < b.Handle:
				return -1
			case a.Handle > b.Handle:
				return 1
			default:
				return 0
			}
		})

		n := len(g.windows)
		step := int32(5)
		titleReveal := int32(1)
		for _, w := range g.windows {
			titleReveal = max(titleReveal, min(int32(5), w.Home.H()))
		}
		if n > 1 {
			// Keep 5px between title bars while the display has room.
			// Once that space runs out, compress the slots but keep every
			// window's top edge at a distinct physical pixel.
			available := g.key.display.H() - titleReveal
			if int64(step)*int64(n-1) > int64(available) {
				step = max(int32(1), (g.key.display.H()-1)/int32(n-1))
				titleReveal = 1
			}
		}
		span := int32(n-1)*step + titleReveal
		maxAnchor := g.key.display.Bottom - span
		anchor := max(g.key.display.Top, g.windows[0].Home.Top)
		if anchor > maxAnchor {
			anchor = maxAnchor
		}
		anchor = max(g.key.display.Top, anchor)

		for i, w := range g.windows {
			spot := edgeSpot(w.Home, g.key.display, g.key.right)
			spot.Y = anchor + int32(i)*step
			out[w.Handle] = edgeSlot{
				home: w.Home, spot: spot, group: g.key, rank: i,
			}
		}
	}
	return out
}

// SetEdgeLayout replaces the cached parking layout. It is called only when
// the set or dimensions of manageable windows change, not during stage
// switches. Existing parked windows take their cached slots immediately.
func (s *Service) SetEdgeLayout(windows []EdgeWindow) {
	next := layoutEdgeWindows(windows)
	// A minimized parked window is temporarily absent from Catalog. Keep
	// its last slot until it is restored and appears in the next layout.
	for h := range s.parked {
		if winapi.IsWindow(h) && winapi.IsIconic(h) {
			if old, ok := s.edgeLayout[h]; ok {
				next[h] = old
			}
		}
	}

	deltaY := make(map[winapi.HWND]int32)
	changed := false
	for h, p := range s.parked {
		if p.Owner != 0 {
			continue
		}
		slot, ok := next[h]
		if !ok || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		deltaY[h] = slot.spot.Y - p.Spot.Y
		if p.Home.W() != slot.home.W() || p.Home.H() != slot.home.H() {
			p.Home.Right = p.Home.Left + slot.home.W()
			p.Home.Bottom = p.Home.Top + slot.home.H()
			changed = true
		}
		if p.Spot != slot.spot {
			p.Spot = slot.spot
			p.At = time.Now()
			move(h, slot.spot)
			changed = true
		}
		s.parked[h] = p
	}
	// Owned dialogs keep their offset from the root window when its cached
	// title-bar slot moves.
	for h, p := range s.parked {
		dy, ok := deltaY[p.Owner]
		if p.Owner == 0 || !ok || dy == 0 || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		p.Spot.Y += dy
		p.At = time.Now()
		move(h, p.Spot)
		s.parked[h] = p
		changed = true
	}

	s.edgeLayout = next
	s.applyEdgeZOrder()
	if changed || len(s.parked) > 0 {
		s.save()
	}
}

// edgeSpotFor returns a window's cached position, falling back to the
// ordinary edge position before the first complete layout is available.
func (s *Service) edgeSpotFor(h winapi.HWND, home, display winapi.Rect, right bool) winapi.Point {
	if slot, ok := s.edgeLayout[h]; ok && slot.group.display == display && slot.group.right == right {
		return slot.spot
	}
	return edgeSpot(home, display, right)
}

// Per-window tokens cancel stale z-order passes when a window is unparked
// or a newer layout is applied.

type edgeZItem struct {
	handle winapi.HWND
	token  *atomic.Uint64
	gen    uint64
	rank   int
}

type edgeZGroup struct {
	items []edgeZItem
}

// edgeZToken returns the generation counter for a parked window.
func (s *Service) edgeZToken(h winapi.HWND) *atomic.Uint64 {
	if s.edgeZTokens == nil {
		s.edgeZTokens = make(map[winapi.HWND]*atomic.Uint64)
	}
	if s.edgeZTokens[h] == nil {
		s.edgeZTokens[h] = &atomic.Uint64{}
	}
	return s.edgeZTokens[h]
}

// invalidateEdgeZ cancels any pending order operation for h.
func (s *Service) invalidateEdgeZ(h winapi.HWND) {
	if token := s.edgeZTokens[h]; token != nil {
		token.Add(1)
	}
}

// applyEdgeZOrder changes only parked root windows. The work runs off the
// UI thread because SetWindowPos can wait for another app's window thread.
func (s *Service) applyEdgeZOrder() {
	groups := make(map[edgeGroupKey][]edgeZItem)
	for h, p := range s.parked {
		if p.Owner != 0 || s.lifted[h] || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		slot, ok := s.edgeLayout[h]
		if !ok {
			continue
		}
		token := s.edgeZToken(h)
		groups[slot.group] = append(groups[slot.group], edgeZItem{
			handle: h, token: token, gen: token.Add(1), rank: slot.rank,
		})
	}
	ordered := make([]edgeZGroup, 0, len(groups))
	for _, items := range groups {
		slices.SortFunc(items, func(a, b edgeZItem) int { return a.rank - b.rank })
		ordered = append(ordered, edgeZGroup{items: items})
	}
	if len(ordered) == 0 {
		return
	}

	go func() {
		raiseOrder.Lock()
		defer raiseOrder.Unlock()
		const flags = winapi.SwpNoMove | winapi.SwpNoSize | winapi.SwpNoActivate |
			winapi.SwpNoRedraw | winapi.SwpNoOwnerZOrder
		for _, group := range ordered {
			// The lowest slot must be topmost: it covers the windows above
			// it, while leaving each earlier window's first 5px exposed.
			after := winapi.HwndTop
			for i := len(group.items) - 1; i >= 0; i-- {
				item := group.items[i]
				if item.token.Load() != item.gen || !winapi.IsWindow(item.handle) {
					continue
				}
				if winapi.IsHung(item.handle) || !winapi.SetWindowPos(item.handle, after, 0, 0, 0, 0, flags) {
					winapi.SetWindowPos(item.handle, after, 0, 0, 0, 0, flags|winapi.SwpAsyncWindowPos)
				}
				after = item.handle
			}
		}
	}()
}
