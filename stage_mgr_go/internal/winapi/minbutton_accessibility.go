//go:build windows

package winapi

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	coinitMultithreaded = 0
	vtI4 = 3
	roleSystemPushButton = 0x2B
)

type oleVariant struct {
	VT uint16
	Reserved1 uint16
	Reserved2 uint16
	Reserved3 uint16
	Value uintptr
}

type accessibleInterface struct {
	Vtbl *[28]uintptr
}

type captionProbeRequest struct {
	hwnd HWND
	point Point
	draw func(Rect)
}

var (
	oleacc = syscall.NewLazyDLL("oleacc.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")
	ole32 = syscall.NewLazyDLL("ole32.dll")
	procAccessibleObjectFromPoint = oleacc.NewProc("AccessibleObjectFromPoint")
	procSysStringLen = oleaut32.NewProc("SysStringLen")
	procSysFreeString = oleaut32.NewProc("SysFreeString")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")
	captionProbeOnce sync.Once
	captionProbeQueue chan captionProbeRequest
)

// startMinButtonAccessibilityProbe runs MSAA calls away from the low-level
// mouse-hook callback. AccessibleObjectFromPoint can synchronously contact
// another process, so it must never be called on the hook thread.
func startMinButtonAccessibilityProbe() {
	captionProbeOnce.Do(func() {
		captionProbeQueue = make(chan captionProbeRequest, 1)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
			if int32(hr) < 0 {
				log.Printf("stagebar: caption accessibility COM init failed hr=%#x", hr)
				return
			}
			defer procCoUninitialize.Call()
			for req := range captionProbeQueue {
				name, role, bounds, ok := accessibleAtPoint(req.point)
				if !ok || req.hwnd == 0 {
					continue
				}
				log.Printf("stagebar: caption accessibility hwnd=%x point=%v name=%q role=%#x bounds=%v", req.hwnd, req.point, name, role, bounds)
				lower := strings.ToLower(name)
				if role == roleSystemPushButton &&
					(strings.Contains(lower, "minimiz") || strings.Contains(name, "最小化")) &&
					!bounds.Empty() && req.draw != nil {
					req.draw(bounds)
				}
			}
		}()
	})
}

func queueMinButtonAccessibilityProbe(point Point, want func(HWND) bool, draw func(Rect)) {
	r, _, _ := procWindowFromPoint.Call(uintptr(uint32(point.X)) | uintptr(uint32(point.Y))<<32)
	if r == 0 {
		return
	}
	root := Root(HWND(r))
	if root == 0 || ClassName(root) != "Chrome_WidgetWin_1" || !want(root) {
		return
	}
	window := WindowRect(root)
	band := int32(minBand * DpiForWindow(root) / 96)
	if point.Y < window.Top || point.Y >= window.Top+band ||
		point.X < window.Left+window.W()/2 || point.X >= window.Right {
		return
	}
	startMinButtonAccessibilityProbe()
	req := captionProbeRequest{hwnd: root, point: point, draw: draw}
	select {
	case captionProbeQueue <- req:
	default:
	}
}

// accessibleAtPoint asks MSAA for the accessible object under a physical
// screen point and returns its name, role, and exact screen bounds.
func accessibleAtPoint(point Point) (string, uint32, Rect, bool) {
	var object uintptr
	child := oleVariant{}
	// POINT is an 8-byte value on Windows; pass its two LONG coordinates packed
	// into the single register-sized argument used by the Win32 ABI.
	screenPoint := uintptr(uint32(point.X)) | uintptr(uint32(point.Y))<<32
	hr, _, _ := procAccessibleObjectFromPoint.Call(
		screenPoint,
		uintptr(unsafe.Pointer(&object)),
		uintptr(unsafe.Pointer(&child)),
	)
	if int32(hr) < 0 || object == 0 || child.VT != vtI4 {
		return "", 0, Rect{}, false
	}
	defer func() {
		v := (*accessibleInterface)(unsafe.Pointer(object)).Vtbl
		syscall.SyscallN(v[2], object) // IUnknown::Release
	}()

	v := (*accessibleInterface)(unsafe.Pointer(object)).Vtbl
	var nameBSTR uintptr
	nameHR, _, _ := syscall.SyscallN(
		v[10], object, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&nameBSTR)),
	)
	if int32(nameHR) < 0 {
		return "", 0, Rect{}, false
	}
	var name string
	if nameBSTR != 0 {
		n, _, _ := procSysStringLen.Call(nameBSTR)
		if n > 0 {
			name = syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(nameBSTR)), int(n)+1))
		}
		procSysFreeString.Call(nameBSTR)
	}
	var role oleVariant
	roleHR, _, _ := syscall.SyscallN(
		v[13], object, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&role)),
	)
	if int32(roleHR) < 0 || role.VT != vtI4 {
		return name, 0, Rect{}, false
	}
	var bounds Rect
	locHR, _, _ := syscall.SyscallN(
		v[22], object,
		uintptr(unsafe.Pointer(&bounds.Left)),
		uintptr(unsafe.Pointer(&bounds.Top)),
		uintptr(unsafe.Pointer(&bounds.Right)),
		uintptr(unsafe.Pointer(&bounds.Bottom)),
		uintptr(unsafe.Pointer(&child)),
	)
	if int32(locHR) < 0 || bounds.Empty() {
		return name, uint32(role.Value), Rect{}, false
	}
	// accLocation returns width and height, not right and bottom.
	bounds.Right += bounds.Left
	bounds.Bottom += bounds.Top
	return name, uint32(role.Value), bounds, true
}
