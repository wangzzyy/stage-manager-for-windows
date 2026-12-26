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
	started := make(chan winapi.HWND, cap(m.sem)+2)
	release := make(chan struct{})
	defer close(release)
	m.shoot = func(h winapi.HWND, _ int) *image.RGBA {
		started <- h
		<-release
		return nil
	}
	const h = winapi.HWND(0x7ffffff0)
	for range cap(m.sem) + 1 {
		m.preview([]catalog.Window{{HWND: h}})
	}
	select {
	case got := <-started:
		if got != h {
			t.Fatalf("first preview captured HWND %x, want %x", got, h)
		}
	case <-time.After(time.Second):
		t.Fatal("preview did not start")
	}
	select {
	case got := <-started:
		t.Fatalf("repeated preview started a duplicate capture for HWND %x", got)
	default:
	}
	m.preview([]catalog.Window{{HWND: h + 1}})
	select {
	case got := <-started:
		if got != h+1 {
			t.Fatalf("second preview captured HWND %x, want %x", got, h+1)
		}
	case <-time.After(time.Second):
		t.Fatal("another window did not get a capture slot")
	}
}

func TestForgetDropsPending(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(1)
	m.pending[h] = true
	m.captureSeq[h] = 1
	notified := false
	m.readyWaiters[h] = []func(){func() { notified = true }}

	m.forget(map[winapi.HWND]bool{})

	if m.pending[h] {
		t.Fatal("closed window is still counted as pending")
	}
	if _, ok := m.captureSeq[h]; ok {
		t.Fatal("closed window still has a capture generation")
	}
	if !notified {
		t.Fatal("waiters for a closed window were not released")
	}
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
	if got := calls.Load(); got != 0 {
		t.Fatalf("preview started %d captures for an already-pending HWND, want 0", got)
	}
}

func TestStaleCaptureDoesNotClearNewerPendingRequest(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	m.captureSeq[h] = 2
	m.pending[h] = true
	called := false
	m.readyWaiters[h] = []func(){func() { called = true }}

	m.take([]shot{{h: h, seq: 1}}, false)

	if !m.pending[h] {
		t.Fatal("stale capture cleared the newer request's pending state")
	}
	if called {
		t.Fatal("stale capture notified waiters before the newer request completed")
	}
}

func TestReusedHandleCannotAcceptForgottenCapture(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	m.stills[h] = &still{}
	m.captureSeq[h] = 1
	m.captureSerial = 1
	m.pending[h] = true

	m.forget(map[winapi.HWND]bool{})

	// The numeric HWND is reused, but its new request must get a token
	// different from the in-flight capture that belonged to the old window.
	m.captureSerial++
	m.captureSeq[h] = m.captureSerial
	m.pending[h] = true
	m.take([]shot{{h: h, seq: 1}}, false)

	if !m.pending[h] {
		t.Fatal("old window capture was accepted for the reused HWND")
	}
	if got := m.captureSeq[h]; got != 2 {
		t.Fatalf("new capture token = %d, want 2", got)
	}
}

func TestPreviewDeduplicatesWindowBatch(t *testing.T) {
	m := newMedia()
	const h = winapi.HWND(0x7ffffff0)
	started := make(chan winapi.HWND, 2)
	release := make(chan struct{})
	defer close(release)
	m.shoot = func(h winapi.HWND, _ int) *image.RGBA {
		started <- h
		<-release
		return nil
	}

	m.preview([]catalog.Window{{HWND: h}, {HWND: h}})

	if got := m.captureSeq[h]; got != 1 {
		t.Fatalf("duplicate HWND started %d capture generations, want 1", got)
	}
	select {
	case got := <-started:
		if got != h {
			t.Fatalf("preview captured HWND %x, want %x", got, h)
		}
	case <-time.After(time.Second):
		t.Fatal("preview capture did not start")
	}
	select {
	case got := <-started:
		t.Fatalf("preview started a second capture for duplicate HWND %x", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestTrimEvictsOldestFlightStillsUntilWithinBudget(t *testing.T) {
	m := newMedia()
	base := time.Unix(100, 0)
	oldest := &still{flyBytes: 6, at: base}
	middle := &still{flyBytes: 5, at: base.Add(time.Second)}
	newest := &still{flyBytes: 4, at: base.Add(2 * time.Second)}
	m.stills = map[winapi.HWND]*still{
		1: oldest,
		2: middle,
		3: newest,
	}
	m.flyBytes = 15
	m.budget = 10

	m.trim()

	if oldest.flyBytes != 0 {
		t.Fatalf("oldest still retained %d flight bytes, want eviction", oldest.flyBytes)
	}
	if middle.flyBytes != 5 || newest.flyBytes != 4 {
		t.Fatalf("newer stills changed: middle=%d newest=%d, want 5 and 4", middle.flyBytes, newest.flyBytes)
	}
	if m.flyBytes != 9 {
		t.Fatalf("total flight bytes = %d, want 9", m.flyBytes)
	}
}

