//go:build windows

package catalog

import (
	"testing"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestAltTabRepresentative(t *testing.T) {
	const (
		root winapi.HWND = 1
		popup winapi.HWND = 2
		nested winapi.HWND = 3
		appWindow uint32 = winapi.WsExAppWindow
	)
	parents := map[winapi.HWND]winapi.HWND{root: root, popup: root, nested: root}
	popups := map[winapi.HWND]winapi.HWND{root: popup, popup: popup, nested: nested}
	visible := map[winapi.HWND]bool{root: true, popup: true, nested: false}
	rootOwner := func(h winapi.HWND) winapi.HWND { return parents[h] }
	lastActivePopup := func(h winapi.HWND) winapi.HWND { return popups[h] }
	isVisible := func(h winapi.HWND) bool { return visible[h] }

	for _, tc := range []struct {
		name string
		h winapi.HWND
		style uint32
		want bool
	}{
		{name: "visible last active popup represents owner cluster", h: popup, want: true},
		{name: "root owner is omitted while its popup is visible", h: root, want: false},
		{name: "appwindow opts out of owner chain", h: root, style: appWindow, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := altTabRepresentativeBy(tc.h, tc.style, rootOwner, lastActivePopup, isVisible); got != tc.want {
				t.Fatalf("altTabRepresentativeBy(%v, %x) = %v, want %v", tc.h, tc.style, got, tc.want)
			}
		})
	}
}

func TestAltTabRepresentativeFallsBackToRootWhenPopupHidden(t *testing.T) {
	const root, popup winapi.HWND = 10, 11
	got := altTabRepresentativeBy(root, 0,
		func(winapi.HWND) winapi.HWND { return root },
		func(winapi.HWND) winapi.HWND { return popup },
		func(winapi.HWND) bool { return false },
	)
	if !got {
		t.Fatal("root owner should represent the cluster when its last active popup is hidden")
	}
}
