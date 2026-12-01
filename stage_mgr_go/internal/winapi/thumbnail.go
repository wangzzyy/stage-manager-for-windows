package winapi

import (
	"encoding/binary"
	"unsafe"
)

var (
	procDwmRegisterThumbnail         = dwmapi.NewProc("DwmRegisterThumbnail")
	procDwmUpdateThumbnailProperties = dwmapi.NewProc("DwmUpdateThumbnailProperties")
	procDwmUnregisterThumbnail       = dwmapi.NewProc("DwmUnregisterThumbnail")
)

// Thumbnail shows a window's picture inside another, as DWM composes it:
// live, with its transparency, even while the window is off the desktop.
type Thumbnail uintptr

// DWM_THUMBNAIL_PROPERTIES is byte-packed by the Windows ABI. In particular,
// the two BOOLs follow opacity immediately; a Go struct would insert padding
// before them and give DWM the wrong field offsets.
type thumbnailProperties [45]byte

const (
	tnpRectDestination  = 0x1
	tnpRectSource       = 0x2
	tnpOpacity          = 0x4
	tnpVisible          = 0x8
	tnpSourceClientArea = 0x10
)

func putThumbnailRect(p *thumbnailProperties, offset int, r Rect) {
	binary.LittleEndian.PutUint32(p[offset:offset+4], uint32(r.Left))
	binary.LittleEndian.PutUint32(p[offset+4:offset+8], uint32(r.Top))
	binary.LittleEndian.PutUint32(p[offset+8:offset+12], uint32(r.Right))
	binary.LittleEndian.PutUint32(p[offset+12:offset+16], uint32(r.Bottom))
}

func makeThumbnailProperties(flags uint32, dest, source Rect, opacity byte, visible, sourceClientAreaOnly bool) thumbnailProperties {
	var p thumbnailProperties
	binary.LittleEndian.PutUint32(p[0:4], flags)
	putThumbnailRect(&p, 4, dest)
	putThumbnailRect(&p, 20, source)
	p[36] = opacity
	if visible {
		binary.LittleEndian.PutUint32(p[37:41], 1)
	}
	if sourceClientAreaOnly {
		binary.LittleEndian.PutUint32(p[41:45], 1)
	}
	return p
}

// RegisterThumbnail shows src inside dest, hidden until Show places it.
func RegisterThumbnail(dest, src HWND) (Thumbnail, bool) {
	var t Thumbnail
	hr, _, _ := procDwmRegisterThumbnail.Call(uintptr(dest), uintptr(src), uintptr(unsafe.Pointer(&t)))
	if hr != 0 {
		return 0, false
	}
	// Registration starts hidden; Show supplies visibility and geometry together.
	return t, true
}

// Show draws the part source of the window, in its window coordinates, at
// dest in the client area of the window showing it. DWM takes it in with
// the next frame it composes.
func (t Thumbnail) Show(dest, source Rect, opacity float64) {
	if opacity <= 0 || dest.Empty() || source.Empty() {
		t.Hide()
		return
	}
	flags := uint32(tnpRectDestination | tnpRectSource | tnpOpacity | tnpVisible | tnpSourceClientArea)
	p := makeThumbnailProperties(flags, dest, source, byte(min(opacity, 1)*255+0.5), true, false)
	t.update(&p)
}

func (t Thumbnail) Hide() {
	p := makeThumbnailProperties(tnpVisible, Rect{}, Rect{}, 0, false, false)
	t.update(&p)
}

func (t Thumbnail) Unregister() { procDwmUnregisterThumbnail.Call(uintptr(t)) }

func (t Thumbnail) update(p *thumbnailProperties) {
	procDwmUpdateThumbnailProperties.Call(uintptr(t), uintptr(unsafe.Pointer(p)))
}
