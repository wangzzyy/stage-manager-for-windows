//go:build windows

package winapi

import (
	"sync"
	"syscall"
	"strings"
	"strconv"
	"unsafe"
)

// HMONITOR identifies a display.
type HMONITOR uintptr

// Monitor describes a display in physical pixels.
type Monitor struct {
	Handle  HMONITOR
	Device  string // \\.\DISPLAY1, stable while the display stays connected
	Monitor Rect
	Work    Rect
	DPI     uint32
	Primary bool
}

// Scale is the display's scale factor, 1 at 96 DPI.
func (m Monitor) Scale() float64 { return float64(m.DPI) / 96 }

type monitorInfoEx struct {
	Size    uint32
	Monitor Rect
	Work    Rect
	Flags   uint32
	Device  [32]uint16
}

const (
	monitorDefaultToNearest = 2
	monitorInfoPrimary      = 1
)

func monitorInfo(h HMONITOR) monitorInfoEx {
	mi := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
	procGetMonitorInfoW.Call(uintptr(h), uintptr(unsafe.Pointer(&mi)))
	return mi
}

func monitorDPI(h HMONITOR) uint32 {
	var x, y uint32
	if hr, _, _ := procGetDpiForMonitor.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); hr != 0 || x == 0 {
		return 96
	}
	return x
}

// MonitorInfo describes one display.
func MonitorInfo(h HMONITOR) Monitor {
	mi := monitorInfo(h)
	return Monitor{
		Handle:  h,
		Device:  syscall.UTF16ToString(mi.Device[:]),
		Monitor: mi.Monitor,
		Work:    mi.Work,
		DPI:     monitorDPI(h),
		Primary: mi.Flags&monitorInfoPrimary != 0,
	}
}

var monMu sync.Mutex
var procEnumDisplayDevices = syscall.NewLazyDLL("user32.dll").NewProc("EnumDisplayDevicesW")
var monList []HMONITOR
var monCallback = syscall.NewCallback(func(h, _, _, _ uintptr) uintptr {
	monList = append(monList, HMONITOR(h))
	return 1
})

// Monitors lists the connected displays, the primary one first.
func Monitors() []Monitor {
	all := AllMonitors()
	out := make([]Monitor, 0, len(all))
	for _, m := range all { if !isParsecVDD(m.Device) { out = append(out, m) } }
	return out
}

// AllMonitors includes auxiliary virtual monitors managed by Stage Manager.
func AllMonitors() []Monitor {
	monMu.Lock()
	monList = nil
	procEnumDisplayMonitors.Call(0, 0, monCallback, 0)
	handles := monList
	monList = nil
	monMu.Unlock()
	out := make([]Monitor, 0, len(handles))
	for _, h := range handles {
		m := MonitorInfo(h)
		if m.Primary {
			out = append([]Monitor{m}, out...)
		} else {
			out = append(out, m)
		}
	}
	return out
}


type displayDevice struct {
	Size uint32
	DeviceName [32]uint16
	DeviceString [128]uint16
	StateFlags uint32
	DeviceID [128]uint16
	DeviceKey [128]uint16
}

// isParsecVDD identifies the adapter by its hardware ID, not by a display
// number, which Windows may change when monitors are re-enumerated.
func isParsecVDD(name string) bool {
	for i:=uint32(0); ; i++ {
		d := displayDevice{Size:uint32(unsafe.Sizeof(displayDevice{}))}
		ok, _, _ := procEnumDisplayDevices.Call(0, uintptr(i), uintptr(unsafe.Pointer(&d)), 0)
		if ok == 0 { return false }
		if !strings.EqualFold(syscall.UTF16ToString(d.DeviceName[:]), name) { continue }
		id := strings.ToUpper(syscall.UTF16ToString(d.DeviceID[:]))
		desc := strings.ToUpper(syscall.UTF16ToString(d.DeviceString[:]))
		if strings.Contains(id, "ROOT\\PARSEC\\VDA") || strings.Contains(desc, "PARSEC VIRTUAL DISPLAY ADAPTER") {
			return true
		}
		// Some Windows builds expose the adapter ID only on its child monitor.
		child := displayDevice{Size:uint32(unsafe.Sizeof(displayDevice{}))}
		ok, _, _ = procEnumDisplayDevices.Call(uintptr(unsafe.Pointer(&d.DeviceName[0])), 0, uintptr(unsafe.Pointer(&child)), 0)
		if ok != 0 {
			monitorID := strings.ToUpper(syscall.UTF16ToString(child.DeviceID[:]))
			monitorName := strings.ToUpper(syscall.UTF16ToString(child.DeviceString[:]))
			return strings.Contains(monitorID, "PSCCDD0") || strings.Contains(monitorName, "PARSECVDA")
		}
		return false
	}
}

// ParsecMonitors returns every active Parsec VDD monitor. Display device
// names are intentionally treated as transient: callers must not persist
// them as identities across display re-enumeration.
func ParsecMonitors() []Monitor {
	var out []Monitor
	for _, m := range AllMonitors() {
		if isParsecVDD(m.Device) {
			out = append(out, m)
		}
	}
	return out
}

// ParsecMonitorForIndex resolves a driver index through the monitor's
// Windows device-instance UID (UID = 0x100 + Parsec driver index). Unlike
// DISPLAYn, this identity survives display-number reordering.
func ParsecMonitorForIndex(index int) (Monitor, bool) {
	for _, m := range ParsecMonitors() {
		if got, ok := parsecMonitorIndex(m.Device); ok && got == index {
			return m, true
		}
	}
	return Monitor{}, false
}

func parsecMonitorIndex(name string) (int, bool) {
	for i := uint32(0); ; i++ {
		adapter := displayDevice{Size:uint32(unsafe.Sizeof(displayDevice{}))}
		ok, _, _ := procEnumDisplayDevices.Call(0, uintptr(i), uintptr(unsafe.Pointer(&adapter)), 0)
		if ok == 0 { return 0, false }
		if !strings.EqualFold(syscall.UTF16ToString(adapter.DeviceName[:]), name) { continue }
		child := displayDevice{Size:uint32(unsafe.Sizeof(displayDevice{}))}
		ok, _, _ = procEnumDisplayDevices.Call(uintptr(unsafe.Pointer(&adapter.DeviceName[0])), 0, uintptr(unsafe.Pointer(&child)), 1)
		if ok == 0 { return 0, false }
		id := strings.ToUpper(syscall.UTF16ToString(child.DeviceID[:]))
		if !strings.Contains(id, "UID") {
			id = strings.ToUpper(syscall.UTF16ToString(child.DeviceKey[:]))
		}
		pos := strings.Index(id, "UID")
		if pos < 0 { return 0, false }
		value := strings.TrimLeft(id[pos+3:], "_-")
		end := 0
		for end < len(value) && ((value[end] >= '0' && value[end] <= '9') || (value[end] >= 'A' && value[end] <= 'F') || value[end] == 'X') { end++ }
		if end == 0 { return 0, false }
		raw := value[:end]
		base := 10
		if strings.HasPrefix(raw, "0X") { base = 0 } else if strings.ContainsAny(raw, "ABCDEF") { base = 16 }
		uid, err := strconv.ParseUint(raw, base, 32)
		// Some monitor instance IDs format the UID as hexadecimal without
		// a 0x prefix; retry that form when decimal is outside the VDD range.
		if (err != nil || uid < 0x100 || uid >= 0x110) && base == 10 {
			uid, err = strconv.ParseUint(raw, 16, 32)
		}
		if err != nil || uid < 0x100 || uid >= 0x110 { return 0, false }
		return int(uid - 0x100), true
	}
}

// ParsecMonitor preserves the original single-monitor API. When several
// Parsec displays are active it returns the first one; pool-aware callers
// should use ParsecMonitors instead.
func ParsecMonitor() (Monitor, bool) {
	mons := ParsecMonitors()
	if len(mons) == 0 {
		return Monitor{}, false
	}
	return mons[0], true
}

// OnParsecMonitor reports whether a rectangle intersects any Parsec VDD
// monitor, including displays created by the configuration-specific pool.
func OnParsecMonitor(r Rect) bool {
	for _, m := range ParsecMonitors() {
		if m.Monitor.Intersects(r) {
			return true
		}
	}
	return false
}

func MonitorFromRect(r Rect) HMONITOR {
	h, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNearest)
	return HMONITOR(h)
}

func MonitorFromPoint(p Point) HMONITOR {
	h, _, _ := procMonitorFromPoint.Call(uintptr(*(*uint64)(unsafe.Pointer(&p))), monitorDefaultToNearest)
	return HMONITOR(h)
}

func MonitorFromWindow(w HWND) HMONITOR {
	h, _, _ := procMonitorFromWindow.Call(uintptr(w), monitorDefaultToNearest)
	return HMONITOR(h)
}

// BottomTaskbarTop returns the top edge of the taskbar attached to m,
// in physical screen pixels. The work area normally ends there, but the
// shell's reported work area can lag taskbar placement/size changes.
func BottomTaskbarTop(m Monitor) (int32, bool) {
	var top int32
	found := false
	EnumWindows(func(h HWND) bool {
		class := ClassName(h)
		if class != "Shell_TrayWnd" && class != "Shell_SecondaryTrayWnd" {
			return true
		}
		r := WindowRect(h)
		if r.Empty() || !r.Intersects(m.Monitor) || r.Bottom < m.Monitor.Bottom-2 {
			return true
		}
		if !found || r.Top < top {
			top, found = r.Top, true
		}
		return true
	})
	return top, found
}

// Cursor returns the pointer's position in physical screen pixels.
func Cursor() Point {
	var p Point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}

// VirtualScreen returns the rectangle around every display.
func VirtualScreen() Rect {
	const smX, smY, smW, smH = 76, 77, 78, 79
	m := func(i uintptr) int32 { r, _, _ := procGetSystemMetrics.Call(i); return int32(r) }
	x, y := m(smX), m(smY)
	return Rect{x, y, x + m(smW), y + m(smH)}
}

// OnAnyMonitor reports whether a rectangle overlaps a display.
func OnAnyMonitor(r Rect) bool {
	for _, m := range Monitors() {
		if m.Monitor.Intersects(r) {
			return true
		}
	}
	return false
}

// MostlyOffscreen reports whether the displays show less than half of a
// rectangle.
func MostlyOffscreen(r Rect) bool {
	var areas []Rect
	for _, m := range Monitors() {
		areas = append(areas, m.Monitor)
	}
	return mostlyOutside(r, areas)
}

// mostlyOutside reports whether areas that do not overlap one another
// cover less than half of r.
func mostlyOutside(r Rect, areas []Rect) bool {
	total := int64(r.W()) * int64(r.H())
	if total <= 0 {
		return false
	}
	var shown int64
	for _, a := range areas {
		w := int64(min(r.Right, a.Right) - max(r.Left, a.Left))
		h := int64(min(r.Bottom, a.Bottom) - max(r.Top, a.Top))
		if w > 0 && h > 0 {
			shown += w * h
		}
	}
	return 2*shown < total
}

// FitOnScreen moves a rectangle as little as it takes into the work area
// of its nearest display.
func FitOnScreen(r Rect) Rect {
	return fitInto(r, MonitorInfo(MonitorFromRect(r)).Work)
}

// FitInto moves a rectangle as little as it takes into the work area of
// display m.
func FitInto(r Rect, m HMONITOR) Rect {
	return fitInto(r, MonitorInfo(m).Work)
}

// fitInto moves r as little as it takes into area. One larger than area
// keeps its top left corner there, where its title bar is.
func fitInto(r, area Rect) Rect {
	x := max(min(r.Left, area.Right-r.W()), area.Left)
	y := max(min(r.Top, area.Bottom-r.H()), area.Top)
	return r.Offset(x-r.Left, y-r.Top)
}
