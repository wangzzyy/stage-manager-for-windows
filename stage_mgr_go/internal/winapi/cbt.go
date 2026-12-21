//go:build windows && amd64

package winapi

import (
	_ "embed"
	"fmt"
	"os"
	"sort"
	"sync"
	"syscall"
	"unsafe"
)

//go:embed cbt_hook.dll
var cbtHookDLL []byte

const whCBT = 5

// CBTHook manages one WH_CBT hook per target GUI thread. Windows executes
// its native callback in the target process when bitness matches, or on the
// installing thread for a cross-bitness target. The callback never calls Go;
// it only posts a private message to the Stage Manager message-only window.
type CBTHook struct {
	mu       sync.Mutex
	module   uintptr
	proc     uintptr
	set      uintptr
	clear    uintptr
	passNext uintptr
	consumeNative uintptr
	notify   HWND
	path     string
	hooks    map[uint32]uintptr
	targets  map[HWND]cbtTarget
	next     uintptr
	closed   bool
}
type cbtTarget struct { thread uint32; token uintptr }

var (
	cbtKernel32       = syscall.NewLazyDLL("kernel32.dll")
	cbtLoadLibraryW   = cbtKernel32.NewProc("LoadLibraryW")
	cbtGetProcAddress = cbtKernel32.NewProc("GetProcAddress")
	cbtFreeLibrary    = cbtKernel32.NewProc("FreeLibrary")
)

func callNative(address uintptr, args ...uintptr) (uintptr, error) {
	r, _, err := syscall.SyscallN(address, args...)
	if r == 0 {
		if err == syscall.Errno(0) { return 0, syscall.EINVAL }
		return 0, err
	}
	return r, nil
}
func exportAddress(module uintptr, name string) (uintptr, error) {
	p, err := syscall.BytePtrFromString(name)
	if err != nil { return 0, err }
	r, _, e := cbtGetProcAddress.Call(module, uintptr(unsafe.Pointer(p)))
	if r == 0 { return 0, fmt.Errorf("GetProcAddress(%s): %w", name, e) }
	return r, nil
}
func NewCBTHook(notify HWND) (*CBTHook, error) {
	if notify == 0 || !IsWindow(notify) { return nil, fmt.Errorf("invalid CBT notification window") }
	if err := AllowWindowMessage(notify, MessageCBTMinimize); err != nil { return nil, err }
	f, err := os.CreateTemp("", "stage-manager-cbt-*.dll")
	if err != nil { return nil, fmt.Errorf("create embedded CBT DLL: %w", err) }
	path := f.Name()
	if _, err = f.Write(cbtHookDLL); err != nil {
		f.Close(); os.Remove(path); return nil, fmt.Errorf("write embedded CBT DLL: %w", err)
	}
	if err = f.Close(); err != nil { os.Remove(path); return nil, fmt.Errorf("close embedded CBT DLL: %w", err) }
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil { os.Remove(path); return nil, err }
	module, _, loadErr := cbtLoadLibraryW.Call(uintptr(unsafe.Pointer(p)))
	if module == 0 { os.Remove(path); return nil, fmt.Errorf("LoadLibrary embedded CBT DLL: %w", loadErr) }
	h := &CBTHook{module:module, notify:notify, path:path, hooks:map[uint32]uintptr{}, targets:map[HWND]cbtTarget{}, next:1}
	for name, dst := range map[string]*uintptr{
		"CbtHookProc": &h.proc, "CbtSetTarget": &h.set, "CbtClearTarget": &h.clear, "CbtPassNext": &h.passNext, "CbtConsumeNativeMinimize": &h.consumeNative,
	} {
		*dst, err = exportAddress(module, name)
		if err != nil { h.Close(); return nil, err }
	}
	return h, nil
}
func ThreadID(hwnd HWND) uint32 {
	r, _, _ := procGetWindowThreadProcessId.Call(uintptr(hwnd), 0)
	return uint32(r)
}
func (h *CBTHook) setTarget(tid uint32, hwnd HWND, token uintptr) error {
	_, err := callNative(h.set, uintptr(tid), uintptr(hwnd), uintptr(h.notify), token)
	return err
}
func (h *CBTHook) clearTarget(tid uint32, hwnd HWND) error {
	_, err := callNative(h.clear, uintptr(tid), uintptr(hwnd))
	return err
}
func (h *CBTHook) hasThread(tid uint32) bool {
	for _, target := range h.targets { if target.thread == tid { return true } }
	return false
}
func (h *CBTHook) SyncTargets(handles []HWND) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed { return fmt.Errorf("CBT hook is closed") }
	desired := make(map[HWND]uint32, len(handles))
	for _, hwnd := range handles {
		if hwnd == 0 || !IsWindow(hwnd) { continue }
		if tid := ThreadID(hwnd); tid != 0 { desired[hwnd] = tid }
	}
	var failures []error
	for hwnd, old := range h.targets {
		if tid, ok := desired[hwnd]; ok && tid == old.thread { continue }
		if err := h.clearTarget(old.thread, hwnd); err != nil {
			failures = append(failures, fmt.Errorf("clear CBT target %x: %w", hwnd, err))
			continue
		}
		delete(h.targets, hwnd)
	}
	for tid, hook := range h.hooks {
		if h.hasThread(tid) { continue }
		r, _, err := procUnhookWindowsHookEx.Call(hook)
		if r == 0 { failures = append(failures, fmt.Errorf("UnhookWindowsHookEx for thread %d: %w", tid, err)) }
		delete(h.hooks, tid)
	}
	ordered := make([]HWND, 0, len(desired))
	for hwnd := range desired { ordered = append(ordered, hwnd) }
	sort.Slice(ordered, func(i,j int) bool { return ordered[i] < ordered[j] })
	failedThreads := map[uint32]bool{}
	for _, hwnd := range ordered {
		tid := desired[hwnd]
		if failedThreads[tid] { continue }
		if old, ok := h.targets[hwnd]; ok && old.thread == tid { continue }
		token := h.next; h.next++; if h.next == 0 { h.next = 1 }
		if err := h.setTarget(tid, hwnd, token); err != nil {
			failures = append(failures, fmt.Errorf("publish CBT target %x: %w", hwnd, err))
			failedThreads[tid] = true; continue
		}
		if _, ok := h.hooks[tid]; !ok {
			hook, _, err := procSetWindowsHookExW.Call(whCBT, h.proc, h.module, uintptr(tid))
			if hook == 0 {
				_ = h.clearTarget(tid, hwnd)
				failures = append(failures, fmt.Errorf("SetWindowsHookEx(WH_CBT) for thread %d: %w", tid, err))
				failedThreads[tid] = true; continue
			}
			h.hooks[tid] = hook
		}
		h.targets[hwnd] = cbtTarget{thread:tid, token:token}
	}
	if len(failures) != 0 { return fmt.Errorf("CBT target sync: %v", failures) }
	return nil
}
func (h *CBTHook) Valid(hwnd HWND, token uintptr) bool {
	h.mu.Lock(); defer h.mu.Unlock()
	target, ok := h.targets[hwnd]
	return !h.closed && ok && token != 0 && target.token == token
}
func (h *CBTHook) AllowNext(hwnd HWND) error {
	h.mu.Lock(); defer h.mu.Unlock()
	if h.closed { return fmt.Errorf("CBT hook is closed") }
	target, ok := h.targets[hwnd]
	if !ok { return nil }
	_, err := callNative(h.passNext, uintptr(hwnd))
	if err != nil { return fmt.Errorf("allow next minimize for %x (thread %d): %w", hwnd, target.thread, err) }
	return nil
}
func (h *CBTHook) Close() {
	h.mu.Lock(); defer h.mu.Unlock()
	if h.closed { return }
	h.closed = true
	for hwnd, target := range h.targets { _ = h.clearTarget(target.thread, hwnd) }
	for tid, hook := range h.hooks { procUnhookWindowsHookEx.Call(hook); delete(h.hooks, tid) }
	h.targets = nil
	if h.module != 0 { cbtFreeLibrary.Call(h.module); h.module = 0 }
	if h.path != "" { _ = os.Remove(h.path); h.path = "" }
}

// ConsumeNativeMinimize reports that this HWND's last minimize request was
// explicitly passed through because Shift was held in the CBT callback.
func (h *CBTHook) ConsumeNativeMinimize(hwnd HWND) bool {
    h.mu.Lock()
    defer h.mu.Unlock()
    if h.closed || h.consumeNative == 0 { return false }
    r, _, _ := syscall.SyscallN(h.consumeNative, uintptr(hwnd))
    return r != 0
}
