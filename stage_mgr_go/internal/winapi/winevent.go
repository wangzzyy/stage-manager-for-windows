//go:build windows

package winapi

import (
	"sync"
	"syscall"
)

const (
	eventObjectLocationChange = 0x800B
)

var (
	taskbarHookMu        sync.RWMutex
	taskbarHookCallbacks = make(map[uintptr]func())
	taskbarWinEventProc  = syscall.NewCallback(func(hook, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if event != eventObjectLocationChange || hwnd == 0 || int32(objectID) != objIDWindow || int32(childID) != 0 {
			return 0
		}
		class := ClassName(HWND(hwnd))
		if class != "Shell_TrayWnd" && class != "Shell_SecondaryTrayWnd" {
			return 0
		}
		taskbarHookMu.RLock()
		fn := taskbarHookCallbacks[hook]
		taskbarHookMu.RUnlock()
		if fn != nil {
			fn()
		}
		return 0
	})
)

// HookTaskbarLocationChanges calls fn when Windows reports a location or
// size change for a primary or secondary taskbar. The hook is out-of-context:
// Windows delivers callbacks on the thread that installed it, which must
// continue pumping messages. The returned function unregisters the hook.
func HookTaskbarLocationChanges(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	hook, _, _ := procSetWinEventHook.Call(
		eventObjectLocationChange,
		eventObjectLocationChange,
		0,
		taskbarWinEventProc,
		0,
		0,
		winEventOutOfContext,
	)
	if hook == 0 {
		return func() {}
	}
	taskbarHookMu.Lock()
	taskbarHookCallbacks[hook] = fn
	taskbarHookMu.Unlock()
	return func() {
		taskbarHookMu.Lock()
		delete(taskbarHookCallbacks, hook)
		taskbarHookMu.Unlock()
		procUnhookWinEvent.Call(hook)
	}
}

// Game-window detection keeps only the lightweight foreground notification
// registered. Geometry/state notifications are subscribed to only for the
// process that currently owns the foreground window.
var (
	gameEventMu        sync.RWMutex
	gameEventCallbacks = make(map[uint64]func(uint32, HWND))
	gameEventNextID    uint64
	gameForegroundHook uintptr
	gameWindowHooks    []uintptr
	gameWindowPID      uint32
	gameWindowGeneration uint64

	gameForegroundProc = syscall.NewCallback(func(_, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if event != uintptr(EventSystemForeground) || hwnd == 0 ||
			int32(objectID) != objIDWindow || int32(childID) != 0 {
			return 0
		}
		window := HWND(hwnd)
		pid, _ := ProcessID(window)
		refreshGameWindowHooks()
		dispatchGameWindowEvent(EventSystemForeground, window)
		return 0
	})

	gameWindowProc = syscall.NewCallback(func(_, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if hwnd == 0 || int32(objectID) != objIDWindow || int32(childID) != 0 {
			return 0
		}
		window := HWND(hwnd)
		// The process-scoped hook may report other top-level windows belonging
		// to the foreground process. Only the actual foreground HWND matters.
		if window != Foreground() {
			return 0
		}
		dispatchGameWindowEvent(uint32(event), window)
		return 0
	})
)

func dispatchGameWindowEvent(event uint32, window HWND) {
	gameEventMu.RLock()
	callbacks := make([]func(uint32, HWND), 0, len(gameEventCallbacks))
	for _, fn := range gameEventCallbacks {
		callbacks = append(callbacks, fn)
	}
	gameEventMu.RUnlock()
	for _, fn := range callbacks {
		fn(event, window)
	}
}

// refreshGameWindowHooks replaces the geometry/state subscription whenever
// the foreground process changes. It never observes unrelated processes.
func refreshGameWindowHooks() {
	// Resolve the foreground PID here rather than trusting the HWND from a
	// possibly delayed notification. A stale callback can therefore never
	// reinstall hooks for a process that is no longer foreground.
	pid, _ := ProcessID(Foreground())

	gameEventMu.Lock()
	if len(gameEventCallbacks) == 0 ||
		(pid == gameWindowPID && (pid == 0 || len(gameWindowHooks) != 0)) {
		gameEventMu.Unlock()
		return
	}

	// Invalidate any older in-flight registration. Win32 hook operations are
	// deliberately performed outside the mutex so callbacks/unregistration
	// cannot deadlock against the subscription manager.
	gameWindowGeneration++
	generation := gameWindowGeneration
	oldHooks := gameWindowHooks
	gameWindowHooks = nil
	gameWindowPID = 0
	gameEventMu.Unlock()

	for _, hook := range oldHooks {
		procUnhookWinEvent.Call(hook)
	}

	var newHooks []uintptr
	if pid != 0 {
		ranges := [][2]uint32{
			{EventSystemMinimizeStart, EventSystemMinimizeEnd},
			{EventObjectShow, EventObjectHide},
			{EventObjectStateChange, EventObjectStateChange},
			{EventObjectLocationChange, EventObjectLocationChange},
		}
		for _, r := range ranges {
			hook, _, _ := procSetWinEventHook.Call(
				uintptr(r[0]), uintptr(r[1]), 0, gameWindowProc,
				uintptr(pid), 0, winEventOutOfContext,
			)
			if hook != 0 {
				newHooks = append(newHooks, hook)
			}
		}
	}

	// Do not publish hooks if the foreground process changed while Win32 was
	// registering them. The corresponding foreground notification will retry
	// for the new process.
	currentPID, _ := ProcessID(Foreground())
	gameEventMu.Lock()
	if generation != gameWindowGeneration || len(gameEventCallbacks) == 0 || currentPID != pid {
		gameEventMu.Unlock()
		for _, hook := range newHooks {
			procUnhookWinEvent.Call(hook)
		}
		return
	}

	// If all registrations failed, leave PID unset so a later notification
	// can retry instead of treating a failed subscription as active.
	if len(newHooks) != 0 {
		gameWindowHooks = newHooks
		gameWindowPID = pid
	}
	gameEventMu.Unlock()
}

// HookGameWindowEvents subscribes to foreground changes. Detailed window
// notifications are attached only to the foreground process and detached as
// soon as another process becomes foreground. All strips share this manager.
func HookGameWindowEvents(fn func(uint32, HWND)) func() {
	if fn == nil {
		return func() {}
	}

	gameEventMu.Lock()
	if len(gameEventCallbacks) == 0 {
		hook, _, _ := procSetWinEventHook.Call(
			uintptr(EventSystemForeground), uintptr(EventSystemForeground),
			0, gameForegroundProc, 0, 0, winEventOutOfContext,
		)
		if hook == 0 {
			gameEventMu.Unlock()
			return func() {}
		}
		gameForegroundHook = hook
	}
	gameEventNextID++
	id := gameEventNextID
	gameEventCallbacks[id] = fn
	gameEventMu.Unlock()

	// Classify the already-foreground window without waiting for another
	// foreground transition.
	pid, _ := ProcessID(Foreground())
	refreshGameWindowHooks()

	return func() {
		gameEventMu.Lock()
		delete(gameEventCallbacks, id)
		if len(gameEventCallbacks) != 0 {
			gameEventMu.Unlock()
			return
		}
		gameWindowGeneration++
		foregroundHook := gameForegroundHook
		windowHooks := gameWindowHooks
		gameForegroundHook = 0
		gameWindowHooks = nil
		gameWindowPID = 0
		gameEventMu.Unlock()

		if foregroundHook != 0 {
			procUnhookWinEvent.Call(foregroundHook)
		}
		for _, hook := range windowHooks {
			procUnhookWinEvent.Call(hook)
		}
	}
}
