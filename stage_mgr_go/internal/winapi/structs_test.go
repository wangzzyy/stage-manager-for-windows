//go:build windows

package winapi

import (
	"runtime"
	"testing"
	"unsafe"
)

// TestWin32StructSizes pins the Win32 structures used by syscall calls to
// their 64-bit SDK sizes. A wrong layout can silently corrupt calls whose
// API does not take an explicit structure-size field.
func TestWin32StructSizes(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("the expected sizes below are for 64-bit Windows")
	}
	cases := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"WINDOWINFO", unsafe.Sizeof(windowInfo{}), 60},
		{"MONITORINFOEXW", unsafe.Sizeof(monitorInfoEx{}), 104},
		{"INPUT", unsafe.Sizeof(keyInput{}), 40},
		{"MSG", unsafe.Sizeof(threadMsg{}), 48},
		{"MSLLHOOKSTRUCT", unsafe.Sizeof(msllHookStruct{}), 32},
		{"KBDLLHOOKSTRUCT", unsafe.Sizeof(kbdllHookStruct{}), 24},
		{"BITMAPINFOHEADER", unsafe.Sizeof(bitmapInfoHeader{}), 40},
		{"ICONINFO", unsafe.Sizeof(iconInfo{}), 32},
		{"BITMAP", unsafe.Sizeof(bitmap{}), 32},
		{"POINT", unsafe.Sizeof(Point{}), 8},
		{"RECT", unsafe.Sizeof(Rect{}), 16},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s: %d bytes, want %d", c.name, c.got, c.want)
		}
	}
}
