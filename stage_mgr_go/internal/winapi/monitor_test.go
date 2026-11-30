//go:build windows

package winapi

import "testing"

func TestMostlyOutside(t *testing.T) {
	left := Rect{0, 0, 5120, 2880}
	right := Rect{5120, 0, 10240, 2880}
	both := []Rect{left, right}
	cases := []struct {
		name string
		r    Rect
		want bool
	}{
		{"inside", Rect{1000, 100, 3000, 1100}, false},
		{"across two displays", Rect{4000, 100, 6000, 1100}, false},
		// QQ Music stops 100 pixels short of leaving the desktop.
		{"sliver at the edge", Rect{10140, 490, 14900, 2266}, true},
		{"half shown", Rect{9240, 0, 11240, 1000}, false},
		{"gone", Rect{10400, 0, 12000, 1000}, true},
		{"empty", Rect{}, false},
	}
	for _, c := range cases {
		if got := mostlyOutside(c.r, both); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFitInto(t *testing.T) {
	work := Rect{340, 0, 5120, 2784}
	cases := []struct {
		name string
		r    Rect
		want Rect
	}{
		{"already inside", Rect{1000, 100, 3000, 1100}, Rect{1000, 100, 3000, 1100}},
		{"off the right", Rect{4900, 100, 6900, 1100}, Rect{3120, 100, 5120, 1100}},
		{"under the strip", Rect{0, 100, 2000, 1100}, Rect{340, 100, 2340, 1100}},
		{"above the top", Rect{1000, -500, 3000, 500}, Rect{1000, 0, 3000, 1000}},
		{"larger than the area", Rect{6000, 3000, 12000, 6000}, Rect{340, 0, 6340, 3000}},
	}
	for _, c := range cases {
		if got := fitInto(c.r, work); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTaskbarEdgeAndBounds(t *testing.T) {
	monitor := Rect{Left: -1920, Top: 0, Right: 0, Bottom: 1080}
	cases := []struct {
		name string
		raw  Rect
		edge TaskbarEdge
		want Rect
	}{
		{"bottom", Rect{-1920, 1020, 0, 1080}, TaskbarEdgeBottom, Rect{-1920, 1020, 0, 1080}},
		{"top", Rect{-1920, 0, 0, 60}, TaskbarEdgeTop, Rect{-1920, 0, 0, 60}},
		{"left", Rect{-1920, 0, -1860, 1080}, TaskbarEdgeLeft, Rect{-1920, 0, -1860, 1080}},
		{"right", Rect{-60, 0, 0, 1080}, TaskbarEdgeRight, Rect{-60, 0, 0, 1080}},
		{"hidden bottom", Rect{-1920, 1078, 0, 1120}, TaskbarEdgeBottom, Rect{-1920, 1038, 0, 1080}},
		{"fully hidden bottom", Rect{-1920, 1080, 0, 1140}, TaskbarEdgeBottom, Rect{-1920, 1020, 0, 1080}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := taskbarEdgeForRect(c.raw, monitor); got != c.edge {
				t.Fatalf("edge=%v, want %v", got, c.edge)
			}
			got, ok := taskbarOnEdge(monitor, c.raw, c.edge)
			if !ok || got != c.want {
				t.Fatalf("normalized bounds=%+v, ok=%v, want %+v", got, ok, c.want)
			}
		})
	}
}

func TestTaskbarFromWorkArea(t *testing.T) {
	monitor := Rect{Left: 100, Top: 50, Right: 2020, Bottom: 1130}
	cases := []struct {
		name string
		work Rect
		edge TaskbarEdge
		want Rect
	}{
		{"bottom", Rect{100, 50, 2020, 1070}, TaskbarEdgeBottom, Rect{100, 1070, 2020, 1130}},
		{"top", Rect{100, 110, 2020, 1130}, TaskbarEdgeTop, Rect{100, 50, 2020, 110}},
		{"left", Rect{160, 50, 2020, 1130}, TaskbarEdgeLeft, Rect{100, 50, 160, 1130}},
		{"right", Rect{100, 50, 1960, 1130}, TaskbarEdgeRight, Rect{1960, 50, 2020, 1130}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := Monitor{Monitor: monitor, Work: c.work}
			got, edge, ok := taskbarFromWorkArea(m)
			if !ok || edge != c.edge || got != c.want {
				t.Fatalf("got %+v edge=%v ok=%v, want %+v edge=%v", got, edge, ok, c.want, c.edge)
			}
		})
	}
}

func TestTaskbarFromWorkAreaRejectsAmbiguousReservations(t *testing.T) {
	monitor := Rect{Left: 100, Top: 50, Right: 3540, Bottom: 1130}
	work := Rect{Left: 420, Top: 50, Right: 3540, Bottom: 1070}
	if _, _, ok := taskbarFromWorkArea(Monitor{Monitor: monitor, Work: work, Primary: true}); ok {
		t.Fatal("multiple work-area reservations are ambiguous and should not be guessed")
	}
}
