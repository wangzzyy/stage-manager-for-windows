package app

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo/ui"
)

func TestExplorerProcessIsFailClosed(t *testing.T) {
	for _, tt := range []struct {
		path string
		want bool
	}{
		{path: `C:\Windows\explorer.exe`, want: true},
		{path: `c:\WINDOWS\EXPLORER.EXE`, want: true},
		{path: `C:\Apps\editor.exe`},
		{path: ""},
	} {
		if got := isExplorerProcess(tt.path); got != tt.want {
			t.Errorf("isExplorerProcess(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestExternalDragEntryRequiresPointerReentry(t *testing.T) {
	origin := winapi.Point{X: 100, Y: 100}
	hits := []ui.Rect{{X: 20, Y: 20, W: 50, H: 50}}
	keys := []string{"mail"}
	point := func(x, y int32) winapi.Point { return winapi.Point{X: origin.X+x, Y: origin.Y+y} }
	tests := []struct {
		name string
		from, to winapi.Point
		want string
	}{
		{name: "enter", from: point(10, 45), to: point(25, 45), want: "mail"},
		{name: "stay", from: point(25, 45), to: point(40, 45)},
		{name: "leave", from: point(40, 45), to: point(80, 45)},
		{name: "reenter", from: point(80, 45), to: point(40, 45), want: "mail"},
		{name: "fast sweep", from: point(10, 45), to: point(80, 45), want: "mail"},
		{name: "stationary", from: point(40, 45), to: point(40, 45)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := externalDragEntry(tt.from, tt.to, origin, 1, hits, keys)
			if got != tt.want { t.Fatalf("entry = %q, want %q", got, tt.want) }
		})
	}
}

func TestExternalDragEntryUsesTopmostRenderedCard(t *testing.T) {
	hits := []ui.Rect{{X: 10, Y: 10, W: 50, H: 50}, {X: 20, Y: 20, W: 50, H: 50}}
	got, _ := externalDragEntry(winapi.Point{X: 0, Y: 35}, winapi.Point{X: 25, Y: 35},
		winapi.Point{}, 1, hits, []string{"back", "front"})
	if got != "front" { t.Fatalf("entry = %q, want front", got) }
}

func TestExternalDragHitAtIgnoresInvalidScale(t *testing.T) {
	got, _ := externalDragHitAt(winapi.Point{}, winapi.Point{}, 0,
		[]ui.Rect{{X: 0, Y: 0, W: 10, H: 10}}, []string{"card"})
	if got != "" { t.Fatalf("hit = %q, want no hit", got) }
}
