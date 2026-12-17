package app

import (
	"testing"
	"time"
)

func TestRetireDragDisplayClearsStaleReferences(t *testing.T) {
	retired, replacement := &display{}, &display{}
	timer := time.NewTimer(time.Hour)
	g := &drag{
		home: retired,
		at: retired,
		over: retired,
		stage: []string{"old-stage"},
		dwell: timer,
	}

	retireDragDisplay(g, retired, replacement)

	if g.home != replacement || g.at != replacement {
		t.Fatalf("drag was not rebased: home=%p at=%p", g.home, g.at)
	}
	if g.over != nil || g.stage != nil {
		t.Fatalf("retired stage reference survived: over=%p stage=%v", g.over, g.stage)
	}
	if g.dwell != nil || timer.Stop() {
		t.Fatal("dwell timer was not stopped and cleared")
	}
	if g.since.IsZero() {
		t.Fatal("rebase did not reset the dwell origin")
	}
}

func TestRetireUnrelatedDragDisplayLeavesSessionAlone(t *testing.T) {
	retired, home, at, over := &display{}, &display{}, &display{}, &display{}
	timer := time.NewTimer(time.Hour)
	g := &drag{home: home, at: at, over: over, stage: []string{"live-stage"}, dwell: timer}

	retireDragDisplay(g, retired, nil)

	if g.home != home || g.at != at || g.over != over || len(g.stage) != 1 || g.stage[0] != "live-stage" {
		t.Fatal("retiring an unrelated display changed the drag session")
	}
	if g.dwell != timer {
		t.Fatal("unrelated drag dwell timer was cleared")
	}
	if !timer.Stop() {
		t.Fatal("test timer unexpectedly stopped")
	}
}


func TestClearLandingCardStateWhenDisplayIsRetired(t *testing.T) {
	d := &display{cards: map[string]*cardState{
		"app": {
			externalLayer: true,
			externalPresented: true,
			externalAnimating: true,
			externalFrom: pose{x: 10, y: 20, w: 300, h: 200},
			externalStarted: time.Now(),
		},
	}}
	clearLandingCardState(&cardLanding{d: d, key: "app"})
	st := d.cards["app"]
	if st.externalLayer || st.externalPresented || st.externalAnimating ||
		st.externalFrom != (pose{}) || !st.externalStarted.IsZero() {
		t.Fatalf("retired landing left hidden-card state behind: %+v", st)
	}
}
