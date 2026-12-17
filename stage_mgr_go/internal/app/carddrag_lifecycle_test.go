package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestCancelCardDragWhenSourceOrTargetDisplayIsRetired(t *testing.T) {
	for _, retired := range []string{"source", "target"} {
		t.Run(retired, func(t *testing.T) {
			from := newDisplay(winapi.Monitor{Device: "source"})
			to := newDisplay(winapi.Monitor{Device: "target"})
			from.cards = map[string]*cardState{
				"app": {external: true, dragging: true, dx: 24, dy: -12, returning: false},
			}
			timer := time.NewTimer(time.Hour)
			a := &App{cardDrag: &cardDrag{from: from, key: "app", to: to, hoverTimer: timer}}
			d := to
			if retired == "source" {
				d = from
			}

			a.cancelCardDragForDisplay(d)

			if a.cardDrag != nil {
				t.Fatal("card drag survived retirement of one of its displays")
			}
			if timer.Stop() {
				t.Fatal("hover timer was not stopped")
			}
			st := from.cards["app"]
			if st.external || st.dragging || !st.returning || st.dx != 0 || st.dy != 0 || st.poses != nil {
				t.Fatalf("source card retained drag state: %+v", st)
			}
		})
	}
}


func TestLiveCardSetRejectsRetiredDisplayAndStaleKey(t *testing.T) {
	d := newDisplay(winapi.Monitor{Device: "display"})
	card := &set{key: "app"}
	d.sets = []*set{card}
	a := &App{displays: []*display{d}}

	if got := a.liveCardSet(d, "app"); got != card {
		t.Fatal("live card was not resolved")
	}
	if got := a.liveCardSet(d, "missing"); got != nil {
		t.Fatal("missing card was resolved")
	}

	a.displays = nil
	if got := a.liveCardSet(d, "app"); got != nil {
		t.Fatal("card operation was allowed on a retired display")
	}
}
