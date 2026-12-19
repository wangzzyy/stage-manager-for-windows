package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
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

func TestForgetDestroyedWindowClearsDragTransaction(t *testing.T) {
	h := winapi.HWND(123)
	timer := time.NewTimer(time.Hour)
	a := &App{
		drag: &drag{h: h, dwell: timer},
		dropHomes: map[winapi.HWND]winapi.Rect{h: {Left: 1, Top: 2, Right: 3, Bottom: 4}},
		dragRestore: map[winapi.HWND]windowDragSnapshot{h: {mode: windowDragMaximized}},
		dragHints: map[winapi.HWND]windowDragSnapshot{h: {mode: windowDragSnapped}},
		snapAssistTimers: map[winapi.HWND]*time.Timer{h: time.NewTimer(time.Hour)},
		snapAssistCandidates: map[winapi.HWND]snapAssistCandidate{h: {}},
		handoffHidden: map[winapi.HWND]time.Time{h: time.Now()},
		activeWindowHandoffs: map[winapi.HWND]time.Time{h: time.Now()},
	}

	a.forgetDestroyedWindow(h)

	if a.drag != nil {
		t.Fatal("destroyed HWND retained an active drag session")
	}
	if timer.Stop() {
		t.Fatal("destroyed HWND drag dwell timer was not stopped")
	}
	if _, ok := a.dropHomes[h]; ok {
		t.Fatal("destroyed HWND retained a drop home")
	}
	if _, ok := a.snapAssistTimers[h]; ok {
		t.Fatal("destroyed HWND retained a Snap Assist timer")
	}
	if len(a.dragRestore)+len(a.dragHints)+len(a.snapAssistCandidates)+len(a.handoffHidden)+len(a.activeWindowHandoffs) != 0 {
		t.Fatal("destroyed HWND retained keyed drag or handoff state")
	}
}

func TestOldHandoffTimerCannotClearNewTransaction(t *testing.T) {
	h := winapi.HWND(123)
	oldToken := time.Now().Add(-time.Minute)
	newToken := time.Now()
	a := &App{
		activeWindowHandoffs: map[winapi.HWND]time.Time{h: newToken},
		handoffHidden:        map[winapi.HWND]time.Time{h: newToken},
	}

	a.clearWindowHandoff(h, oldToken)
	if a.activeWindowHandoffs[h] != newToken || a.handoffHidden[h] != newToken {
		t.Fatal("stale handoff cleanup changed the newer transaction")
	}

	a.clearWindowHandoff(h, newToken)
	if _, ok := a.activeWindowHandoffs[h]; ok {
		t.Fatal("current handoff token was not cleared")
	}
	if _, ok := a.handoffHidden[h]; ok {
		t.Fatal("current handoff hidden marker was not cleared")
	}
}
