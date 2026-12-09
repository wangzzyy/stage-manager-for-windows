//go:build windows

package winapi

import (
	"testing"
	"unsafe"
)

func TestWindowPlacementMatchesWin32ABI(t *testing.T) {
	if got:=unsafe.Sizeof(nativeWindowPlacement{}); got!=44 { t.Fatalf("WINDOWPLACEMENT size=%d, want 44",got) }
}

func TestIsSnappedRect(t *testing.T) {
	work:=Rect{Left:0,Top:0,Right:1920,Bottom:1080}
	cases:=[]struct{name string; rect Rect; want bool}{
		{"left-half",Rect{0,0,960,1080},true},
		{"right-half",Rect{960,0,1920,1080},true},
		{"quarter",Rect{0,0,960,540},true},
		{"ordinary",Rect{100,100,900,700},false},
		{"full-monitor",work,false},
	}
	for _,tc:=range cases { t.Run(tc.name,func(t *testing.T) {
		if got:=isSnappedRect(tc.rect,work); got!=tc.want { t.Fatalf("got %v, want %v",got,tc.want) }
	}) }
}


func TestPlacementCoordinateConversion(t *testing.T) {
	m := Monitor{
		Monitor: Rect{Left: -1920, Top: 0, Right: 0, Bottom: 1080},
		Work:    Rect{Left: -1880, Top: 0, Right: 0, Bottom: 1040},
	}
	workspace := Rect{Left: 100, Top: 120, Right: 900, Bottom: 720}
	wantScreen := Rect{Left: 140, Top: 120, Right: 940, Bottom: 720}
	if got := placementToScreen(workspace, m, false); got != wantScreen {
		t.Fatalf("placementToScreen = %#v, want %#v", got, wantScreen)
	}
	if got := screenToPlacement(wantScreen, m, false); got != workspace {
		t.Fatalf("screenToPlacement = %#v, want %#v", got, workspace)
	}
	if got := placementToScreen(workspace, m, true); got != workspace {
		t.Fatalf("tool-window placement changed: %#v", got)
	}
}

func TestPlacementAtScreenPointAcrossDisplays(t *testing.T) {
	source := Monitor{
		Monitor: Rect{Left:-1920,Top:0,Right:0,Bottom:1080},
		Work: Rect{Left:-1880,Top:0,Right:0,Bottom:1040},
	}
	target := Monitor{
		Monitor: Rect{Left:0,Top:0,Right:1920,Bottom:1080},
		Work: Rect{Left:0,Top:0,Right:1920,Bottom:1040},
	}
	normal := Rect{Left:100,Top:120,Right:900,Bottom:720}
	got := placementAtScreenPoint(normal,source,target,Point{X:800,Y:300},false)
	want := Rect{Left:800,Top:300,Right:1600,Bottom:900}
	if got != want { t.Fatalf("placementAtScreenPoint = %#v, want %#v",got,want) }
}

func TestPlacementAtScreenRectUsesTargetWorkspaceCoordinates(t *testing.T) {
	target := Monitor{
		Monitor: Rect{Left: 1920, Top: 0, Right: 3840, Bottom: 1080},
		Work:    Rect{Left: 1920, Top: 40, Right: 3840, Bottom: 1040},
	}
	screen := Rect{Left: 2000, Top: 120, Right: 2800, Bottom: 720}
	snapshot := WindowPlacementSnapshot{NormalPosition: Rect{Left: 10, Top: 20, Right: 810, Bottom: 620}}
	got := PlacementAtScreenRect(snapshot, screen, target, false)
	want := screen.Offset(target.Monitor.Left-target.Work.Left, target.Monitor.Top-target.Work.Top)
	if got.NormalPosition != want {
		t.Fatalf("NormalPosition = %#v, want %#v", got.NormalPosition, want)
	}
}


func TestNormalRectUsesMonitorContainingSavedPlacement(t *testing.T) {
	left := Monitor{
		Monitor: Rect{Left: -1920, Top: 0, Right: 0, Bottom: 1080},
		Work:    Rect{Left: -1880, Top: 0, Right: 0, Bottom: 1040},
	}
	right := Monitor{
		Monitor: Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		Work:    Rect{Left: 0, Top: 40, Right: 1920, Bottom: 1080},
	}
	snapshot := WindowPlacementSnapshot{
		NormalPosition: Rect{Left: -1840, Top: 100, Right: -1040, Bottom: 700},
	}
	got, monitor := placementScreenRect(snapshot, []Monitor{left, right}, right, false)
	want := Rect{Left: -1800, Top: 100, Right: -1000, Bottom: 700}
	if got != want {
		t.Fatalf("placementScreenRect = %#v, want %#v", got, want)
	}
	if monitor.Device != left.Device || monitor.Monitor != left.Monitor {
		t.Fatalf("placement monitor = %#v, want %#v", monitor, left)
	}
}
