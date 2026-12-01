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
	opMu sync.Mutex
	mu sync.Mutex
	handle uintptr
	indexes []int
	stop chan struct{}
	done chan struct{}
	closed bool
}

// Open connects to an already-installed and running Parsec VDD adapter and
// creates one virtual monitor. It never installs or enables a driver.
func Open() (*Service, error) { return open(true) }

// OpenPool opens one adapter connection without creating a default display.
// The parking configuration pool owns every monitor it adds through AddDisplay.
func OpenPool() (*Service, error) { return open(false) }

func open(createInitial bool) (*Service, error) {
	h, err := openDevice()
	if err != nil { return nil, err }
	s := &Service{handle:h, stop:make(chan struct{}), done:make(chan struct{})}
	if _, err = s.ioctl(ioctlVersion, nil); err != nil {
		s.closeHandle()
		return nil, fmt.Errorf("query Parsec VDD: %w", err)
	}
	if createInitial {
		if _, err = s.AddDisplay(); err != nil {
			s.closeHandle()
			return nil, err
		}
	}
	go s.keepAlive()
	return s, nil
}

// AddDisplay creates another monitor on the existing adapter connection.
// The Parsec driver supports multiple monitor indices per connection; its
// keep-alive thread is shared by all of them.
func (s *Service) AddDisplay() (int, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	idx, err := s.ioctl(ioctlAdd, nil)
	if err != nil { return -1, fmt.Errorf("add Parsec virtual display: %w", err) }
	if idx < 0 || idx >= 16 {
		return -1, fmt.Errorf("Parsec VDD returned invalid display index %d", idx)
	}
	s.mu.Lock()
	for _, existing := range s.indexes {
		if existing == idx { s.mu.Unlock(); return -1, fmt.Errorf("Parsec VDD returned duplicate display index %d", idx) }
	}
	s.indexes = append(s.indexes, idx)
	s.mu.Unlock()
	return idx, nil
}

// RemoveDisplay removes one monitor while keeping the adapter connection
// and the other virtual displays alive.
func (s *Service) RemoveDisplay(idx int) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	found := false
	for i, existing := range s.indexes {
		if existing == idx {
			s.indexes = append(s.indexes[:i], s.indexes[i+1:]...)
			found = true
			break
		}
	}
	s.mu.Unlock()
	if !found { return fmt.Errorf("Parsec VDD display index %d is not managed", idx) }
	payload := []byte{byte(idx >> 8), byte(idx)}
	if _, err := s.ioctl(ioctlRemove, payload); err != nil {
		s.mu.Lock(); s.indexes = append(s.indexes, idx); s.mu.Unlock()
		return fmt.Errorf("remove Parsec virtual display %d: %w", idx, err)
	}
	return nil
}

// DisplayIndices returns a snapshot of the display indices owned by the service.
func (s *Service) DisplayIndices() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.indexes...)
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
	return s.ioctlDuringClose(code, input, false)
}

// ioctlDuringClose permits only the teardown path to issue IOCTLs after the
// service has stopped accepting new work. The caller still gets the same
// handle serialization as ordinary IOCTLs.
func (s *Service) ioctlDuringClose(code uint32, input []byte, allowClosed bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (s.closed && !allowClosed) || s.handle == 0 { return -1, errors.New("Parsec VDD connection is closed") }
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

// Close removes every virtual display before closing the driver handle.
func (s *Service) Close() error {
	if s == nil { return nil }
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.mu.Lock()
	if s.closed { s.mu.Unlock(); return nil }
	s.closed = true
	close(s.stop)
	indices := append([]int(nil), s.indexes...)
	s.indexes = nil
	s.mu.Unlock()
	<-s.done
	var errs []error
	for i := len(indices)-1; i >= 0; i-- {
		idx := indices[i]
		payload := []byte{byte(idx >> 8), byte(idx)} // 16-bit big-endian index
		if _, err := s.ioctlDuringClose(ioctlRemove, payload, true); err != nil {
			errs = append(errs, fmt.Errorf("remove Parsec virtual display %d: %w", idx, err))
		}
	}
	s.closeHandle()
	return errors.Join(errs...)
}

func (s *Service) closeHandle() {
	s.mu.Lock()
	h := s.handle
	s.handle = 0
	s.mu.Unlock()
	if h != 0 && h != invalidHandle { procCloseHandle.Call(h) }
}
