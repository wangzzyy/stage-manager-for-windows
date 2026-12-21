package app

import (
	"image"
	"image/color"
	"testing"
)

// tile draws an opaque square of side n at (x, y) on a size by size tile,
// with the faint frame the shell draws around a small icon.
func tile(size, x, y, n int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < size; i++ {
		img.SetNRGBA(i, 0, color.NRGBA{255, 255, 255, 51})
		img.SetNRGBA(0, i, color.NRGBA{0, 0, 0, 77})
	}
	for j := y; j < y+n; j++ {
		for i := x; i < x+n; i++ {
			img.SetNRGBA(i, j, color.NRGBA{255, 0, 0, 255})
		}
	}
	return img
}

func TestTrimIcon(t *testing.T) {
	// Q-Dir from the shell: a 43 pixel icon in the middle of a 256 pixel
	// tile, inside its frame.
	if out := trimIcon(tile(256, 107, 107, 43)); out.Bounds() != image.Rect(0, 0, 43, 43) {
		t.Fatalf("the shell's tile trimmed to %v", out.Bounds())
	}
	out := trimIcon(tile(256, 20, 30, 200))
	if out.Bounds() != image.Rect(0, 0, 200, 200) {
		t.Fatalf("trimmed to %v", out.Bounds())
	}
	if a := out.NRGBAAt(0, 0).A; a != 255 {
		t.Fatalf("corner alpha %d, want the icon", a)
	}
	// A wide icon is centered in a square.
	img := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := 40; y < 60; y++ {
		for x := 10; x < 90; x++ {
			img.SetNRGBA(x, y, color.NRGBA{0, 0, 255, 255})
		}
	}
	out = trimIcon(img)
	if out.Bounds() != image.Rect(0, 0, 80, 80) || out.NRGBAAt(0, 30).A != 255 || out.NRGBAAt(0, 29).A != 0 {
		t.Fatalf("wide icon trimmed to %v", out.Bounds())
	}
	empty := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	if trimIcon(empty) != empty {
		t.Fatal("an empty icon changed")
	}
}

 
func TestTrimShellIconRemovesOpaqueNeutralTile(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 190, G: 190, B: 190, A: 255})
		}
	}
	for y := 96; y < 160; y++ {
		for x := 96; x < 160; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 90, B: 220, A: 255})
		}
	}
	out := trimShellIcon(img)
	if got := out.Bounds(); got != image.Rect(0, 0, 64, 64) {
		t.Fatalf("trimmed shell tile to %v, want 64x64 artwork", got)
	}
	if out.NRGBAAt(0, 0).A != 255 {
		t.Fatal("artwork became transparent")
	}
}

func TestTrimShellIconKeepsSolidGrayIcon(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 160, G: 160, B: 160, A: 255})
		}
	}
	if out := trimShellIcon(img); out != img {
		t.Fatalf("solid gray icon was changed to %v", out.Bounds())
	}
}

func TestTrimShellIconRemovesOpaqueColoredTile(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 35, G: 105, B: 190, A: 255})
		}
	}
	for y := 88; y < 168; y++ {
		for x := 104; x < 152; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 245, G: 245, B: 245, A: 255})
		}
	}
	out := trimShellIcon(img)
	if got := iconBounds(out); got != image.Rect(16, 0, 64, 80) {
		t.Fatalf("trimmed colored shell tile artwork to %v, want centered 48x80 artwork", got)
	}
}

func TestTrimShellIconKeepsSolidColoredIcon(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 35, G: 105, B: 190, A: 255})
		}
	}
	if out := trimShellIcon(img); out != img {
		t.Fatalf("solid colored icon was changed to %v", out.Bounds())
	}
}
