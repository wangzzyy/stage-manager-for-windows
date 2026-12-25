package app

import (
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestEdgeWakeAllowed(t *testing.T) {
	const top, bottom, deadZone = 100, 1100, 80
	tests := []struct {
		name string
		y    int32
		want bool
	}{
		{name: "top boundary excluded", y: top + deadZone - 1, want: false},
		{name: "top boundary included", y: top + deadZone, want: true},
		{name: "middle included", y: 600, want: true},
		{name: "bottom boundary excluded", y: bottom - deadZone, want: false},
		{name: "bottom interior included", y: bottom - deadZone - 1, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := edgeWakeAllowed(tt.y, top, bottom, deadZone); got != tt.want {
				t.Fatalf("edgeWakeAllowed(%d) = %v, want %v", tt.y, got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideApplies(t *testing.T) {
	tests := []struct {
		name            string
		hideWhenCovered bool
		fullyCovered    bool
		want            bool
	}{
		{name: "enabled hides on partial coverage", hideWhenCovered: true, want: true},
		{name: "enabled hides on full coverage", hideWhenCovered: true, fullyCovered: true, want: true},
		{name: "disabled does not hide on partial coverage", want: false},
		{name: "disabled hides on full coverage", fullyCovered: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideApplies(tt.hideWhenCovered, tt.fullyCovered); got != tt.want {
				t.Fatalf("coveredAutoHideApplies() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideShouldLockZOrder(t *testing.T) {
	tests := []struct {
		name         string
		hideWhenCovered bool
		fullyCovered    bool
		shown           bool
		wantShown       bool
		want            bool
	}{
		{name: "fully covered strip begins hiding", hideWhenCovered: true, fullyCovered: true, shown: true, wantShown: false, want: true},
		{name: "disabled full coverage acquires hide lock", hideWhenCovered: true, fullyCovered: true, shown: true, wantShown: false, want: true},
		{name: "keep lock off during flight while shown", hideWhenCovered: true, fullyCovered: true, shown: true, wantShown: true, want: false},
		{name: "hover keeps strip shown", hideWhenCovered: true, fullyCovered: true, shown: true, wantShown: true, want: false},
		{name: "partially covered behavior unchanged", hideWhenCovered: true, fullyCovered: false, shown: true, wantShown: false, want: false},
		{name: "already hidden strip needs no new lock", hideWhenCovered: true, fullyCovered: true, shown: false, wantShown: false, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideShouldLockZOrder(tt.hideWhenCovered, tt.fullyCovered, tt.shown, tt.wantShown); got != tt.want {
				t.Fatalf("coveredAutoHideShouldLockZOrder() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideShouldHonorHold(t *testing.T) {
	tests := []struct {
		name            string
		hideWhenCovered bool
		fullyCovered    bool
		want            bool
	}{
		{name: "enabled setting honors hold", hideWhenCovered: true, fullyCovered: true, want: true},
		{name: "disabled fully covered starts hiding without hold", fullyCovered: true, want: false},
		{name: "disabled partial coverage keeps normal hold", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideShouldHonorHold(tt.hideWhenCovered, tt.fullyCovered); got != tt.want {
				t.Fatalf("coveredAutoHideShouldHonorHold() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStripPointerInBand(t *testing.T) {
	tests := []struct {
		name           string
		visible        bool
		inOverview     bool
		contains       bool
		slideOutLocked bool
		want           bool
	}{
		{name: "hidden strip is not hovered", contains: true, want: false},
		{name: "visible strip pointer inside", visible: true, contains: true, want: true},
		{name: "visible strip pointer outside", visible: true, contains: false, want: false},
		{name: "overview ignores strip band", visible: true, inOverview: true, contains: true, want: false},
		{name: "slide-out ignores pointer re-entry", visible: true, contains: true, slideOutLocked: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripPointerInBand(tt.visible, tt.inOverview, tt.contains, tt.slideOutLocked); got != tt.want {
				t.Fatalf("stripPointerInBand() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideShouldKeepShown(t *testing.T) {
	tests := []struct {
		name         string
		fullyCovered bool
		switching    bool
		inStrip      bool
		wantShown    bool
		want         bool
	}{
		{name: "wait for stage flights", fullyCovered: true, switching: true, want: true},
		{name: "hover keeps it shown", fullyCovered: true, inStrip: true, want: true},
		{name: "start hiding after flights and pointer leave", fullyCovered: true, want: false},
		{name: "partial coverage keeps prior decision", switching: true, want: false},
		{name: "existing reason to show remains", wantShown: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideShouldKeepShown(tt.fullyCovered, tt.switching, tt.inStrip, tt.wantShown); got != tt.want {
				t.Fatalf("coveredAutoHideShouldKeepShown() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideShouldLatchDuringFlight(t *testing.T) {
	tests := []struct {
		name         string
		hideWhenCovered bool
		fullyCovered    bool
		switching       bool
		shown           bool
		inStrip         bool
		want            bool
	}{
		{name: "latch before flight handoff", hideWhenCovered: true, fullyCovered: true, switching: true, shown: true, want: true},
		{name: "disabled full coverage latches flight lock", hideWhenCovered: true, fullyCovered: true, switching: true, shown: true, want: true},
		{name: "pointer over strip does not latch auto-hide", hideWhenCovered: true, fullyCovered: true, switching: true, shown: true, inStrip: true, want: false},
		{name: "not fully covered", hideWhenCovered: true, switching: true, shown: true, want: false},
		{name: "not switching", hideWhenCovered: true, fullyCovered: true, shown: true, want: false},
		{name: "not shown", hideWhenCovered: true, fullyCovered: true, switching: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideShouldLatchDuringFlight(tt.hideWhenCovered, tt.fullyCovered, tt.switching, tt.shown, tt.inStrip); got != tt.want {
				t.Fatalf("coveredAutoHideShouldLatchDuringFlight() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoveredAutoHideShouldReleaseZOrder(t *testing.T) {
	tests := []struct {
		name         string
		locked       bool
		fullyCovered bool
		switching    bool
		want         bool
	}{
		{name: "release after landing on non-fully-covered stage", locked: true, want: true},
		{name: "keep lock while fully covered", locked: true, fullyCovered: true, want: false},
		{name: "keep lock until flight handoff finishes", locked: true, switching: true, want: false},
		{name: "no lock to release", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := coveredAutoHideShouldReleaseZOrder(tt.locked, tt.fullyCovered, tt.switching); got != tt.want {
				t.Fatalf("coveredAutoHideShouldReleaseZOrder() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCardRestoreShouldLockZOrder(t *testing.T) {
	tests := []struct {
		name         string
		floating        bool
		hideWhenCovered bool
		covered         bool
		fullyCovered    bool
		want            bool
	}{
		{name: "floating auto-hide fully covered strip", floating: true, hideWhenCovered: true, covered: true, fullyCovered: true, want: true},
		{name: "floating fully covered with auto-hide disabled", floating: true, covered: true, fullyCovered: true, want: true},
		{name: "fixed fully covered strip", hideWhenCovered: true, covered: true, fullyCovered: true, want: false},
		{name: "floating partially covered strip", floating: true, hideWhenCovered: true, covered: true, want: false},
		{name: "floating uncovered strip", floating: true, hideWhenCovered: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cardRestoreShouldLockZOrder(tt.floating, tt.hideWhenCovered, tt.covered, tt.fullyCovered); got != tt.want {
				t.Fatalf("cardRestoreShouldLockZOrder() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCardRestoreZOrderLock(t *testing.T) {
	tests := []struct {
		name     string
		locked   bool
		floating        bool
		hideWhenCovered bool
		covered         bool
		full            bool
		want            bool
	}{
		{name: "acquire for floating auto-hide fully covered restore", floating: true, hideWhenCovered: true, covered: true, full: true, want: true},
		{name: "acquire for full coverage even when setting is disabled", floating: true, covered: true, full: true, want: true},
		{name: "do not acquire for fixed restore", hideWhenCovered: true, covered: true, full: true, want: false},
		{name: "do not acquire for partial coverage", floating: true, hideWhenCovered: true, covered: true, full: false, want: false},
		{name: "preserve existing lock through partial coverage", locked: true, floating: true, covered: true, want: true},
		{name: "preserve existing lock through fixed-mode restore until mode transition clears it", locked: true, covered: true, full: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cardRestoreZOrderLock(tt.locked, tt.floating, tt.hideWhenCovered, tt.covered, tt.full); got != tt.want {
				t.Fatalf("cardRestoreZOrderLock() = %v, want %v", got, tt.want)
			}
		})
	}
}


func TestGameFullscreenRestoreShown(t *testing.T) {
	tests := []struct {
		name string
		mode settings.Mode
		want bool
	}{
		{name: "fixed mode restores visible sidebar", mode: settings.Fixed, want: true},
		{name: "floating mode waits for edge reveal", mode: settings.Floating, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gameFullscreenRestoreShown(tt.mode); got != tt.want {
				t.Fatalf("gameFullscreenRestoreShown(%v) = %v, want %v", tt.mode, got, tt.want)
			}
		})
	}
}

func TestGameFullscreenIdentityChanged(t *testing.T) {
	tests := []struct {
		name string
		foreground, previousForeground winapi.HWND
		pid, previousPID uint32
		want bool
	}{
		{name: "foreground window changed", foreground: 20, previousForeground: 10, pid: 100, previousPID: 100, want: true},
		{name: "process identity changed with reused HWND", foreground: 10, previousForeground: 10, pid: 200, previousPID: 100, want: true},
		{name: "same foreground and process", foreground: 10, previousForeground: 10, pid: 100, previousPID: 100, want: false},
		{name: "foreground disappeared", previousForeground: 10, previousPID: 100, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gameFullscreenIdentityChanged(tt.foreground, tt.previousForeground, tt.pid, tt.previousPID); got != tt.want {
				t.Fatalf("gameFullscreenIdentityChanged() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSameProcessFullscreenOwner(t *testing.T) {
	tests := []struct {
		name string
		foreground, owner winapi.HWND
		foregroundPID, ownerPID uint32
		want bool
	}{
		{name: "same-process owned popup follows fullscreen owner", foreground: 10, owner: 20, foregroundPID: 100, ownerPID: 100, want: true},
		{name: "different process cannot inherit fullscreen state", foreground: 10, owner: 20, foregroundPID: 100, ownerPID: 200},
		{name: "same window is not an owner fallback", foreground: 10, owner: 10, foregroundPID: 100, ownerPID: 100},
		{name: "missing foreground is rejected", owner: 20, ownerPID: 100},
		{name: "missing owner is rejected", foreground: 10, foregroundPID: 100},
		{name: "zero process identity is rejected", foreground: 10, owner: 20, ownerPID: 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sameProcessFullscreenOwner(tt.foreground, tt.owner, tt.foregroundPID, tt.ownerPID); got != tt.want {
				t.Fatalf("sameProcessFullscreenOwner() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldSuppressFullscreenSidebar(t *testing.T) {
	tests := []struct {
		name                                                          string
		fullscreen, sameMonitor, manuallySelected, engineDetected bool
		want                                                        bool
	}{
		{name: "selected app covering its monitor", fullscreen: true, sameMonitor: true, manuallySelected: true, want: true},
		{name: "selected app in a window", sameMonitor: true, manuallySelected: true},
		{name: "selected app fullscreen on another monitor", fullscreen: true, manuallySelected: true},
		{name: "unselected ordinary app is unaffected", fullscreen: true, sameMonitor: true},
		{name: "unselected engine app remains the automatic exception", fullscreen: true, sameMonitor: true, engineDetected: true, want: true},
		{name: "engine app in a window is unaffected", sameMonitor: true, engineDetected: true},
		{name: "engine app on another monitor is unaffected", fullscreen: true, engineDetected: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldSuppressFullscreenSidebar(tt.fullscreen, tt.sameMonitor, tt.manuallySelected, tt.engineDetected)
			if got != tt.want {
				t.Fatalf("shouldSuppressFullscreenSidebar() = %v, want %v", got, tt.want)
			}
		})
	}
}


func TestGameFullscreenUpdateSchedule(t *testing.T) {
	tests := []struct {
		name        string
		event       uint32
		timerPending bool
		wantDelay   time.Duration
		wantSchedule bool
	}{
		{name: "first geometry event schedules bounded check", event: winapi.EventObjectLocationChange, wantDelay: gameFullscreenGeometryCheckInterval, wantSchedule: true},
		{name: "continuous geometry event does not reset pending check", event: winapi.EventObjectLocationChange, timerPending: true, wantSchedule: false},
		{name: "foreground event keeps settle debounce", event: winapi.EventSystemForeground, timerPending: true, wantDelay: gameFullscreenSettleDelay, wantSchedule: true},
		{name: "state event keeps settle debounce", event: winapi.EventObjectStateChange, wantDelay: gameFullscreenSettleDelay, wantSchedule: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotDelay, gotSchedule := gameFullscreenUpdateSchedule(tt.event, tt.timerPending)
			if gotDelay != tt.wantDelay || gotSchedule != tt.wantSchedule {
				t.Fatalf("gameFullscreenUpdateSchedule() = (%v, %v), want (%v, %v)", gotDelay, gotSchedule, tt.wantDelay, tt.wantSchedule)
			}
		})
	}
}

func TestCompactSortedInt32(t *testing.T) {
	tests := []struct {
		name string
		in   []int32
		want []int32
	}{
		{name: "empty", in: nil, want: nil},
		{name: "single", in: []int32{4}, want: []int32{4}},
		{name: "already unique", in: []int32{1, 3, 5}, want: []int32{1, 3, 5}},
		{name: "duplicates", in: []int32{1, 1, 2, 2, 2, 5, 5}, want: []int32{1, 2, 5}},
		{name: "all equal", in: []int32{7, 7, 7}, want: []int32{7}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compactSortedInt32(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("compactSortedInt32() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("compactSortedInt32() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

