//go:build windows

package parking

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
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

	rootSlots := make(map[winapi.HWND]edgeSlot)
	changed := false
	for h, p := range s.parked {
		if p.Owner != 0 {
			continue
		}
		slot, ok := next[h]
		if !ok || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		rootSlots[h] = slot
		if p.Home.W() != slot.home.W() || p.Home.H() != slot.home.H() {
			p.Home.Right = p.Home.Left + slot.home.W()
			p.Home.Bottom = p.Home.Top + slot.home.H()
			changed = true
		}
		if p.Spot != slot.spot {
			p.Spot = slot.spot
			p.At = time.Now()
			if !s.lifted[h] {
				move(h, slot.spot)
			}
			changed = true
		}
		s.parked[h] = p
	}
	// Owned dialogs keep their offset from the root window, following both
	// its vertical slot and the selected left/right display edge.
	for h, p := range s.parked {
		if p.Owner == 0 || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		slot, ok := rootSlots[p.Owner]
		owner, exists := s.parked[p.Owner]
		if !ok || !exists {
			continue
		}
		spot := edgeSpot(p.Home, slot.group.display, slot.group.right)
		spot.Y = owner.Spot.Y + p.Home.Top - owner.Home.Top
		if p.Spot == spot {
			continue
		}
		p.Spot = spot
		p.At = time.Now()
		if !s.lifted[h] {
			move(h, spot)
		}
		s.parked[h] = p
		changed = true
	}

	s.edgeLayout = next
	s.applyEdgeZOrder()
	if changed || len(s.parked) > 0 {
		s.save()
	}
}

// SetLegacyLayout moves parked windows directly from their current parking
// spots to PR #96's off-screen spots. It deliberately keeps Home and Owner
// unchanged: switching modes must not briefly expose windows on the desktop.
func (s *Service) SetLegacyLayout() {
	type rootTarget struct {
		home winapi.Rect
		spot winapi.Point
	}
	roots := make(map[winapi.HWND]rootTarget)
	for h, p := range s.parked {
		if p.Owner != 0 || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		home := onDesktop(p.Home)
		spot := spotFor(home)
		roots[h] = rootTarget{home: home, spot: spot}
		p.Spot = spot
		p.At = time.Now()
		s.parked[h] = p
		if !s.lifted[h] {
			move(h, spot)
		}
	}

	// Keep owned dialogs travelling with their root, just as the original
	// off-screen parking path does. If that translated rectangle would still
	// be on a display, park the dialog independently instead.
	for h, p := range s.parked {
		if p.Owner == 0 || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		root, ok := roots[p.Owner]
		if !ok {
			continue
		}
		home := onDesktop(p.Home)
		dx, dy := root.spot.X-root.home.Left, root.spot.Y-root.home.Top
		translated := home.Offset(dx, dy)
		spot := winapi.Point{X: translated.Left, Y: translated.Top}
		if winapi.OnAnyMonitor(translated) {
			spot = spotFor(home)
		}
		p.Spot = spot
		p.At = time.Now()
		s.parked[h] = p
		if !s.lifted[h] {
			move(h, spot)
		}
	}

	// Invalidate in-flight edge Z-order work before dropping its layout.
	for h := range s.edgeLayout {
		s.invalidateEdgeZ(h)
	}
	s.edgeLayout = nil
	s.applyEdgeZOrder()
	if len(s.parked) > 0 {
		s.save()
	}
}

// edgeSpotFor returns a window's cached position, falling back to the
// ordinary edge position before the first complete layout is available.
func (s *Service) edgeSpotFor(h winapi.HWND, home, display winapi.Rect, right bool) winapi.Point {
	// An escaped window may have been resized by Snap Assist while it was
	// temporarily on-screen. Its saved Home and Spot are the authoritative
	// pre-escape parking geometry; the edge layout may have been refreshed
	// from the transient snapped rectangle or may no longer match this edge.
	if previous, escaped := s.escaped[h]; escaped && !previous.Home.Empty() {
		spot := edgeSpot(previous.Home, display, right)
		spot.Y = previous.Spot.Y
		return spot
	}
	if slot, ok := s.edgeLayout[h]; ok && slot.group.display == display && slot.group.right == right {
		// A stateful window can grow from its restored size to the monitor
		// size during a native drag before the cached layout is refreshed.
		// Keep its cached vertical rank, but move X outward when the live
		// window is wider than the cached home.
		spot := slot.spot
		if home.W() > slot.home.W() {
			spot.X = edgeSpot(home, display, right).X
		}
		return spot
	}
	return edgeSpot(home, display, right)
}

// Per-window tokens cancel stale z-order passes when a window is unparked
// or a newer layout is applied.

type edgeZGroupKey struct {
	display winapi.Rect
	right   bool
	topmost bool
}

type edgeZItem struct {
	handle winapi.HWND
	token  *atomic.Uint64
	gen    uint64
	rank   int
}

type edgeZGroup struct {
	key   edgeZGroupKey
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

// BeginEdgeZOrderBatch defers z-order work until the outermost batch ends.
// Parking several windows for one stage transition then needs one snapshot,
// one EnumWindows pass per Z band, and one background worker.
func (s *Service) BeginEdgeZOrderBatch() { s.edgeZBatch++ }

// EndEdgeZOrderBatch flushes one coalesced z-order update when the outermost
// batch ends. Calls may be nested by higher-level parking operations.
func (s *Service) EndEdgeZOrderBatch() {
	if s.edgeZBatch == 0 {
		return
	}
	s.edgeZBatch--
	if s.edgeZBatch == 0 && s.edgeZDirty {
		s.edgeZDirty = false
		callbacks := s.edgeZDone
		s.edgeZDone = nil
		s.applyEdgeZOrder(func() {
			for _, done := range callbacks {
				if done != nil {
					done()
				}
			}
		})
	}
}

func splitCardZOrderBands(handles []winapi.HWND, isTopmost func(winapi.HWND) bool) (topmost, ordinary []winapi.HWND) {
	for _, h := range handles {
		if isTopmost(h) {
			topmost = append(topmost, h)
		} else {
			ordinary = append(ordinary, h)
		}
	}
	return topmost, ordinary
}

func edgeLayoutOwnsCardOrder(handles []winapi.HWND, parkedWindows map[winapi.HWND]parked, layout map[winapi.HWND]edgeSlot) bool {
	for _, h := range handles {
		if _, parked := parkedWindows[h]; parked {
			if _, managed := layout[h]; managed {
				return true
			}
		}
	}
	return false
}

// reorderParkedCardRanks assigns the requested card order to the same rank
// slots its parked members already occupy. Other parked cards keep their
// relative positions, while the dragged source stays ahead of its target.
func reorderParkedCardRanks(handles []winapi.HWND, parkedWindows map[winapi.HWND]parked, layout map[winapi.HWND]edgeSlot, isTopmost func(winapi.HWND) bool) {
	groups := make(map[edgeZGroupKey][]winapi.HWND)
	for _, h := range handles {
		if _, ok := parkedWindows[h]; !ok {
			continue
		}
		slot, ok := layout[h]
		if !ok {
			continue
		}
		key := edgeZGroupKey{display: slot.group.display, right: slot.group.right, topmost: isTopmost(h)}
		groups[key] = append(groups[key], h)
	}
	for _, group := range groups {
		ranks := make([]int, 0, len(group))
		for _, h := range group {
			ranks = append(ranks, layout[h].rank)
		}
		slices.Sort(ranks)
		for i, h := range group {
			slot := layout[h]
			slot.rank = ranks[len(ranks)-1-i]
			layout[h] = slot
		}
	}
}

// ApplyCardZOrder applies a card's logical order through the same serialized
// native Z-order path used by parking and edge layout.
func (s *Service) ApplyCardZOrder(handles []winapi.HWND, done func()) {
	ordered := make([]winapi.HWND, 0, len(handles))
	seen := make(map[winapi.HWND]bool, len(handles))
	for _, h := range handles {
		if h == 0 || seen[h] || !winapi.IsWindow(h) {
			continue
		}
		seen[h] = true
		ordered = append(ordered, h)
	}
	if len(ordered) < 2 {
		if done != nil {
			done()
		}
		return
	}

	gen := raising.Add(1)
	if edgeLayoutOwnsCardOrder(ordered, s.parked, s.edgeLayout) {
		reorderParkedCardRanks(ordered, s.parked, s.edgeLayout, func(h winapi.HWND) bool {
			return winapi.ExStyle(h)&winapi.WsExTopmost != 0
		})
		s.applyEdgeZOrder(done)
		return
	}
	for _, h := range ordered {
		s.invalidateEdgeZ(h)
	}

	go func() {
		raiseOrder.Lock()
		defer raiseOrder.Unlock()
		if raising.Load() != gen {
			if done != nil {
				done()
			}
			return
		}
		const flags = winapi.SwpNoMove | winapi.SwpNoSize | winapi.SwpNoActivate |
			winapi.SwpNoRedraw | winapi.SwpNoOwnerZOrder
		topmostBand, ordinaryBand := splitCardZOrderBands(ordered, func(h winapi.HWND) bool {
			return winapi.ExStyle(h)&winapi.WsExTopmost != 0
		})
		asyncUsed := false
		for _, band := range [][]winapi.HWND{topmostBand, ordinaryBand} {
			if len(band) < 2 {
				continue
			}
			insertAfter := winapi.HwndTop
			if winapi.ExStyle(band[0])&winapi.WsExTopmost != 0 {
				insertAfter = winapi.HwndTopmost
			}
			for _, h := range band {
				ok := false
				if !winapi.IsHung(h) {
					ok = winapi.SetWindowPos(h, insertAfter, 0, 0, 0, 0, flags)
				} else {
					asyncUsed = true
				}
				if !ok {
					asyncUsed = true
					ok = winapi.SetWindowPos(h, insertAfter, 0, 0, 0, 0, flags|winapi.SwpAsyncWindowPos)
				}
				if ok {
					insertAfter = h
				}
			}
		}

		actual := make([]winapi.HWND, 0, len(ordered))
		winapi.EnumWindows(func(h winapi.HWND) bool {
			if seen[h] {
				actual = append(actual, h)
			}
			return true
		})
		verified := true
		for _, topmost := range []bool{true, false} {
			want, _ := splitCardZOrderBands(ordered, func(h winapi.HWND) bool {
				return (winapi.ExStyle(h)&winapi.WsExTopmost != 0) == topmost
			})
			got, _ := splitCardZOrderBands(actual, func(h winapi.HWND) bool {
				return (winapi.ExStyle(h)&winapi.WsExTopmost != 0) == topmost
			})
			if len(want) != len(got) {
				verified = false
				continue
			}
			for i := range want {
				if want[i] != got[i] {
					verified = false
					break
				}
			}
		}
		if done != nil {
			if asyncUsed || !verified {
				time.AfterFunc(500*time.Millisecond, done)
			} else {
				done()
			}
		}
	}()
}

// applyEdgeZOrder changes only parked root windows. The parked stack stays
// below every non-parked window in its Z band; within that stack, lower
// title-bar slots sit above the ones before them.
func (s *Service) applyEdgeZOrder(callbacks ...func()) {
	var done func()
	if len(callbacks) > 0 {
		done = callbacks[0]
	}
	if s.edgeZBatch > 0 {
		s.edgeZDirty = true
		if done != nil {
			s.edgeZDone = append(s.edgeZDone, done)
		}
		return
	}
	s.edgeZDirty = false
	groups := make(map[edgeZGroupKey][]edgeZItem)
	parkedHandles := make(map[winapi.HWND]struct{}, len(s.parked))
	for h := range s.parked {
		parkedHandles[h] = struct{}{}
	}
	for h, p := range s.parked {
		if p.Owner != 0 || s.lifted[h] || !winapi.IsWindow(h) || winapi.IsIconic(h) {
			continue
		}
		slot, ok := s.edgeLayout[h]
		if !ok {
			continue
		}
		key := edgeZGroupKey{
			display: slot.group.display, right: slot.group.right,
			topmost: winapi.ExStyle(h)&winapi.WsExTopmost != 0,
		}
		token := s.edgeZToken(h)
		groups[key] = append(groups[key], edgeZItem{
			handle: h, token: token, gen: token.Add(1), rank: slot.rank,
		})
	}
	ordered := make([]edgeZGroup, 0, len(groups))
	for key, items := range groups {
		// Start with the lowest window and insert each next one below it.
		slices.SortFunc(items, func(a, b edgeZItem) int { return b.rank - a.rank })
		ordered = append(ordered, edgeZGroup{key: key, items: items})
	}
	if len(ordered) == 0 {
		if done != nil {
			done()
		}
		return
	}

	go func() {
		raiseOrder.Lock()
		asyncUsed := false
		defer func() {
			raiseOrder.Unlock()
			if done != nil {
				if asyncUsed {
					time.AfterFunc(500*time.Millisecond, done)
				} else {
					done()
				}
			}
		}()
		const flags = winapi.SwpNoMove | winapi.SwpNoSize | winapi.SwpNoActivate |
			winapi.SwpNoRedraw | winapi.SwpNoOwnerZOrder
		shell := winapi.ShellWindow()
		for _, group := range ordered {
			// EnumWindows is front-to-back. The last non-parked window in
			// this Z band is the anchor, keeping active windows above parking.
			var after winapi.HWND
			winapi.EnumWindows(func(h winapi.HWND) bool {
				if h == shell || catalog.IsDesktop(h) {
					return true
				}
				if _, isParked := parkedHandles[h]; isParked {
					return true
				}
				if (winapi.ExStyle(h)&winapi.WsExTopmost != 0) != group.key.topmost {
					return true
				}
				after = h
				return true
			})
			if after == 0 {
				if group.key.topmost {
					after = winapi.HwndTopmost
				} else {
					after = winapi.HwndTop
				}
			}
			for _, item := range group.items {
				if item.token.Load() != item.gen || !winapi.IsWindow(item.handle) ||
					(winapi.ExStyle(item.handle)&winapi.WsExTopmost != 0) != group.key.topmost {
					continue
				}
				if winapi.IsHung(item.handle) || !winapi.SetWindowPos(item.handle, after, 0, 0, 0, 0, flags) {
					asyncUsed = true
					winapi.SetWindowPos(item.handle, after, 0, 0, 0, 0, flags|winapi.SwpAsyncWindowPos)
				}
				after = item.handle
			}
		}
	}()
}