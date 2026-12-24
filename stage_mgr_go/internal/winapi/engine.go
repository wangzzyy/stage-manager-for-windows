//go:build windows

package winapi

import (
	"strings"
	"syscall"
	"unsafe"
)

var (
	psapi = syscall.NewLazyDLL("psapi.dll")
	procEnumProcessModulesEx = psapi.NewProc("EnumProcessModulesEx")
	procGetModuleBaseNameW = psapi.NewProc("GetModuleBaseNameW")
)

const (
	processQueryInformation = 0x0400
	processVMRead = 0x0010
	listModulesAll = 0x03
)

// KnownGameEngineModule reports whether a loaded module is a recognizable
// game-engine runtime. This is evidence only: applications other than games
// can embed these engines, and statically linked engines may not appear here.
func KnownGameEngineModule(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "unityplayer.dll",
		"unrealengine.dll", "ue4.dll", "ue5.dll",
		"crysystem.dll", "cryengine.dll",
		"godot.windows.editor.x86_64.dll", "godot.windows.opt.tools.64.dll",
		"godot.windows.template_release.x86_64.dll",
		"godot.windows.template_debug.x86_64.dll":
		return true
	}
	// Unreal's versioned game runtime modules use UE4/UE5 prefixes.
	return strings.HasPrefix(name, "ue4-") ||
		strings.HasPrefix(name, "ue5-") ||
		strings.HasPrefix(name, "unrealengine-")
}

// ProcessGameEngine reports whether pid has a loaded module matching a known
// game-engine runtime. Access-denied and unsupported cases return false; the
// caller must treat false as unknown/not-a-game and keep the sidebar visible.
// The caller should cache this result by process identity, not poll it per frame.
func ProcessGameEngine(pid uint32) bool {
	if pid == 0 {
		return false
	}
	h, _, _ := procOpenProcess.Call(processQueryInformation|processVMRead, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer procCloseHandle.Call(h)

	mods := make([]uintptr, 256)
	var needed uint32
	r, _, _ := procEnumProcessModulesEx.Call(
		h,
		uintptr(unsafe.Pointer(&mods[0])),
		uintptr(len(mods))*unsafe.Sizeof(mods[0]),
		uintptr(unsafe.Pointer(&needed)),
		listModulesAll,
	)
	if r == 0 || needed == 0 {
		return false
	}
	count := int(needed / uint32(unsafe.Sizeof(mods[0])))
	if count > len(mods) {
		mods = make([]uintptr, count)
		r, _, _ = procEnumProcessModulesEx.Call(
			h,
			uintptr(unsafe.Pointer(&mods[0])),
			uintptr(len(mods))*unsafe.Sizeof(mods[0]),
			uintptr(unsafe.Pointer(&needed)),
			listModulesAll,
		)
		if r == 0 {
			return false
		}
		count = min(int(needed/uint32(unsafe.Sizeof(mods[0]))), len(mods))
	}
	for _, mod := range mods[:count] {
		var name [260]uint16
		n, _, _ := procGetModuleBaseNameW.Call(
			h, mod, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)),
		)
		if n == 0 {
			continue
		}
		if KnownGameEngineModule(syscall.UTF16ToString(name[:n])) {
			return true
		}
	}
	return false
}

// FullscreenMonitor reports the monitor when a top-level window covers its
// complete physical bounds (not just the work area). Use DWM's visible frame
// bounds so the invisible resize borders returned by GetWindowRect do not
// make a borderless-fullscreen window appear larger than its monitor.
// A two-pixel tolerance accounts for frame-bound rounding. It does not
// distinguish games from video.
func FullscreenMonitor(h HWND) (Monitor, bool) {
	if h == 0 || !IsWindow(h) || IsIconic(h) || !IsWindowVisible(h) {
		return Monitor{}, false
	}
	r := FrameBounds(h)
	if r.Empty() {
		return Monitor{}, false
	}
	m := MonitorInfo(MonitorFromWindow(h))
	const tolerance = int32(2)
	if r.Left > m.Monitor.Left+tolerance ||
		r.Top > m.Monitor.Top+tolerance ||
		r.Right < m.Monitor.Right-tolerance ||
		r.Bottom < m.Monitor.Bottom-tolerance {
		return Monitor{}, false
	}
	// Reject oversized windows spanning multiple monitors: this predicate is
	// intended to identify one fullscreen window on one display.
	if r.Left < m.Monitor.Left-tolerance ||
		r.Top < m.Monitor.Top-tolerance ||
		r.Right > m.Monitor.Right+tolerance ||
		r.Bottom > m.Monitor.Bottom+tolerance {
		return Monitor{}, false
	}
	return m, true
}
