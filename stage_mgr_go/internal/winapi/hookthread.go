//go:build windows

package winapi

import (
	"runtime"
	"sync"
	"unsafe"
)

// runHook installs a low-level hook on its own message-loop thread. arm
// publishes callback state before installation; disarm is safe to call twice.
func runHook(id, cb uintptr, arm, disarm func()) (unhook func(), err error) {
	type started struct {
		tid uint32
		err error
	}
	ready := make(chan started)
	stopped := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(stopped)
		var m threadMsg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmNoRemove)
		mod, _, _ := procGetModuleHandleW.Call(0)
		arm()
		h, _, e := procSetWindowsHookExW.Call(id, cb, mod, 0)
		if h == 0 {
			disarm()
			ready <- started{err: e}
			return
		}
		ready <- started{tid: CurrentThreadID()}
		for {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				break
			}
		}
		procUnhookWindowsHookEx.Call(h)
		disarm()
	}()
	s := <-ready
	if s.err != nil {
		return nil, s.err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			disarm()
			procPostThreadMessageW.Call(uintptr(s.tid), wmQuit, 0, 0)
			<-stopped
		})
	}, nil
}
