package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestCancelCardDragWhenSourceOrTargetDisplayIsRetired(t *testing.T) {
	for _, retired := range []string{"source", "target"} {
		t.Run(retired, func(t *testing.T) {
			from := newDisplay(testMonitor("source"))
			to := newDisplay(testMonitor("target"))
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
			if a.cardDrag == nil && timer.Stop() {
				// The timer was stopped by cancellation; Stop returning true
				// here would mean the cancellation path did not stop it.
				t.Fatal("hover timer was not stopped")
			}
			st := from.cards["app"]
			if st.external || st.dragging || !st.returning || st.dx != 0 || st.dy != 0 || st.poses != nil {
				t.Fatalf("source card retained drag state: %+v", st)
			}
		})
	}
}

func testMonitor(device string) winapi.Monitor {
	return winapi.Monitor{Device: device}
}
