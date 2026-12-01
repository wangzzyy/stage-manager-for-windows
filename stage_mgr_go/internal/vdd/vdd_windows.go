//go:build windows

// Package vdd owns the Parsec Virtual Display Driver connection. The driver
// watchdog removes every virtual monitor unless IOCTL_UPDATE is sent regularly.
package vdd

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	ioctlAdd = 0x0022e004
	ioctlRemove = 0x0022a008
	ioctlUpdate = 0x0022a00c
	ioctlVersion = 0x0022e010
	invalidHandle = ^uintptr(0)
	fileFlagOverlapped = 0x40000000
	fileFlagWriteThrough = 0x80000000
	fileFlagNoBuffering = 0x20000000
	digcfPresent = 0x2
	digcfDeviceInterface = 0x10
	genericRead = 0x80000000
	genericWrite = 0x40000000
	openExisting = 3
)

var (
	setupapi = syscall.NewLazyDLL("setupapi.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	procGetClassDevs = setupapi.NewProc("SetupDiGetClassDevsW")
	procEnumInterfaces = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	procGetInterfaceDetail = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procDestroyDeviceInfoList = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	procCreateFile = kernel32.NewProc("CreateFileW")
	procDeviceIoControl = kernel32.NewProc("DeviceIoControl")
	procGetOverlappedResultEx = kernel32.NewProc("GetOverlappedResultEx")
	procGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
	procCancelIoEx = kernel32.NewProc("CancelIoEx")
	procCreateEvent = kernel32.NewProc("CreateEventW")
	procCloseHandle = kernel32.NewProc("CloseHandle")
)

type guid struct { Data1 uint32; Data2, Data3 uint16; Data4 [8]byte }
type deviceInterfaceData struct { Size uint32; Guid guid; Flags uint32; Reserved uintptr }
type overlapped struct { Internal, InternalHigh uintptr; Offset, OffsetHigh uint32; Event uintptr }

var adapterGUID = guid{0x00b41627, 0x04c4, 0x429e, [8]byte{0xa2, 0x6e, 0x02, 0x65, 0xcf, 0x50, 0xc8, 0xfa}}

type Service struct {
	mu sync.Mutex
	handle uintptr
	index int
	stop chan struct{}
	done chan struct{}
	closed bool
}

// Open connects to an already-installed and running Parsec VDD adapter and
// creates one virtual monitor. It never installs or enables a driver.
func Open() (*Service, error) {
	h, err := openDevice()
	if err != nil { return nil, err }
	s := &Service{handle:h, index:-1, stop:make(chan struct{}), done:make(chan struct{})}
	if _, err = s.ioctl(ioctlVersion, nil); err != nil {
		s.closeHandle()
		return nil, fmt.Errorf("query Parsec VDD: %w", err)
	}
	idx, err := s.ioctl(ioctlAdd, nil)
	if err != nil || idx < 0 || idx >= 16 {
		s.closeHandle()
		if err == nil { err = fmt.Errorf("driver returned invalid display index %d", idx) }
		return nil, fmt.Errorf("add Parsec virtual display: %w", err)
	}
	s.index = idx
	go s.keepAlive()
	return s, nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var n uintptr
	for *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(p)) + n*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func openDevice() (uintptr, error) {
	class := adapterGUID
	info, _, e := procGetClassDevs.Call(uintptr(unsafe.Pointer(&class)), 0, 0, digcfPresent|digcfDeviceInterface)
	if info == invalidHandle { return 0, fmt.Errorf("enumerate Parsec VDD interface: %w", e) }
	defer procDestroyDeviceInfoList.Call(info)
	for i:=uint32(0); ; i++ {
		d := deviceInterfaceData{Size:uint32(unsafe.Sizeof(deviceInterfaceData{}))}
		ok, _, _ := procEnumInterfaces.Call(info, 0, uintptr(unsafe.Pointer(&class)), uintptr(i), uintptr(unsafe.Pointer(&d)))
		if ok == 0 { break }
		var needed uint32
		procGetInterfaceDetail.Call(info, uintptr(unsafe.Pointer(&d)), 0, 0, uintptr(unsafe.Pointer(&needed)), 0)
		if needed < 8 { continue }
		buf := make([]byte, needed)
		*(*uint32)(unsafe.Pointer(&buf[0])) = 8 // SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize on 64-bit Windows
		ok, _, _ = procGetInterfaceDetail.Call(info, uintptr(unsafe.Pointer(&d)), uintptr(unsafe.Pointer(&buf[0])), uintptr(needed), uintptr(unsafe.Pointer(&needed)), 0)
		if ok == 0 { continue }
		path := utf16PtrToString((*uint16)(unsafe.Pointer(&buf[4])))
		pathp, err := syscall.UTF16PtrFromString(path)
		if err != nil { continue }
		h, _, _ := procCreateFile.Call(uintptr(unsafe.Pointer(pathp)), genericRead|genericWrite, 3, 0, openExisting,
			fileFlagOverlapped|fileFlagNoBuffering|fileFlagWriteThrough, 0)
		if h != 0 && h != invalidHandle { return h, nil }
	}
	return 0, errors.New("Parsec VDD device interface is unavailable; check that the driver is installed and enabled")
}

func (s *Service) ioctl(code uint32, input []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.handle == 0 { return -1, errors.New("Parsec VDD connection is closed") }
	in := make([]byte, 32)
	copy(in, input)
	var out, transferred uint32
	ev, _, e := procCreateEvent.Call(0, 1, 0, 0)
	if ev == 0 { return -1, fmt.Errorf("create IOCTL event: %w", e) }
	defer procCloseHandle.Call(ev)
	ov := overlapped{Event:ev}
	procDeviceIoControl.Call(s.handle, uintptr(code), uintptr(unsafe.Pointer(&in[0])), uintptr(len(in)),
		uintptr(unsafe.Pointer(&out)), 4, 0, uintptr(unsafe.Pointer(&ov)))
	r, _, _ := procGetOverlappedResultEx.Call(s.handle, uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&transferred)), 5000, 0)
	if r == 0 {
		procCancelIoEx.Call(s.handle, uintptr(unsafe.Pointer(&ov)))
		procGetOverlappedResult.Call(s.handle, uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&transferred)), 1)
		runtime.KeepAlive(ov)
		return -1, errors.New("Parsec VDD IOCTL failed or timed out")
	}
	runtime.KeepAlive(in)
	runtime.KeepAlive(ov)
	return int(out), nil
}

func (s *Service) keepAlive() {
	defer close(s.done)
	t := time.NewTicker(100*time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.stop: return
		case <-t.C:
			if _, err := s.ioctl(ioctlUpdate, nil); err != nil { return }
		}
	}
}

// Close removes the virtual display before closing the driver handle.
func (s *Service) Close() error {
	if s == nil { return nil }
	s.mu.Lock()
	if s.closed { s.mu.Unlock(); return nil }
	s.closed = true
	close(s.stop)
	h, idx := s.handle, s.index
	s.mu.Unlock()
	<-s.done
	var err error
	if h != 0 && idx >= 0 {
		payload := []byte{byte(idx >> 8), byte(idx)} // reference API uses a 16-bit big-endian index
		s.mu.Lock(); s.closed = false; s.mu.Unlock()
		_, err = s.ioctl(ioctlRemove, payload)
		s.mu.Lock(); s.closed = true; s.mu.Unlock()
	}
	s.closeHandle()
	return err
}

func (s *Service) closeHandle() {
	s.mu.Lock()
	h := s.handle
	s.handle = 0
	s.mu.Unlock()
	if h != 0 && h != invalidHandle { procCloseHandle.Call(h) }
}
