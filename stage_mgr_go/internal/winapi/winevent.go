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


// Game-window events use one process-wide set of WinEvent hooks. Each strip
// subscribes to the shared dispatcher, avoiding one full set of global hooks
// per display.
var (
	gameEventMu        sync.RWMutex
	gameEventCallbacks = make(map[uint64]func(uint32, HWND))
	gameEventNextID    uint64
	gameEventHooks     []uintptr
	gameEventProc      = syscall.NewCallback(func(hook, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if hwnd == 0 || int32(objectID) != objIDWindow || int32(childID) != 0 {
			return 0
		}
		ev, window := uint32(event), HWND(hwnd)
		// Foreground changes always matter. Geometry/visibility/state events
		// matter only for the current foreground window.
		if ev != EventSystemForeground && window != Foreground() {
			return 0
		}
		gameEventMu.RLock()
		callbacks := make([]func(uint32, HWND), 0, len(gameEventCallbacks))
		for _, fn := range gameEventCallbacks {
			callbacks = append(callbacks, fn)
		}
		gameEventMu.RUnlock()
		for _, fn := range callbacks {
			fn(ev, window)
		}
		return 0
	})
)

// HookGameWindowEvents subscribes to foreground, fullscreen geometry,
// visibility, and minimize/restore changes, including foreground changes to
// this process. All subscribers share one set of native hooks. The callback
// runs on the installing thread; callers should defer UI work with their
// main-loop post.
func HookGameWindowEvents(fn func(uint32, HWND)) func() {
	if fn == nil {
		return func() {}
	}

	gameEventMu.Lock()
	if len(gameEventCallbacks) == 0 {
		ranges := [][2]uint32{
			{EventSystemForeground, EventSystemForeground},
			{EventSystemMinimizeStart, EventSystemMinimizeEnd},
			{EventObjectShow, EventObjectHide},
			{EventObjectStateChange, EventObjectStateChange},
			{EventObjectLocationChange, EventObjectLocationChange},
		}
		var hooks []uintptr
		for _, r := range ranges {
			h, _, _ := procSetWinEventHook.Call(uintptr(r[0]), uintptr(r[1]), 0, gameEventProc, 0, 0, winEventOutOfContext)
			if h != 0 {
				hooks = append(hooks, h)
			}
		}
		if len(hooks) == 0 {
			gameEventMu.Unlock()
			return func() {}
		}
		gameEventHooks = hooks
	}

	gameEventNextID++
	id := gameEventNextID
	gameEventCallbacks[id] = fn
	gameEventMu.Unlock()

	return func() {
		gameEventMu.Lock()
		delete(gameEventCallbacks, id)
		if len(gameEventCallbacks) != 0 {
			gameEventMu.Unlock()
			return
		}
		hooks := gameEventHooks
		gameEventHooks = nil
		gameEventMu.Unlock()

		for _, h := range hooks {
			procUnhookWinEvent.Call(h)
		}
	}
}
