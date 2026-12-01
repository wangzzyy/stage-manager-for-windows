//go:build windows

// dwmthumb-lab is an isolated DWM thumbnail experiment. It only creates and
// changes windows owned by this process; it never enumerates or moves other
// applications' windows.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	wmDestroy=0x0002; wmPaint=0x000F; wmClose=0x0010; wmTimer=0x0113; wmKeyDown=0x0100; wmCreate=0x0001
	wsOverlappedWindow=0x00CF0000; wsVisible=0x10000000
	swShow=5; swHide=0; swMinimize=6; swRestore=9
	dwmwaCloak=13; dwmwaFreeze=15
	thumbnailFlags=0x1|0x2|0x4|0x8|0x10
)
var (
	user32=syscall.NewLazyDLL("user32.dll"); gdi32=syscall.NewLazyDLL("gdi32.dll"); dwmapi=syscall.NewLazyDLL("dwmapi.dll"); kernel32=syscall.NewLazyDLL("kernel32.dll")
	getModuleHandle=kernel32.NewProc("GetModuleHandleW")
	registerClassEx=user32.NewProc("RegisterClassExW"); createWindowEx=user32.NewProc("CreateWindowExW")
	defWindowProc=user32.NewProc("DefWindowProcW"); getMessage=user32.NewProc("GetMessageW")
	translateMsg=user32.NewProc("TranslateMessage"); dispatchMsg=user32.NewProc("DispatchMessageW")
	postQuit=user32.NewProc("PostQuitMessage"); showWindow=user32.NewProc("ShowWindow")
	destroyWindow=user32.NewProc("DestroyWindow"); setTimer=user32.NewProc("SetTimer"); killTimer=user32.NewProc("KillTimer")
	invalidateRect=user32.NewProc("InvalidateRect"); beginPaint=user32.NewProc("BeginPaint"); endPaint=user32.NewProc("EndPaint")
	setWindowText=user32.NewProc("SetWindowTextW")
	fillRect=gdi32.NewProc("FillRect"); createBrush=gdi32.NewProc("CreateSolidBrush"); deleteObject=gdi32.NewProc("DeleteObject")
	setTextColor=gdi32.NewProc("SetTextColor"); setBkMode=gdi32.NewProc("SetBkMode"); textOut=gdi32.NewProc("TextOutW")
	dwmRegister=dwmapi.NewProc("DwmRegisterThumbnail"); dwmUpdate=dwmapi.NewProc("DwmUpdateThumbnailProperties")
	dwmUnregister=dwmapi.NewProc("DwmUnregisterThumbnail"); dwmSetAttribute=dwmapi.NewProc("DwmSetWindowAttribute")
)
type point struct{ X,Y int32 }
type msg struct{ Hwnd uintptr; Message uint32; WParam,LParam uintptr; Time uint32; Pt point }
type rect struct{ Left,Top,Right,Bottom int32 }
type paintStruct struct{ DC uintptr; Erase int32; Paint rect; Restore,IncUpdate int32; Reserved [32]byte }
type wndClassEx struct{ Size,Style uint32; WndProc uintptr; ClsExtra,WndExtra int32; Instance,Icon,Cursor,Background uintptr; MenuName,ClassName *uint16; IconSmall uintptr }
type thumbnailProperties [45]byte
var mainHWND,sourceHWND,thumbnail,moduleInstance uintptr
var frame uint32
var frozen,cloaked bool

func u16(s string)*uint16{ p,_:=syscall.UTF16PtrFromString(s); return p }
func putRect(p *thumbnailProperties,o int,r rect){
	binary.LittleEndian.PutUint32(p[o:o+4],uint32(r.Left)); binary.LittleEndian.PutUint32(p[o+4:o+8],uint32(r.Top))
	binary.LittleEndian.PutUint32(p[o+8:o+12],uint32(r.Right)); binary.LittleEndian.PutUint32(p[o+12:o+16],uint32(r.Bottom))
}
func title(s string){ p:=u16(s); setWindowText.Call(mainHWND,uintptr(unsafe.Pointer(p))) }
func updateThumbnail() error{
	var p thumbnailProperties
	binary.LittleEndian.PutUint32(p[0:4],thumbnailFlags); putRect(&p,4,rect{24,72,824,572}); putRect(&p,20,rect{0,0,640,420})
	p[36]=255; binary.LittleEndian.PutUint32(p[37:41],1)
	hr,_,_:=dwmUpdate.Call(thumbnail,uintptr(unsafe.Pointer(&p[0])))
	if hr!=0{return fmt.Errorf("DwmUpdateThumbnailProperties HRESULT=0x%08x",uint32(hr))}; return nil
}
func setAttr(attr uintptr,on bool){ v:=int32(0); if on{v=1}; dwmSetAttribute.Call(sourceHWND,attr,uintptr(unsafe.Pointer(&v)),4) }
func restore(){
	setAttr(dwmwaCloak,false); cloaked=false; setAttr(dwmwaFreeze,false); frozen=false
	showWindow.Call(sourceHWND,swRestore); showWindow.Call(sourceHWND,swShow)
	title("DWM Thumbnail Lab | restored | 1 restore  2 hide  3 minimize  4 cloak  5 freeze  6 unfreeze  Esc quit")
}
func paintSource(hwnd uintptr){
	var ps paintStruct; hdc,_,_:=beginPaint.Call(hwnd,uintptr(unsafe.Pointer(&ps)))
	palette:=[]uintptr{0x003060D0,0x00308040,0x00B05030,0x008040A0}
	brush,_,_:=createBrush.Call(palette[frame%uint32(len(palette))])
	r:=rect{0,0,640,420}; fillRect.Call(hdc,uintptr(unsafe.Pointer(&r)),brush); deleteObject.Call(brush)
	setBkMode.Call(hdc,1); setTextColor.Call(hdc,0x00FFFFFF)
	s:=fmt.Sprintf("SOURCE FRAME %06d",frame); p:=u16(s); textOut.Call(hdc,40,40,uintptr(unsafe.Pointer(p)),uintptr(len(s)))
	endPaint.Call(hwnd,uintptr(unsafe.Pointer(&ps)))
}
func wndProc(hwnd uintptr,m uint32,w,l uintptr)uintptr{
	switch m{
	case wmCreate:
		if mainHWND==0{
			mainHWND=hwnd
			sourceHWND,_,_=createWindowEx.Call(0,uintptr(unsafe.Pointer(u16("DWMThumbLabSource"))),uintptr(unsafe.Pointer(u16("DWM Lab Source — frame counter"))),wsOverlappedWindow|wsVisible,120,120,656,459,0,0,moduleInstance,0)
			if sourceHWND==0{title("Source CreateWindowExW failed");return 0}
			setTimer.Call(sourceHWND,1,100,0)
			hr,_,_:=dwmRegister.Call(mainHWND,sourceHWND,uintptr(unsafe.Pointer(&thumbnail)))
			if hr!=0{title(fmt.Sprintf("DwmRegisterThumbnail failed: 0x%08x",uint32(hr)))}else if err:=updateThumbnail();err!=nil{title(err.Error())}
		}
		return 0
	case wmTimer:
		if hwnd==sourceHWND{frame++;invalidateRect.Call(sourceHWND,0,1)};return 0
	case wmPaint:
		if hwnd==sourceHWND{paintSource(hwnd);return 0}
	case wmKeyDown:
		switch w{
		case '1': restore()
		case '2': showWindow.Call(sourceHWND,swHide);title("Source hidden | press 1 to restore")
		case '3': showWindow.Call(sourceHWND,swMinimize);title("Source minimized | press 1 to restore")
		case '4': cloaked=!cloaked;setAttr(dwmwaCloak,cloaked);title(fmt.Sprintf("DWMWA_CLOAK=%v | press 1 to restore",cloaked))
		case '5': frozen=true;setAttr(dwmwaFreeze,true);title("DWMWA_FREEZE_REPRESENTATION=TRUE | press 6 to unfreeze")
		case '6': frozen=false;setAttr(dwmwaFreeze,false);title("DWMWA_FREEZE_REPRESENTATION=FALSE")
		case 0x1B: destroyWindow.Call(mainHWND)
		}
	case wmClose:
		if hwnd==sourceHWND{return 0};destroyWindow.Call(hwnd);return 0
	case wmDestroy:
		if hwnd==mainHWND{
			if thumbnail!=0{dwmUnregister.Call(thumbnail)}
			if sourceHWND!=0{killTimer.Call(sourceHWND,1);destroyWindow.Call(sourceHWND)}
			postQuit.Call(0)
		};return 0
	}
	r,_,_:=defWindowProc.Call(hwnd,uintptr(m),w,l);return r
}
func registerClass(name string,cb uintptr)error{
	n:=u16(name); wc:=wndClassEx{Size:uint32(unsafe.Sizeof(wndClassEx{})),WndProc:cb,Instance:moduleInstance,ClassName:n}
	r,_,e:=registerClassEx.Call(uintptr(unsafe.Pointer(&wc)));if r==0{return fmt.Errorf("RegisterClassExW(%s): %v",name,e)};return nil
}
func main(){
	runtime.LockOSThread()
	moduleInstance,_,_=getModuleHandle.Call(0)
	cb:=syscall.NewCallback(wndProc)
	if err:=registerClass("DWMThumbLabMain",cb);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
	if err:=registerClass("DWMThumbLabSource",cb);err!=nil{fmt.Fprintln(os.Stderr,err);os.Exit(1)}
	h,_,_:=createWindowEx.Call(0,uintptr(unsafe.Pointer(u16("DWMThumbLabMain"))),uintptr(unsafe.Pointer(u16("DWM Thumbnail Lab"))),wsOverlappedWindow|wsVisible,80,80,880,680,0,0,moduleInstance,0)
	if h==0{fmt.Fprintln(os.Stderr,"CreateWindowExW failed");os.Exit(1)}
	var m msg
	for{r,_,_:=getMessage.Call(uintptr(unsafe.Pointer(&m)),0,0,0);if int32(r)<=0{break};translateMsg.Call(uintptr(unsafe.Pointer(&m)));dispatchMsg.Call(uintptr(unsafe.Pointer(&m)))}
}
