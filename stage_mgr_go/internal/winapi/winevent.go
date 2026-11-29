//go:build windows

package winapi

import (
	"sync"
	"syscall"
)

const (
	eventObjectLocationChange = 0x800B
	objIDWindow               = 0
	childIDSelf               = 0
	winEventOutOfContext      = 0
)

var (
	winEventUser32       = syscall.NewLazyDLL("user32.dll")
	procSetWinEventHook  = winEventUser32.NewProc("SetWinEventHook")
	procUnhookWinEvent   = winEventUser32.NewProc("UnhookWinEvent")
	taskbarHookMu        sync.RWMutex
	taskbarHookCallbacks = make(map[uintptr]func())
	taskbarWinEventProc  = syscall.NewCallback(func(hook, event, hwnd, objectID, childID, _, _ uintptr) uintptr {
		if event != eventObjectLocationChange || hwnd == 0 || objectID != objIDWindow || childID != childIDSelf {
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
