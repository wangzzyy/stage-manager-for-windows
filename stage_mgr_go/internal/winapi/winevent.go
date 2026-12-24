//go:build windows

package winapi

import (
	"sync"
	"syscall"
)

const (
	eventSystemMoveSizeStart = 0x000A
	eventSystemMoveSizeEnd   = 0x000B
	eventObjectLocationChange = 0x800B
)

// EventSystemMoveSizeStart and EventSystemMoveSizeEnd bracket the native
// Windows move/size modal loop. They let observers distinguish a transient
// restored rectangle during title-bar dragging from the final window state.
const (
	EventSystemMoveSizeStart = eventSystemMoveSizeStart
	EventSystemMoveSizeEnd   = eventSystemMoveSizeEnd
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


// Game-window events used to update fullscreen classification without a timer.
// WinEvent callbacks are delivered on the thread that installed the hooks.
var (
	gameEventMu sync.RWMutex
	gameEventCallbacks = make(map[uintptr]func(uint32, HWND))
	gameEventProc = syscall.NewCallback(func(hook, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if hwnd == 0 || int32(objectID) != objIDWindow || int32(childID) != 0 {
			return 0
		}
		ev, window := uint32(event), HWND(hwnd)
		// Foreground changes always matter. Move/size loop boundaries must
		// also be delivered on END even if focus changed during the loop.
		// Other geometry/visibility/state events matter only for foreground.
		moveSizeEvent := ev == EventSystemMoveSizeStart || ev == EventSystemMoveSizeEnd
		if ev != EventSystemForeground && !moveSizeEvent && window != Foreground() {
			return 0
		}
		gameEventMu.RLock()
		fn := gameEventCallbacks[hook]
		gameEventMu.RUnlock()
		if fn != nil {
			fn(ev, window)
		}
		return 0
	})
)

// HookGameWindowEvents subscribes to foreground, fullscreen geometry,
// visibility, and minimize/restore changes, including foreground changes to
// this process. Own-process foreground events are essential: Stage Manager's
// settings and Win+Tab overview must clear a game's suppression state. The
// callback runs on the installing thread; callers should defer UI work with
// their main-loop post.
func HookGameWindowEvents(fn func(uint32, HWND)) func() {
	if fn == nil {
		return func() {}
	}
	ranges := [][2]uint32{
		{EventSystemForeground, EventSystemForeground},
		{EventSystemMoveSizeStart, EventSystemMoveSizeEnd},
		{EventSystemMinimizeStart, EventSystemMinimizeEnd},
		{EventObjectShow, EventObjectHide},
		{EventObjectStateChange, EventObjectStateChange},
		{EventObjectLocationChange, EventObjectLocationChange},
	}
	var hooks []uintptr
	for _, r := range ranges {
		h, _, _ := procSetWinEventHook.Call(uintptr(r[0]), uintptr(r[1]), 0, gameEventProc, 0, 0, winEventOutOfContext)
		if h != 0 {
			gameEventMu.Lock()
			gameEventCallbacks[h] = fn
			gameEventMu.Unlock()
			hooks = append(hooks, h)
		}
	}
	return func() {
		for _, h := range hooks {
			gameEventMu.Lock()
			delete(gameEventCallbacks, h)
			gameEventMu.Unlock()
			procUnhookWinEvent.Call(h)
		}
	}
}
