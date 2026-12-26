package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/catalog"
	"github.com/e1roy/stage_manager_for_windows/internal/settings"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

// cardStillHeight is the most pixels a card needs of a window's height.
const cardStillHeight = 640

// flyBudgets bound the memory the stills flights draw take, by quality: a
// window on a 5K display is some 59 MB at the size it shows, and one of
// those per app would add up. The stills used longest ago fall back to
// their card's and fly to the stage less sharp. Low keeps two such stills,
// medium six and high some seventeen.
var flyBudgets = map[settings.Quality]int{
	settings.Low:    128 << 20,
	settings.Medium: 384 << 20,
	settings.High:   1 << 30,
}

// stillHeight is how tall a window's still is: the height the window shows
// at, so that a flight to the stage is as sharp as the window it stands in
// for. Smaller stills blur as a flight grows them, which reads as the
// window sharpening when it lands.
//
// Light, it is the height the window shows at in DIPs instead, as on a
// display at 100% (settings.LightFlights).
func stillHeight(h winapi.HWND, light bool) int {
	height := 0
	if r := winapi.FrameBounds(h); r.H() > 0 {
		height = int(r.H())
	}
	// A window cannot show bigger than its display.
	mon := winapi.MonitorInfo(winapi.MonitorFromWindow(h))
	if mon.Monitor.H() > 0 {
		height = min(height, int(mon.Monitor.H()))
	}
	if scale := mon.Scale(); light && scale > 1 {
		height = max(int(float64(height)/scale), cardStillHeight)
	}
	if height <= 0 {
		height = cardStillHeight
	}
	return height
}

// still is a picture of a window, taken when it last showed: one the size
// its card draws, and one the size the window shows at, which a flight to
// the stage draws it at.
type still struct {
	card *ui.Bitmap
	fly  *ui.Bitmap // the same as card while the window is a card's size
	// flyBytes is what fly takes in memory, counted only while it is a
	// picture of its own.
	flyBytes int
	at       time.Time
}

// media holds the pictures the strips show: stills of windows and icons of
// apps. It lives on the main thread; captures run on goroutines.
type media struct {
	stills   map[winapi.HWND]*still
	pending  map[winapi.HWND]bool
	captureSeq map[winapi.HWND]uint64 // newer captures supersede older in-flight ones
	captureSerial uint64 // globally unique, including after an HWND value is reused
	readyWaiters map[winapi.HWND][]func()
	skipActive func(winapi.HWND) bool
	tried    map[winapi.HWND]time.Time
	icons       map[string]*ui.Bitmap // by app
	iconShadows map[string]*ui.Bitmap // alpha-shaped shadows, by app
	sem         chan struct{}
	shoot       func(h winapi.HWND, maxHeight int) *image.RGBA
	flyBytes int // what all the flight pictures take, against budget
	budget   int
	// full takes every still at the size the window shows, so that windows
	// fly out of the stage as sharp as they fly in.
	full bool
	// light takes the stills windows fly with at the size they show in
	// DIPs (settings.LightFlights).
	light bool
}

func newMedia() *media {
	m := &media{
		stills:  map[winapi.HWND]*still{},
		pending:    map[winapi.HWND]bool{},
		captureSeq: map[winapi.HWND]uint64{},
		readyWaiters: map[winapi.HWND][]func(){},
		tried:      map[winapi.HWND]time.Time{},
		icons:       map[string]*ui.Bitmap{},
		iconShadows: map[string]*ui.Bitmap{},
		// A few at a time: each asks an app to draw itself.
		sem: make(chan struct{}, 3),
		shoot: winapi.Capture,
	}
	m.apply(settings.Default())
	return m
}

// apply takes what the settings say of the stills: how sharp flights are
// and how much memory their stills may take, a lower budget letting go of
// what is over it at once. Stills taken before keep their size until they
// are taken again.
func (m *media) apply(s settings.Settings) {
	q := s.Normalize().Quality
	m.budget = flyBudgets[q]
	m.full = q == settings.Medium || q == settings.High
	m.light = s.LightFlights
	m.trim()
}

// invalidate marks an existing still stale without discarding the card's
// last drawable image. The next card pick will request a fresh capture.
func (m *media) invalidate(h winapi.HWND) {
	if m == nil {
		return
	}
	if st := m.stills[h]; st != nil {
		st.at = time.Time{}
	}
}

func (m *media) still(h winapi.HWND) *still { return m.stills[h] }

// maximizedStillMatches prevents a recent normal-sized preview from being
// reused as the full-screen flight image for a maximized window.
func maximizedStillMatches(st *still, frame winapi.Rect) bool {
	if st == nil || st.fly == nil || frame.Empty() {
		return false
	}
	w, h := st.fly.Size()
	return maximizedCaptureAbsInt(w-int(frame.W())) <= 3 && maximizedCaptureAbsInt(h-int(frame.H())) <= 3
}

// preview takes the stills of the windows of a card the pointer rests on,
// at the size the windows show: a switch may follow, and a flight is only
// as sharp as the picture it draws. It runs while the pointer is on the
// card, so it costs nothing on the way of a click.
func (m *media) preview(ws []catalog.Window) {
	var hs []winapi.HWND
	for _, w := range ws {
		// A card's window list should normally be unique, but pending is
		// not set until capture() starts. Skip an HWND already queued in
		// this batch without allocating a second membership map.
		if slices.Contains(hs, w.HWND) {
			continue
		}
		// Hover can fire repeatedly while a capture is in flight. Keep this
		// de-duplication local to previews: explicit captures must be allowed
		// to supersede an older request for the same HWND.
		if m.pending[w.HWND] {
			continue
		}
		if st := m.stills[w.HWND]; st != nil && st.fly != nil && st.fly != st.card {
			continue
		}
		hs = append(hs, w.HWND)
	}
	m.capture(hs, true, true, 2*time.Second, nil)
}

// shot is a capture on its way to the main thread: the picture the window
// shows and the smaller one its card draws, which is the same picture while
// the window is a card's size.
type shot struct {
	h   winapi.HWND
	seq uint64
	img *image.RGBA
	card *image.RGBA
}

// capture takes stills of windows on goroutines and calls done on the main
// thread once all are in, or after timeout, so that a window that does not
// answer cannot hold up a switch; stills arriving later still reach the
// strip. A full capture is the size the window shows at, for a flight into
// the stage; the others are a card's size, which a window flying out shrinks
// into and a flight back in grows from.
func (m *media) capture(hs []winapi.HWND, full, preserveCard bool, timeout time.Duration, done func()) {
	m.captureInternal(hs, full, preserveCard, timeout, done, false, 0, winapi.Rect{}, false)
}

// captureForSwitch marks this as the authoritative still for the next flight.
// Unlike maintenance captures, a switch capture must replace an older,
// higher-resolution image when that image shows stale window content.
func (m *media) captureForSwitch(hs []winapi.HWND, timeout time.Duration, done func()) {
	m.captureInternal(hs, false, false, timeout, done, false, 0, winapi.Rect{}, true)
}

// captureActive is reserved for an explicit drag/card handoff. Background
// previews use capture(), which excludes HWNDs in an active native move loop.
func (m *media) captureActive(hs []winapi.HWND, full, preserveCard bool, timeout time.Duration, done func()) {
	m.captureInternal(hs, full, preserveCard, timeout, done, true, 0, winapi.Rect{}, false)
}

// captureAtHeight captures the full pre-drag frame at the snapshot's height,
// even if Windows has already normalized the live HWND for its native drag.
func (m *media) captureAtHeight(h winapi.HWND, height int, timeout time.Duration) {
	logWindowDragState(fmt.Sprintf("capture/pre-drag-request height=%d timeout=%s", height, timeout), h, time.Now(), nil)
	m.captureInternal([]winapi.HWND{h}, true, true, timeout, nil, true, height, winapi.Rect{}, false)
}

// captureMaximizedFrame accepts only a full-size maximized frame. Two
// consecutive PrintWindow results must have the expected dimensions and
// near-identical sampled pixels; transitional drag-restored frames and
// actively repainting content are rejected rather than replacing a good still.
func (m *media) captureMaximizedFrame(h winapi.HWND, frame winapi.Rect, timeout time.Duration, done func()) {
	logWindowDragState(fmt.Sprintf("capture/maximized-request frame=%+v timeout=%s", frame, timeout), h, time.Now(), nil)
	m.captureInternal([]winapi.HWND{h}, true, true, timeout, done, true, int(frame.H()), frame, false)
}

func (m *media) captureInternal(hs []winapi.HWND, full, preserveCard bool, timeout time.Duration, done func(), allowActive bool, heightOverride int, expectedFrame winapi.Rect, replaceFlight bool) {
	if !allowActive {
		hs = slices.DeleteFunc(slices.Clone(hs), func(h winapi.HWND) bool {
			return winapi.IsHung(h) || (m.skipActive != nil && m.skipActive(h))
		})
	}
	if len(hs) == 0 {
		if done != nil { done() }
		return
	}
	// Read here: the goroutines must not touch the media.
	full = full || m.full
	light, shoot := m.light, m.shoot
	if shoot == nil { shoot = winapi.Capture }
	debugf("capture %x full=%v", hs, full)
	var mu sync.Mutex
	var got []shot
	var wg sync.WaitGroup
	for _, h := range hs {
		m.captureSerial++
		seq := m.captureSerial
		m.captureSeq[h] = seq
		m.pending[h] = true
		m.tried[h] = time.Now()
		if heightOverride > 0 { logWindowDragState(fmt.Sprintf("capture/native-start seq=%d height=%d", seq, heightOverride), h, time.Now(), nil) }
		height := cardStillHeight
		if full {
			height = stillHeight(h, light)
			if heightOverride > 0 {
				height = heightOverride
			}
		}
		wg.Add(1)
		go func(h winapi.HWND, seq uint64, height int) {
			defer wg.Done()
			m.sem <- struct{}{}
			var img *image.RGBA
			if expectedFrame.Empty() {
				img = shoot(h, height)
			} else {
				img = captureStableMaximizedFrame(h, expectedFrame, height)
			}
			<-m.sem
			card := img
			if img != nil && img.Rect.Dy() > cardStillHeight {
				card = shrink(img, cardStillHeight)
			}
			mu.Lock()
			got = append(got, shot{h: h, seq: seq, img: img, card: card})
			mu.Unlock()
		}(h, seq, height)
	}
	drain := func() []shot {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	go func() {
		select {
		case <-finished:
		case <-time.After(timeout):
		}
		first := drain()
		post(func() {
			m.take(first, preserveCard, replaceFlight)
			if done != nil {
				done()
			}
		})
		<-finished
		if late := drain(); len(late) > 0 {
			post(func() { m.take(late, preserveCard, replaceFlight) })
		}
	}()
}

// captureStableMaximizedFrame rejects screenshots taken while Windows is
// still exposing the drag-restored normal rectangle or while the app is
// repainting the maximized surface. It samples pixels instead of requiring
// byte-for-byte equality, so small caret/blink changes do not invalidate it.
func captureStableMaximizedFrame(h winapi.HWND, expected winapi.Rect, maxHeight int) *image.RGBA {
	const attempts = 4
	const tolerance int32 = 3
	matchesSize := func(img *image.RGBA) bool {
		if img == nil { return false }
		b := img.Bounds()
		return maximizedCaptureAbs32(int32(b.Dx())-expected.W()) <= tolerance &&
			maximizedCaptureAbs32(int32(b.Dy())-min(expected.H(), int32(maxHeight))) <= tolerance
	}
	stable := func(a, b *image.RGBA) bool {
		if !matchesSize(a) || !matchesSize(b) || len(a.Pix) != len(b.Pix) { return false }
		changed, samples := 0, 0
		step := max(4, len(a.Pix)/4096)
		for i := 0; i+2 < len(a.Pix); i += step {
			samples++
			if maximizedCaptureAbsInt(int(a.Pix[i])-int(b.Pix[i])) > 12 ||
				maximizedCaptureAbsInt(int(a.Pix[i+1])-int(b.Pix[i+1])) > 12 ||
				maximizedCaptureAbsInt(int(a.Pix[i+2])-int(b.Pix[i+2])) > 12 {
				changed++
			}
		}
		return samples > 0 && float64(changed)/float64(samples) <= 0.025
	}
	var previous *image.RGBA
	stablePairs := 0
	for i := 0; i < attempts; i++ {
		winapi.DwmFlush()
		current := winapi.Capture(h, maxHeight)
		if !matchesSize(current) {
			previous = nil
			stablePairs = 0
			if i+1 < attempts {
				time.Sleep(100 * time.Millisecond)
			}
			continue
		}
		if previous != nil && stable(previous, current) {
			stablePairs++
			if stablePairs >= 2 {
				return current
			}
		} else {
			stablePairs = 0
		}
		previous = current
		if i+1 < attempts {
			time.Sleep(100 * time.Millisecond)
		}
	}
	logWindowDragState("capture/maximized-rejected-unstable", h, time.Now(), nil)
	return nil
}

func maximizedCaptureAbs32(v int32) int32 { if v < 0 { return -v }; return v }
func maximizedCaptureAbsInt(v int) int { if v < 0 { return -v }; return v }

// take keeps captured pictures as bitmaps. Main thread.
// preferExistingFlight keeps a higher-resolution flight image when a
// lower-resolution maintenance capture arrives later.
func preferExistingFlight(existingW, existingH, incomingW, incomingH int) bool {
	return existingW > 0 && existingH > 0 && incomingW > 0 && incomingH > 0 &&
		existingW*existingH > incomingW*incomingH
}

func keepExistingMaximizedFlight(maximized, replaceFlight bool, existingW, existingH, incomingW, incomingH int) bool {
	return maximized && !replaceFlight && preferExistingFlight(existingW, existingH, incomingW, incomingH)
}

func (m *media) take(shots []shot, preserveCard, replaceFlight bool) {
	for _, s := range shots {
		// A click may request a fresh still while a hover preview is still
		// being captured. Ignore the older result, even if it arrives last.
		if m.captureSeq[s.h] != s.seq {
			continue
		}
		delete(m.pending, s.h)
		if s.img == nil {
			logWindowDragState("capture/result=nil", s.h, time.Now(), nil)
			m.notifyReady(s.h)
			continue
		}
		st := m.stills[s.h]
		if st == nil {
			st = &still{}
			m.stills[s.h] = st
		}
		// A parked maximized HWND is periodically captured at card size.
		// Those maintenance captures must not replace the full-resolution
		// frame captured immediately before parking for its next return
		// flight. Keep the flight image and its timestamp, while still
		// allowing the card thumbnail below to refresh.
		existingW, existingH := 0, 0
		if st.fly != nil {
			existingW, existingH = st.fly.Size()
		}
		incomingW, incomingH := s.img.Bounds().Dx(), s.img.Bounds().Dy()
		keepMaximizedFlight := keepExistingMaximizedFlight(winapi.IsZoomed(s.h), replaceFlight, existingW, existingH, incomingW, incomingH)
		if !keepMaximizedFlight {
			m.flyBytes -= st.flyBytes
			st.flyBytes = 0
			// The flight's picture may be the card's one; a new one must not
			// take the card's bitmap over.
			if st.fly == st.card {
				st.fly = nil
			}
		}
		// Hover previews may fail for Explorer even when its earlier drag
		// capture produced a usable card image. Keep that known-good image;
		// the new full-size still can still serve a later flight.
		if !preserveCard || st.card == nil {
			put(&st.card, s.card)
		}
		if !keepMaximizedFlight {
			if s.card == s.img {
				st.fly = st.card
			} else {
				put(&st.fly, s.img)
				// put() stores this exact image, so its dimensions are already
				// known from incomingW/incomingH; avoid querying the bitmap again.
				st.flyBytes = incomingW * incomingH * 4
			}
			m.flyBytes += st.flyBytes
			st.at = time.Now()
		}
		if w, h := s.img.Bounds().Dx(), s.img.Bounds().Dy(); w > 0 && h > 0 { logWindowDragState(fmt.Sprintf("capture/result size=%dx%d seq=%d", w, h, s.seq), s.h, time.Now(), nil) }
		// Right away, so that a batch of captures never holds more than
		// the budget at once.
		m.trim()
		m.notifyReady(s.h)
	}
}

func (m *media) whenReady(h winapi.HWND, done func()) {
	if st := m.stills[h]; st != nil && st.fly != nil && !m.pending[h] {
		done()
		return
	}
	if m.pending[h] {
		m.readyWaiters[h] = append(m.readyWaiters[h], done)
		return
	}
	done()
}

func (m *media) notifyReady(h winapi.HWND) {
	waiters := m.readyWaiters[h]
	delete(m.readyWaiters, h)
	for _, done := range waiters {
		if done != nil {
			done()
		}
	}
}

// put gives *bmp the picture, reusing the bitmap when it is the right size.
func put(bmp **ui.Bitmap, img *image.RGBA) {
	if *bmp != nil {
		if w, h := (*bmp).Size(); w == img.Rect.Dx() && h == img.Rect.Dy() {
			(*bmp).Update(img)
			return
		}
	}
	*bmp = ui.NewBitmap(img)
}

// shrink returns img scaled down to height pixels tall.
func shrink(img *image.RGBA, height int) *image.RGBA {
	w := max(1, int(float64(img.Rect.Dx())*float64(height)/float64(img.Rect.Dy())))
	small := image.NewRGBA(image.Rect(0, 0, w, height))
	xdraw.ApproxBiLinear.Scale(small, small.Rect, img, img.Rect, xdraw.Over, nil)
	return small
}

// trim drops the flight pictures used longest ago once they take more
// memory than the budget allows; those windows fly to the stage at their
// card's size, which is less sharp.
func (m *media) trim() {
	if m.flyBytes <= m.budget {
		return
	}
	// Find eviction candidates once. Repeatedly scanning the whole map for
	// each evicted still becomes quadratic when a large capture batch pushes
	// the cache well over budget.
	oldestFirst := make([]*still, 0, len(m.stills))
	for _, st := range m.stills {
		if st.flyBytes > 0 {
			oldestFirst = append(oldestFirst, st)
		}
	}
	sort.Slice(oldestFirst, func(i, j int) bool {
		return oldestFirst[i].at.Before(oldestFirst[j].at)
	})
	for _, st := range oldestFirst {
		if m.flyBytes <= m.budget {
			break
		}
		st.fly = st.card
		m.flyBytes -= st.flyBytes
		st.flyBytes = 0
	}
}

// forget drops what is kept of windows that are gone.
func (m *media) forget(alive map[winapi.HWND]bool) {
	for h, st := range m.stills {
		if !alive[h] {
			m.flyBytes -= st.flyBytes
			delete(m.stills, h)
			delete(m.captureSeq, h)
			delete(m.pending, h)
			m.notifyReady(h)
		}
	}
	for h := range m.tried {
		if !alive[h] {
			delete(m.tried, h)
		}
	}
	for h := range m.pending {
		if !alive[h] {
			delete(m.pending, h)
			delete(m.captureSeq, h)
			m.notifyReady(h)
		}
	}
}

// icon returns the icon of an app, loading it on first use. Main thread:
// the shell draws icons there, in a few milliseconds each.
func (m *media) iconKey(w catalog.Window) string {
	if w.Program!="" { return w.Program }
	return w.App
}

func (m *media) icon(w catalog.Window) *ui.Bitmap {
	key:=m.iconKey(w)
	if b,ok:=m.icons[key];ok { return b }
	var img *image.NRGBA
	// Packaged apps keep their icons among package assets, not in the EXE.
	// A suspended UWP frame may have no hosted process, so read its window ID.
	id:=""
	if w.PID!=0 { id=winapi.PackageAppID(w.PID) }
	if id==""&&w.PID!=0&&w.Exe==""&&w.HWND!=0&&winapi.IsWindow(w.HWND) {
		id=winapi.WindowAppID(w.HWND)
	}
	if id!="" { img=shellIcon(`shell:AppsFolder\`+id) }
	if img==nil&&w.Exe!="" {
		img=winapi.FileIcon(w.Exe,256)
		if img==nil { img=shellIcon(w.Exe) }
	}
	if img==nil { img=winapi.WindowIcon(w.HWND) }
	var b *ui.Bitmap
	if img!=nil {
		trimmed:=trimShellIcon(img)
		b=ui.NewBitmap(trimmed)
		m.iconShadows[key]=ui.NewBitmap(iconShadow(trimmed))
	}
	m.icons[key]=b
	return b
}

// shellIcon returns the icon Explorer shows for a file or shell item at
// 256 pixels, or nil.
func shellIcon(path string) *image.NRGBA {
	data,err:=mygo.Shell.FileIcon(path,256)
	if err!=nil { return nil }
	d,err:=png.Decode(bytes.NewReader(data))
	if err!=nil { return nil }
	return trimShellIcon(toNRGBA(d))
}
