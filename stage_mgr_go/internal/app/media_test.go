package app

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestPreviewAsksOnceAtATime(t *testing.T) {
	m := newMedia()
	var calls atomic.Int32
	release := make(chan struct{})
	defer close(release)
	m.shoot = func(winapi.HWND, int) *image.RGBA {
		calls.Add(1)
		<-release
		return nil
	}
	const h = winapi.HWND(0x7ffffff0)
	for range cap(m.sem) + 1 {
		m.preview([]catalog.Window{{HWND: h}})
	}
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 1 {
		t.Fatalf("preview asked the same window %d times, want once", n)
	}
	m.preview([]catalog.Window{{HWND: h + 1}})
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 2 {
		t.Fatalf("another window did not get a capture slot: %d calls", n)
	}
}
func TestForgetDropsPending(t *testing.T) {
	m:=newMedia()
	m.pending[1]=true
	m.forget(map[winapi.HWND]bool{})
	if m.pending[1] { t.Fatal("closed window is still counted as pending") }
}

func TestExplicitCaptureSupersedesPendingCapture(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	m.shoot = func(winapi.HWND, int) *image.RGBA {
		started <- struct{}{}
		<-release
		return nil
	}

	m.capture([]winapi.HWND{h}, false, false, time.Hour, nil)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first capture did not start")
	}

	m.capture([]winapi.HWND{h}, false, false, time.Hour, nil)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("new explicit capture was blocked by the older pending capture")
	}
	if got := m.captureSeq[h]; got != 2 {
		t.Fatalf("capture sequence = %d, want 2", got)
	}
}

func TestPreviewSkipsPendingCapture(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	m.pending[h] = true
	var calls atomic.Int32
	m.shoot = func(winapi.HWND, int) *image.RGBA {
		calls.Add(1)
		return nil
	}
	m.preview([]catalog.Window{{HWND: h}})
	time.Sleep(25 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("preview started %d captures for an already-pending HWND, want 0", got)
	}
}
