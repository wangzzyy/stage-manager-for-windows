//go:build windows

package parking

import (
	"fmt"
	"sync"
	"time"

	"github.com/e1roy/stage_manager_for_windows/internal/vdd"
	"github.com/e1roy/stage_manager_for_windows/internal/winapi"
)

const maxPooledDisplays = 8

type displayKey struct {
	Width, Height, Frequency, Orientation uint32
	DPI uint32
}

type pooledDisplay struct {
	Index int
	Device string // runtime-only; Windows may rename DISPLAYn after re-enumeration
	Monitor winapi.Monitor
	Key displayKey
	Users int
}

type displayPool struct {
	mu sync.Mutex
	driver *vdd.Service
	byKey map[displayKey]*pooledDisplay
	byIndex map[int]*pooledDisplay
}

func newDisplayPool(driver *vdd.Service) *displayPool {
	return &displayPool{driver: driver, byKey: map[displayKey]*pooledDisplay{}, byIndex: map[int]*pooledDisplay{}}
}

func keyForSource(source winapi.Monitor) (displayKey, error) {
	mode, err := winapi.CurrentDisplayMode(source.Device)
	if err != nil { return displayKey{}, err }
	return displayKey{Width: mode.Width, Height: mode.Height, Frequency: mode.Frequency, Orientation: mode.Orientation, DPI: source.DPI}, nil
}

// acquire returns a VDD whose physical mode and reported DPI match the
// source monitor. It never silently parks on a differently configured VDD.
func (p *displayPool) acquire(source winapi.Monitor) (*pooledDisplay, error) {
	key, err := keyForSource(source)
	if err != nil { return nil, err }
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.byKey[key]; d != nil {
		d.Users++
		return d, nil
	}
	if len(p.byIndex) >= maxPooledDisplays {
		return nil, fmt.Errorf("Parsec VDD pool limit (%d displays) reached", maxPooledDisplays)
	}

	before := map[string]bool{}
	for _, m := range winapi.ParsecMonitors() { before[m.Device] = true }
	indices := p.driver.DisplayIndices()
	idx, err := p.driver.AddDisplay()
	if err != nil { return nil, err }
	// Windows enumerates the child monitor asynchronously after IOCTL_ADD.
	var target winapi.Monitor
	deadline := time.Now().Add(5*time.Second)
	for time.Now().Before(deadline) {
		for _, m := range winapi.ParsecMonitors() {
			if !before[m.Device] { target = m; break }
		}
		if target.Device != "" { break }
		time.Sleep(50*time.Millisecond)
	}
	_ = indices
	if target.Device == "" {
		_ = p.driver.RemoveDisplay(idx)
		return nil, fmt.Errorf("Parsec VDD display %d was created but Windows did not enumerate its monitor", idx)
	}
	mode := winapi.DisplayMode{Width:key.Width, Height:key.Height, Frequency:key.Frequency, Orientation:key.Orientation}
	if err := winapi.SetDisplayMode(target.Device, mode); err != nil {
		_ = p.driver.RemoveDisplay(idx)
		return nil, err
	}
	// Refresh monitor metadata after the mode change and verify all dimensions.
	for _, m := range winapi.ParsecMonitors() {
		if m.Device == target.Device { target = m; break }
	}
	actual, err := winapi.CurrentDisplayMode(target.Device)
	if err != nil || actual.Width != key.Width || actual.Height != key.Height ||
		(key.Frequency > 0 && actual.Frequency != key.Frequency) || actual.Orientation != key.Orientation {
		_ = p.driver.RemoveDisplay(idx)
		if err != nil { return nil, fmt.Errorf("verify Parsec VDD display mode: %w", err) }
		return nil, fmt.Errorf("Parsec VDD mode mismatch: requested %dx%d@%d orientation=%d, got %dx%d@%d orientation=%d",
			key.Width, key.Height, key.Frequency, key.Orientation, actual.Width, actual.Height, actual.Frequency, actual.Orientation)
	}
	if target.DPI != key.DPI {
		_ = p.driver.RemoveDisplay(idx)
		return nil, fmt.Errorf("Parsec VDD DPI mismatch: source is %d DPI, virtual display is %d DPI; Windows display-mode API cannot set DPI scaling", key.DPI, target.DPI)
	}
	d := &pooledDisplay{Index:idx, Device:target.Device, Monitor:target, Key:key, Users:1}
	p.byKey[key], p.byIndex[idx] = d, d
	return d, nil
}

func (p *displayPool) release(index int) {
	if p == nil { return }
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.byIndex[index]
	if d == nil { return }
	if d.Users > 0 { d.Users-- }
	if d.Users != 0 { return }
	delete(p.byIndex, index)
	delete(p.byKey, d.Key)
	if err := p.driver.RemoveDisplay(index); err != nil {
		// Keep a zero-user entry so Close can retry rather than losing ownership.
		p.byIndex[index] = d
		p.byKey[d.Key] = d
	}
}

func (p *displayPool) close() error {
	if p == nil { return nil }
	p.mu.Lock()
	defer p.mu.Unlock()
	// The driver owns the complete index list; Close removes all displays
	// in reverse creation order, including any entry whose individual removal failed.
	p.byKey = map[displayKey]*pooledDisplay{}
	p.byIndex = map[int]*pooledDisplay{}
	return nil
}
