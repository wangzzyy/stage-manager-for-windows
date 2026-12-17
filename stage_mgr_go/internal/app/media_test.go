package app

import (
	"image"
	"sync/atomic"
	"testing"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

func TestCaptureAsksOnceAtATime(t *testing.T) {
	m:=newMedia()
	var calls atomic.Int32
	release:=make(chan struct{})
	defer close(release)
	m.shoot=func(winapi.HWND,int)*image.RGBA{calls.Add(1);<-release;return nil}
	const h=winapi.HWND(0x7ffffff0)
	for range cap(m.sem)+1 { m.capture([]winapi.HWND{h},false,false,time.Millisecond,nil) }
	time.Sleep(50*time.Millisecond)
	if n:=calls.Load();n!=1 { t.Fatalf("asked same window %d times, want once",n) }
	m.capture([]winapi.HWND{h+1},false,false,time.Millisecond,nil)
	time.Sleep(50*time.Millisecond)
	if n:=calls.Load();n!=2 { t.Fatalf("another window did not get a capture slot: %d calls",n) }
}

func TestForgetDropsPending(t *testing.T) {
	m:=newMedia()
	m.pending[1]=true
	m.forget(map[winapi.HWND]bool{})
	if m.pending[1] { t.Fatal("closed window is still counted as pending") }
}
