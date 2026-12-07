package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCardOverlapTargetUsesRenderedBounds(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	rendered := ui.Rect{X: 30, Y: 40, W: 100, H: 80}
	d := &display{cards: map[string]*cardState{
		"target": {
			box:       layout,
			visualBox: rendered,
		},
	}}

	if got := cardOverlapTarget(d, "target", layout); got != rendered {
		t.Fatalf("cardOverlapTarget() = %#v, want rendered bounds %#v", got, rendered)
	}
}

func TestCardOverlapTargetFallsBackToCurrentBox(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	d := &display{cards: map[string]*cardState{
		"target": {box: layout},
	}}

	if got := cardOverlapTarget(d, "target", ui.Rect{}); got != layout {
		t.Fatalf("cardOverlapTarget() = %#v, want current box %#v", got, layout)
	}
}

func TestCardOverlapTargetFallsBackToLayout(t *testing.T) {
	layout := ui.Rect{X: 10, Y: 20, W: 100, H: 80}
	if got := cardOverlapTarget(&display{}, "missing", layout); got != layout {
		t.Fatalf("cardOverlapTarget() = %#v, want layout bounds %#v", got, layout)
	}
}
