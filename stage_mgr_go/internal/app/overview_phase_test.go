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
