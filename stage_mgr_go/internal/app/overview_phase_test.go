package app

import (
	"image"
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func TestOverviewPhaseTransitions(t *testing.T) {
	var p overviewPhase
	for _, next := range []overviewPhase{ovShooting,ovShowing,ovHolding,ovOpening,ovOpen,ovClosing,ovLanding,ovLanded,ovHidden} {
		if !p.to(next) { t.Fatalf("transition to %s rejected from %s",next,p) }
	}
	if p.to(ovOpening) { t.Fatal("hidden overview transitioned directly to opening") }
}

func TestOverviewPhaseCapabilities(t *testing.T) {
	if ovShooting.opened() || ovShowing.opened() || ovHolding.opened() { t.Fatal("pre-takeoff phase reported opened") }
	if !ovOpening.opened() || !ovOpen.opened() { t.Fatal("visible overview did not report opened") }
	if !ovOpening.moving() || !ovClosing.moving() || ovOpen.moving() { t.Fatal("moving phase classification is wrong") }
	if !ovClosing.closing() || !ovLanding.closing() || !ovLanded.closing() { t.Fatal("closing phase classification is wrong") }
	if !ovHolding.live() || !ovOpening.live() || !ovOpen.live() || ovClosing.live() { t.Fatal("interactive phase classification is wrong") }
}


func TestOverviewLandingOrderPreservesTileOrderAndOnlyPromotesFocus(t *testing.T) {
	const (
		first  winapi.HWND = 101
		second winapi.HWND = 202
		third  winapi.HWND = 303
	)
	tiles := []ovTile{
		{w: catalog.Window{HWND: first, Z: 2}},
		{w: catalog.Window{HWND: second, Z: 0}},
		{w: catalog.Window{HWND: third, Z: 1}},
	}
	got := overviewLandingOrder(tiles, third)
	want := []winapi.HWND{third, first, second}
	if len(got) != len(want) {
		t.Fatalf("overviewLandingOrder() length = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].w.HWND != want[i] {
			t.Fatalf("overviewLandingOrder() = %v, want HWND order %v", hwndsFromTiles(got), want)
		}
	}
	withoutFocus := overviewLandingOrder(tiles, 0)
	for i := range tiles {
		if withoutFocus[i].w.HWND != tiles[i].w.HWND {
			t.Fatalf("overviewLandingOrder() changed tile order without focus: %v", hwndsFromTiles(withoutFocus))
		}
	}
}

func hwndsFromTiles(tiles []ovTile) []winapi.HWND {
	out := make([]winapi.HWND, len(tiles))
	for i, tile := range tiles {
		out[i] = tile.w.HWND
	}
	return out
}

func TestOverviewTileRefreshesLateStill(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	first := time.Unix(100, 0)
	later := first.Add(time.Second)
	firstBitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 20, 20)))
	m.stills[h] = &still{at: first, fly: firstBitmap}
	tile := ovTile{w: catalog.Window{HWND: h}, stillAt: time.Time{}}

	if !tile.refreshStill(m) {
		t.Fatal("tile did not bind the available still")
	}
	if !tile.stillAt.Equal(first) || tile.still != firstBitmap {
		t.Fatalf("first still binding = (%v, %p), want (%v, %p)", tile.stillAt, tile.still, first, firstBitmap)
	}
	if tile.refreshStill(m) {
		t.Fatal("tile rebound an unchanged still")
	}

	laterBitmap := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 30, 30)))
	m.stills[h] = &still{at: later, fly: laterBitmap}
	if !tile.refreshStill(m) {
		t.Fatal("tile did not rebind a late newer still")
	}
	if !tile.stillAt.Equal(later) || tile.still != laterBitmap {
		t.Fatalf("late still binding = (%v, %p), want (%v, %p)", tile.stillAt, tile.still, later, laterBitmap)
	}
}
