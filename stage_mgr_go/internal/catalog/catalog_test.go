//go:build windows

package catalog

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestAltTabRepresentative(t *testing.T) {
	const (
		root      winapi.HWND = 1
		popup     winapi.HWND = 2
		nested    winapi.HWND = 3
		appWindow uint32      = winapi.WsExAppWindow
	)

	tests := []struct {
		name    string
		h       winapi.HWND
		style   uint32
		parents map[winapi.HWND]winapi.HWND
		popups  map[winapi.HWND]winapi.HWND
		visible map[winapi.HWND]bool
		want    bool
	}{
		{
			name:    "owner represents cluster when its popup is visible",
			h:       root,
			parents: map[winapi.HWND]winapi.HWND{root: root},
			popups:  map[winapi.HWND]winapi.HWND{root: popup, popup: popup},
			visible: map[winapi.HWND]bool{popup: true},
			want:    true,
		},
		{
			name:    "visible popup does not replace its owner",
			h:       popup,
			parents: map[winapi.HWND]winapi.HWND{root: root, popup: root},
			popups:  map[winapi.HWND]winapi.HWND{root: popup, popup: popup},
			visible: map[winapi.HWND]bool{popup: true},
			want:    false,
		},
		{
			name:    "walks past hidden popup to next visible popup",
			h:       popup,
			parents: map[winapi.HWND]winapi.HWND{root: root, popup: root, nested: root},
			popups:  map[winapi.HWND]winapi.HWND{root: popup, popup: nested, nested: nested},
			visible: map[winapi.HWND]bool{nested: true},
			want:    true,
		},
		{
			name:    "appwindow opts out of owner chain",
			h:       popup,
			style:   appWindow,
			parents: map[winapi.HWND]winapi.HWND{root: root, popup: root},
			popups:  map[winapi.HWND]winapi.HWND{root: popup, popup: popup},
			visible: map[winapi.HWND]bool{popup: true},
			want:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rootOwner := func(h winapi.HWND) winapi.HWND { return tc.parents[h] }
			lastActivePopup := func(h winapi.HWND) winapi.HWND { return tc.popups[h] }
			isVisible := func(h winapi.HWND) bool { return tc.visible[h] }
			if got := altTabRepresentativeBy(tc.h, tc.style, rootOwner, lastActivePopup, isVisible); got != tc.want {
				t.Fatalf("altTabRepresentativeBy(%v, %x) = %v, want %v", tc.h, tc.style, got, tc.want)
			}
		})
	}
}

func TestAltTabRepresentativeFallsBackToRootWhenNoPopupExists(t *testing.T) {
	const root winapi.HWND = 10
	got := altTabRepresentativeBy(root, 0,
		func(winapi.HWND) winapi.HWND { return root },
		func(winapi.HWND) winapi.HWND { return root },
		func(winapi.HWND) bool { return false },
	)
	if !got {
		t.Fatal("root owner should represent the cluster when it has no active popup")
	}
}

func TestAltTabRepresentativeBreaksPopupCycles(t *testing.T) {
	const root, popup winapi.HWND = 20, 21
	got := altTabRepresentativeBy(root, 0,
		func(winapi.HWND) winapi.HWND { return root },
		func(h winapi.HWND) winapi.HWND {
			if h == root {
				return popup
			}
			return root
		},
		func(winapi.HWND) bool { return false },
	)
	if !got {
		t.Fatal("root owner should be the deterministic representative for a popup cycle")
	}
}
