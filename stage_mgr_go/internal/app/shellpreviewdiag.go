//go:build windows

package app

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

// shellPreviewETWState tracks an opt-in WPR recording. The capture is kept
// separate from normal thumbnail rendering and never changes source windows.
var shellPreviewETWState struct {
	sync.Mutex
	starting bool
	active   bool
	stopping bool
	path     string
	started  time.Time
	stop     chan struct{}
}

// checkShellPreviewWPR reports WPR availability, profile names and current
// recorder status in the application log.
func (a *App) checkShellPreviewWPR() {
	go func() {
		wpr, err := exec.LookPath("wpr.exe")
		if err != nil {
			debugf("Shell-preview ETW: wpr.exe not found; install Windows Performance Toolkit (Windows ADK)")
			return
		}
		profiles, profilesErr := exec.Command(wpr, "-profiles").CombinedOutput()
		status, statusErr := exec.Command(wpr, "-status").CombinedOutput()
		debugf("Shell-preview ETW: WPR=%q profiles_error=%v profiles=%q status_error=%v status=%q",
			wpr, profilesErr, strings.TrimSpace(string(profiles)), statusErr, strings.TrimSpace(string(status)))
	}()
}

// startShellPreviewETW starts a WPR GeneralProfile + GPU file-mode recording.
// It also samples the parked source HWNDs every 500ms for correlation with
// manually marked taskbar-preview open/close events.
func (a *App) startShellPreviewETW() {
	shellPreviewETWState.Lock()
	if shellPreviewETWState.starting || shellPreviewETWState.active || shellPreviewETWState.stopping {
		path := shellPreviewETWState.path
		shellPreviewETWState.Unlock()
		debugf("Shell-preview ETW: start ignored; a capture is already starting/running/stopping output=%q", path)
		return
	}
	shellPreviewETWState.starting = true
	shellPreviewETWState.Unlock()

	// Snapshot application-owned state on the UI thread; the sampler only
	// reads the resulting HWND list from its background goroutine.
	targets := a.shellPreviewETWTargets()
	go func() {
		wpr, err := exec.LookPath("wpr.exe")
		if err != nil {
			shellPreviewETWState.Lock()
			shellPreviewETWState.starting = false
			shellPreviewETWState.Unlock()
			debugf("Shell-preview ETW: wpr.exe not found; install Windows Performance Toolkit (Windows ADK)")
			return
		}

		profiles, err := exec.Command(wpr, "-profiles").CombinedOutput()
		if err != nil {
			shellPreviewETWState.Lock()
			shellPreviewETWState.starting = false
			shellPreviewETWState.Unlock()
			debugf("Shell-preview ETW: cannot query WPR profiles: %v output=%q", err, strings.TrimSpace(string(profiles)))
			return
		}
		if !strings.Contains(strings.ToLower(string(profiles)), "gpu") {
			shellPreviewETWState.Lock()
			shellPreviewETWState.starting = false
			shellPreviewETWState.Unlock()
			debugf("Shell-preview ETW: GPU profile unavailable; no capture started; profiles=%q", strings.TrimSpace(string(profiles)))
			return
		}

		path := filepath.Join(os.TempDir(), "StageManager-ShellPreview-"+time.Now().Format("20060102-150405")+".etl")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, startErr := exec.CommandContext(ctx, wpr, "-start", "GeneralProfile", "-start", "GPU", "-filemode").CombinedOutput()
		cancel()
		if startErr != nil {
			shellPreviewETWState.Lock()
			shellPreviewETWState.starting = false
			shellPreviewETWState.Unlock()
			debugf("Shell-preview ETW: WPR start failed (may require elevation or an idle WPR session): %v output=%q", startErr, strings.TrimSpace(string(out)))
			return
		}

		stop := make(chan struct{})
		started := time.Now()
		shellPreviewETWState.Lock()
		shellPreviewETWState.starting = false
		shellPreviewETWState.active = true
		shellPreviewETWState.path = path
		shellPreviewETWState.started = started
		shellPreviewETWState.stop = stop
		shellPreviewETWState.Unlock()

		log.Printf("stagebar: Shell-preview ETW START wall=%s output=%q parked_sources=%d profiles=GeneralProfile,GPU",
			started.Format(time.RFC3339Nano), path, len(targets))
		go sampleShellPreviewSources(targets, started, stop)
	}()
}

// shellPreviewETWTargets snapshots parked source HWNDs currently represented
// by StageManager card thumbnails. It only reads application/window state.
func (a *App) shellPreviewETWTargets() []winapi.HWND {
	var targets []winapi.HWND
	seen := make(map[winapi.HWND]bool)
	for _, d := range a.displays {
		if d.strip == nil {
			continue
		}
		for _, card := range d.strip.line.cards {
			for h := range card {
				if h != 0 && !seen[h] && winapi.IsWindow(h) && a.park.IsParked(h) {
					seen[h] = true
					targets = append(targets, h)
				}
			}
		}
	}
	return targets
}

func sampleShellPreviewSources(targets []winapi.HWND, started time.Time, stop <-chan struct{}) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			log.Printf("stagebar: Shell-preview ETW HWND sampling stopped elapsed=%s", time.Since(started))
			return
		case <-ticker.C:
			elapsed := time.Since(started).Milliseconds()
			for _, h := range targets {
				if !winapi.IsWindow(h) {
					log.Printf("stagebar: Shell-preview ETW SAMPLE t=%dms hwnd=%x DESTROYED", elapsed, h)
					continue
				}
				r := winapi.WindowRect(h)
				log.Printf("stagebar: Shell-preview ETW SAMPLE t=%dms hwnd=%x style_visible=%v is_visible=%v iconic=%v cloaked=%v on_monitor=%v rect=%v frame=%v",
					elapsed, h, winapi.Style(h)&0x10000000 != 0, winapi.IsWindowVisible(h),
					winapi.IsIconic(h), winapi.IsCloaked(h), winapi.OnAnyMonitor(r), r, winapi.FrameBounds(h))
			}
		}
	}
}

// markShellPreviewETW records wall-clock and elapsed timestamps in the app log.
// Click OPEN immediately before showing a taskbar preview and CLOSED as soon
// as it disappears; these markers align the manual observation with the ETL.
func (a *App) markShellPreviewETW(event string) {
	shellPreviewETWState.Lock()
	active, started, path := shellPreviewETWState.active, shellPreviewETWState.started, shellPreviewETWState.path
	shellPreviewETWState.Unlock()
	if !active {
		debugf("Shell-preview ETW marker ignored: no active capture event=%s", event)
		return
	}
	log.Printf("stagebar: Shell-preview ETW MARK event=%s wall=%s elapsed=%dms output=%q",
		event, time.Now().Format(time.RFC3339Nano), time.Since(started).Milliseconds(), path)
}

// stopShellPreviewETW stops WPR asynchronously so the tray/UI thread remains
// responsive. On failure the active state is retained so the user can retry.
func (a *App) stopShellPreviewETW() {
	shellPreviewETWState.Lock()
	if !shellPreviewETWState.active {
		shellPreviewETWState.Unlock()
		debugf("Shell-preview ETW: no active capture")
		return
	}
	if shellPreviewETWState.stopping {
		shellPreviewETWState.Unlock()
		debugf("Shell-preview ETW: stop already in progress")
		return
	}
	shellPreviewETWState.stopping = true
	path, stop := shellPreviewETWState.path, shellPreviewETWState.stop
	if stop != nil {
		close(stop)
		shellPreviewETWState.stop = nil
	}
	shellPreviewETWState.Unlock()

	go func() {
		wpr, err := exec.LookPath("wpr.exe")
		if err != nil {
			shellPreviewETWState.Lock()
			shellPreviewETWState.stopping = false
			shellPreviewETWState.Unlock()
			debugf("Shell-preview ETW: wpr.exe not found while stopping; capture may still be active output=%q", path)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, wpr, "-stop", path, "StageManager Shell-preview DWM and GPU comparison").CombinedOutput()
		if err != nil {
			shellPreviewETWState.Lock()
			shellPreviewETWState.stopping = false
			shellPreviewETWState.Unlock()
			if ctx.Err() != nil {
				debugf("Shell-preview ETW: WPR stop timed out: %v output=%q intended_output=%q; retry is available", ctx.Err(), strings.TrimSpace(string(out)), path)
			} else {
				debugf("Shell-preview ETW: WPR stop failed: %v output=%q intended_output=%q; retry is available", err, strings.TrimSpace(string(out)), path)
			}
			return
		}

		shellPreviewETWState.Lock()
		shellPreviewETWState.active = false
		shellPreviewETWState.stopping = false
		shellPreviewETWState.path = ""
		shellPreviewETWState.started = time.Time{}
		shellPreviewETWState.Unlock()
		debugf("Shell-preview ETW: stopped successfully; ETL=%q output=%q", path, strings.TrimSpace(string(out)))
	}()
}

