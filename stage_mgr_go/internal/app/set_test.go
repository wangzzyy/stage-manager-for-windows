package app

import (
	"slices"
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// A card shows every app of its set, and the windows it shows overlap as
// they do on the desktop, so that they keep their order as they fly home.

func TestNewSetUsesSavedCardOrderInsteadOfStaleCatalogZ(t *testing.T) {
	w := func(hwnd winapi.HWND, z int, app string) catalog.Window {
		return catalog.Window{HWND: hwnd, App: app, Z: z}
	}
	windows := []catalog.Window{
		w(1, 0, "source"), // Native snapshot says source is in front.
		w(2, 1, "target"),
	}
	// The merge transaction saved the opposite order for the card preview.
	applySavedCardZOrder(windows, map[winapi.HWND]int{1: 1, 2: 0})
	source := &group{app: "source", z: 0, windows: []catalog.Window{windows[0]}}
	target := &group{app: "target", z: 1, windows: []catalog.Window{windows[1]}}
	got := newSet([]*group{source, target}).stacked()
	if len(got) != 2 || got[0].HWND != 2 || got[1].HWND != 1 {
		t.Fatalf("card stack order = %v, want [2 1]", []winapi.HWND{got[0].HWND, got[1].HWND})
	}
}

func TestSetShowsWindowsInZOrder(t *testing.T) {
	w := func(z int, app string) catalog.Window { return catalog.Window{App: app, Z: z} }
	a := &group{app: "a", z: 0, windows: []catalog.Window{w(0, "a"), w(1, "a"), w(3, "a")}}
	b := &group{app: "b", z: 1, windows: []catalog.Window{w(2, "b")}}
	s := newSet([]*group{b, a})
	var got []int
	for _, x := range s.windows {
		got = append(got, x.Z)
	}
	if want := []int{0, 1, 2, 3}; !slices.Equal(got, want) {
		t.Fatalf("z-order %v, want %v", got, want)
	}
	// With room for one window of each app only, both apps still show.
	a.windows = []catalog.Window{w(0, "a"), w(1, "a"), w(2, "a")}
	b.windows = []catalog.Window{w(3, "b")}
	s = newSet([]*group{a, b})
	if !slices.ContainsFunc(s.stacked(), func(x catalog.Window) bool { return x.App == "b" }) {
		t.Fatalf("b does not show: %v", s.stacked())
	}
	got = got[:0]
	for _, x := range s.stacked() {
		got = append(got, x.Z)
	}
	if want := []int{0, 1, 3}; !slices.Equal(got, want) {
		t.Fatalf("shown %v, want %v", got, want)
	}
}
