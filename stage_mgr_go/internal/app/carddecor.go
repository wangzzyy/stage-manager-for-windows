package app

import "github.com/egoist/mygo/ui"

type cardDecorationIcon struct {
	bitmap     *ui.Bitmap
	shadow     *ui.Bitmap
	rect       ui.Rect
	shadowRect ui.Rect
}

type cardDecoration struct {
	opacity float32
	icons    []cardDecorationIcon
}

// decorationRect maps an icon rectangle through the flat-card transforms.
// This path is used only when inward rotation is zero.
func (s *strip) decorationRect(box, r ui.Rect, translateX, translateY, scale, originX, originY, lift, verticalCompensation float32) ui.Rect {
	localX := originX*box.W + (r.X-originX*box.W)*lift
	localY := -verticalCompensation + originY*box.H + (r.Y-originY*box.H)*lift
	return ui.Rect{
		X: box.X + s.viewOffsetX + box.W/2 + translateX + (localX-box.W/2)*scale,
		Y: box.Y + box.H/2 + translateY + (localY-box.H/2)*scale,
		W: r.W * lift * scale,
		H: r.H * lift * scale,
	}
}

// decorView draws only app icons and their shadows in a transparent owned
// window above the strip, leaving every other card decoration in the strip.
func (s *strip) decorView(c *ui.Context) {
	c.Root().Background(ui.Transparent)
	for i, d := range s.decorations {
		layer := ui.Box(c.Key(i)).Absolute().Left(0).Top(0).
			Size(float32(s.a.settings.Width), 400).Opacity(d.opacity).PassThrough()
		layer.Children(func() {
			for j := len(d.icons) - 1; j >= 0; j-- {
				icon := d.icons[j]
				if icon.shadow != nil {
					ui.Image(c.Key(struct{ Card, Index int; Shadow bool }{i, j, true}), icon.shadow).
						Absolute().Left(icon.shadowRect.X).Top(icon.shadowRect.Y).
						Size(icon.shadowRect.W, icon.shadowRect.H).PassThrough()
				}
				ui.Image(c.Key(struct{ Card, Index int; Shadow bool }{i, j, false}), icon.bitmap).
					Absolute().Left(icon.rect.X).Top(icon.rect.Y).
					Size(icon.rect.W, icon.rect.H).PassThrough()
			}
		})
	}
}
