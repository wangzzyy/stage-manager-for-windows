//go:build windows

package winapi

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

const (
	MessageCBTMinimize uint32 = 0x8000 + 0x342
	hwndMessage HWND = ^HWND(2)
	msgFilterAllow uintptr = 1
)
type MessageWindow struct { hwnd HWND }
type wndClassEx struct {
	size uint32
	style uint32
	wndProc uintptr
	clsExtra int32
	wndExtra int32
	instance uintptr
	icon uintptr
	cursor uintptr
	background uintptr
	menuName *uint16
	className *uint16
	iconSmall uintptr
}
var (
	messageWindowOnce sync.Once
	messageWindowErr error
	messageWindowMu sync.RWMutex
	messageWindowFns = map[HWND]func(uint32,uintptr,uintptr) bool{}
	messageClassName = syscall.StringToUTF16Ptr("StageManagerMessageOnlyWindow")
	messageWindowProc = syscall.NewCallback(func(hwnd,msg,wParam,lParam uintptr) uintptr {
		h := HWND(hwnd)
		messageWindowMu.RLock()
		fn := messageWindowFns[h]
		messageWindowMu.RUnlock()
		if fn != nil && fn(uint32(msg),wParam,lParam) { return 0 }
		r,_,_ := procDefWindowProcW.Call(hwnd,msg,wParam,lParam)
		return r
	})
)
func registerMessageWindowClass() {
	messageWindowOnce.Do(func() {
		instance,_,_ := kernel32.NewProc("GetModuleHandleW").Call(0)
		wc := wndClassEx{size:uint32(unsafe.Sizeof(wndClassEx{})),wndProc:messageWindowProc,instance:instance,className:messageClassName}
		r,_,err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if r==0 && err!=syscall.Errno(1410) { messageWindowErr=fmt.Errorf("RegisterClassExW for CBT message window: %w",err) }
	})
}
func NewMessageWindow(fn func(uint32,uintptr,uintptr) bool) (*MessageWindow,error) {
	if fn==nil { return nil,fmt.Errorf("message window callback is nil") }
	registerMessageWindowClass()
	if messageWindowErr!=nil { return nil,messageWindowErr }
	instance,_,_ := kernel32.NewProc("GetModuleHandleW").Call(0)
	hwnd,_,err := procCreateWindowExW.Call(0,uintptr(unsafe.Pointer(messageClassName)),0,0,0,0,0,0,uintptr(hwndMessage),0,instance,0)
	if hwnd==0 { return nil,fmt.Errorf("CreateWindowExW for CBT message window: %w",err) }
	h:=HWND(hwnd)
	messageWindowMu.Lock(); messageWindowFns[h]=fn; messageWindowMu.Unlock()
	return &MessageWindow{hwnd:h},nil
}
func (w *MessageWindow) Handle() HWND { if w==nil{return 0}; return w.hwnd }
func AllowWindowMessage(hwnd HWND,message uint32) error {
	r,_,err:=procChangeWindowMessageFilterEx.Call(uintptr(hwnd),uintptr(message),msgFilterAllow,0)
	if r==0 { return fmt.Errorf("ChangeWindowMessageFilterEx(%#x): %w",message,err) }
	return nil
}
func (w *MessageWindow) Close() {
	if w==nil || w.hwnd==0 { return }
	procDestroyWindow.Call(uintptr(w.hwnd))
	messageWindowMu.Lock(); delete(messageWindowFns,w.hwnd); messageWindowMu.Unlock()
	w.hwnd=0
}
