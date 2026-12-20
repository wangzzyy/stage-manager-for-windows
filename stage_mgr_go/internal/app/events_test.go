//go:build windows

package app

import (
	"testing"
	"time"
	"github.com/e1roy/stage_manager_for_windows/internal/stage"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)
func TestForgetDestroyedWindowClearsSavedZOrderRanks(t *testing.T) {
	const h winapi.HWND = 0x1234
	d := &display{
		zOrder:     map[winapi.HWND]int{h: 0},
		cardZOrder:        map[winapi.HWND]int{h: 2},
		cardZOrderPending: map[winapi.HWND]int{h: 1},
	}
	a := &App{displays: []*display{d}}
	a.forgetDestroyedWindow(h)
	if _, ok := d.zOrder[h]; ok {
		t.Fatal("destroyed HWND retained a live Z-order rank")
	}
	if _, ok := d.cardZOrder[h]; ok {
		t.Fatal("destroyed HWND retained a card Z-order rank")
	}
	if _, ok := d.cardZOrderPending[h]; ok {
		t.Fatal("destroyed HWND retained a pending card Z-order marker")
	}
}

func TestMinimizeTargetOnlyTakesStagedGroup(t *testing.T) {
	var first,other stage.Display
	first.Init("editor",time.Now());first.Switch([]string{"editor","terminal"},time.Now());other.Init("browser",time.Now())
	a:=&App{displays:[]*display{{model:first},{model:other}}};d:=a.displays[0]
	if got:=minimizeNext(d,"editor");got==nil||len(got)!=0{t.Fatalf("group should leave stage = %v",got)}
	if got:=minimizeNext(d,"absent");got!=nil{t.Fatalf("unstaged app changed stage: %v",got)}
	if got:=minimizeNext(a.displays[1],"browser");got==nil||len(got)!=0{t.Fatalf("last app should clear stage: %v",got)}
}
func TestClearStagesSkipsEmptyAndDisabledAndDoesNotToggle(t *testing.T) {
	var filled,empty,disabled stage.Display
	filled.Init("editor",time.Now());disabled.Init("other",time.Now())
	a:=&App{displays:[]*display{{mon:winapi.Monitor{Device:"on"},model:filled},{mon:winapi.Monitor{Device:"empty"},model:empty},{mon:winapi.Monitor{Device:"off"},model:disabled}}}
	a.settings.Displays=map[string]bool{"off":false}
	got:=a.stagesToClear();if len(got)!=1||got[0]!=a.displays[0]{t.Fatalf("stages to clear = %v",got)}
	a.displays[0].model.Switch(nil,time.Now())
	if got=a.stagesToClear();len(got)!=0{t.Fatalf("second clear should remain empty: %v",got)}
}
func TestMinimizeWaitsForNativeIconicTransition(t *testing.T) {
	target:=&minimizeTarget{}
	if restore,done:=target.observe(false);restore||done{t.Fatal("do not switch before native minimize")}
	if restore,done:=target.observe(true);!restore||done{t.Fatal("iconic window must be restored before parking")}
	if restore,done:=target.observe(false);restore||!done{t.Fatal("switch only after asynchronous restore")}
}
func TestClearStagesHonorsStageInFlight(t *testing.T) {
	var model stage.Display;model.Init("old",time.Now())
	d:=&display{mon:winapi.Monitor{Device:"on"},model:model}
	a:=&App{displays:[]*display{d},queued:map[*display]*switchRequest{}}
	a.running=&switchRequest{d:d,next:[]string{"new"}}
	if got:=a.stagesToClear();len(got)!=1||got[0]!=d{t.Fatalf("incoming stage must be cleared: %v",got)}
	a.queued[d]=&switchRequest{d:d,next:nil}
	if got:=a.stagesToClear();len(got)!=0{t.Fatalf("clear already queued must not toggle: %v",got)}
}
func TestDesktopShortcutsOnlyTakenWhenStagesCanBeHidden(t *testing.T) {
	a:=&App{displays:[]*display{{mon:winapi.Monitor{Device:"enabled"}}}}
	if a.wantsWinDesktop(){t.Fatal("native shortcuts must work when hideInactive is off")}
	a.settings.HideInactive=true
	if !a.wantsWinDesktop(){t.Fatal("managed stage should take shortcuts")}
	a.settings.Displays=map[string]bool{"enabled":false}
	if a.wantsWinDesktop(){t.Fatal("native shortcuts must work with no managed displays")}
	a.settings.Displays=nil;a.quitting=true
	if a.wantsWinDesktop(){t.Fatal("native shortcuts must work after shutdown")}
}
