//go:build windows

package winapi

import (
	"sync"
	"syscall"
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
var monList []HMONITOR
var monCallback = syscall.NewCallback(func(h, _, _, _ uintptr) uintptr {
	monList = append(monList, HMONITOR(h))
	return 1
})

// Monitors lists the connected displays, the primary one first.
func Monitors() []Monitor {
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

// TaskbarEdge is the edge of a monitor occupied by its taskbar.
type TaskbarEdge uint8

const (
	TaskbarEdgeUnknown TaskbarEdge = iota
	TaskbarEdgeTop
	TaskbarEdgeBottom
	TaskbarEdgeLeft
	TaskbarEdgeRight
)

// taskbarEdgeForRect recognizes a taskbar rectangle attached to one of the
// monitor's edges. The rectangle may extend beyond the monitor when Windows
// temporarily slides an auto-hidden taskbar out of view.
func taskbarEdgeForRect(r, m Rect) TaskbarEdge {
	if r.Empty() {
		return TaskbarEdgeUnknown
	}
	limit := int32(2)
	if r.Top <= m.Top+limit && r.Bottom >= m.Top-limit && r.H() <= m.H()/3 {
		return TaskbarEdgeTop
	}
	if r.Bottom >= m.Bottom-limit && r.Top <= m.Bottom+limit && r.H() <= m.H()/3 {
		return TaskbarEdgeBottom
	}
	if r.Left <= m.Left+limit && r.Right >= m.Left-limit && r.W() <= m.W()/3 {
		return TaskbarEdgeLeft
	}
	if r.Right >= m.Right-limit && r.Left <= m.Right+limit && r.W() <= m.W()/3 {
		return TaskbarEdgeRight
	}
	return TaskbarEdgeUnknown
}

// taskbarThickness returns the thickness perpendicular to the taskbar edge.
func taskbarThickness(r Rect, edge TaskbarEdge) int32 {
	switch edge {
	case TaskbarEdgeTop, TaskbarEdgeBottom:
		return r.H()
	case TaskbarEdgeLeft, TaskbarEdgeRight:
		return r.W()
	default:
		return 0
	}
}

// taskbarOnEdge normalizes a taskbar's measured rectangle to the monitor's
// edge. This also handles the taskbar's off-screen position while auto-hidden.
func taskbarOnEdge(m Rect, r Rect, edge TaskbarEdge) (Rect, bool) {
	thickness := taskbarThickness(r, edge)
	if thickness <= 0 {
		return Rect{}, false
	}
	switch edge {
	case TaskbarEdgeTop:
		thickness = min(thickness, m.H())
		return Rect{m.Left, m.Top, m.Right, m.Top + thickness}, true
	case TaskbarEdgeBottom:
		thickness = min(thickness, m.H())
		return Rect{m.Left, m.Bottom - thickness, m.Right, m.Bottom}, true
	case TaskbarEdgeLeft:
		thickness = min(thickness, m.W())
		return Rect{m.Left, m.Top, m.Left + thickness, m.Bottom}, true
	case TaskbarEdgeRight:
		thickness = min(thickness, m.W())
		return Rect{m.Right - thickness, m.Top, m.Right, m.Bottom}, true
	default:
		return Rect{}, false
	}
}

// taskbarFromWorkArea infers the taskbar's edge and size from the monitor's
// reserved work area when its taskbar window cannot be measured.
func taskbarFromWorkArea(m Monitor) (Rect, TaskbarEdge, bool) {
	mon, work := m.Monitor, m.Work
	margins := []struct {
		edge TaskbarEdge
		px   int32
	}{
		{TaskbarEdgeTop, max(0, work.Top-mon.Top)},
		{TaskbarEdgeBottom, max(0, mon.Bottom-work.Bottom)},
		{TaskbarEdgeLeft, max(0, work.Left-mon.Left)},
		{TaskbarEdgeRight, max(0, mon.Right-work.Right)},
	}
best := struct {
		edge TaskbarEdge
		px   int32
	}{TaskbarEdgeUnknown, 0}
	for _, margin := range margins {
		// Taskbar bands are narrow relative to their monitor edge. Ignore
		// wider reserved areas, which are commonly application appbars.
		limit := mon.H() / 8
		if margin.edge == TaskbarEdgeLeft || margin.edge == TaskbarEdgeRight {
			limit = mon.W() / 8
		}
		if margin.px <= 0 || margin.px > limit {
			continue
		}
		// Multiple narrow reservations are ambiguous: an appbar may
		// coexist with a taskbar, so do not guess which edge is the shell.
		if best.px > 0 {
			return Rect{}, TaskbarEdgeUnknown, false
		}
		best = margin
	}
	if best.px <= 0 {
		return Rect{}, TaskbarEdgeUnknown, false
	}
	var r Rect
	switch best.edge {
	case TaskbarEdgeTop:
		r = Rect{mon.Left, mon.Top, mon.Right, mon.Top + best.px}
	case TaskbarEdgeBottom:
		r = Rect{mon.Left, mon.Bottom - best.px, mon.Right, mon.Bottom}
	case TaskbarEdgeLeft:
		r = Rect{mon.Left, mon.Top, mon.Left + best.px, mon.Bottom}
	case TaskbarEdgeRight:
		r = Rect{mon.Right - best.px, mon.Top, mon.Right, mon.Bottom}
	}
	return r, best.edge, true
}

// TaskbarBounds returns the taskbar rectangle on monitor m, in physical
// screen pixels, and its attached edge. It checks the primary and secondary
// shell taskbar windows, ABM_GETTASKBARPOS for the primary taskbar (which
// reports its normal bounds while auto-hidden), then the monitor work area.
func TaskbarBounds(m Monitor) (Rect, TaskbarEdge, bool) {
	var raw Rect
	var found bool
	var best int64
	EnumWindows(func(h HWND) bool {
		if !IsTaskbar(h) {
			return true
		}
		r := WindowRect(h)
		sameMonitor := MonitorFromWindow(h) == m.Handle
		w := int64(min(r.Right, m.Monitor.Right) - max(r.Left, m.Monitor.Left))
		ht := int64(min(r.Bottom, m.Monitor.Bottom) - max(r.Top, m.Monitor.Top))
		area := w * ht
		if area <= 0 && !sameMonitor {
			return true
		}
		if taskbarEdgeForRect(r, m.Monitor) == TaskbarEdgeUnknown {
			return true
		}
		if sameMonitor {
			area += int64(m.Monitor.W()) * int64(m.Monitor.H())
		}
		if !found || area > best {
			raw, best, found = r, area, true
		}
		return true
	})
	if found {
		if edge := taskbarEdgeForRect(raw, m.Monitor); edge != TaskbarEdgeUnknown {
			if bounds, ok := taskbarOnEdge(m.Monitor, raw, edge); ok && taskbarThickness(raw, edge) >= 4 {
				return bounds, edge, true
			}
		}
	}
	if m.Primary {
		if raw, ok := TaskbarPosition(); ok {
			if edge := taskbarEdgeForRect(raw, m.Monitor); edge != TaskbarEdgeUnknown {
				if bounds, ok := taskbarOnEdge(m.Monitor, raw, edge); ok {
					return bounds, edge, true
				}
			}
		}
	}
	// The primary display always has a taskbar; on secondary displays the
	// work-area delta may instead be a Stage Manager or another appbar.
	if m.Primary {
		if bounds, edge, ok := taskbarFromWorkArea(m); ok {
			return bounds, edge, true
		}
	}
	return Rect{}, TaskbarEdgeUnknown, false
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
