package device

import (
	"image"
	"image/color"
	"testing"
)

// nonBackgroundBounds returns the tight bounding box (minX, minY, maxX, maxY)
// and count of pixels in img that differ from bg.
func nonBackgroundBounds(img *image.RGBA, bg color.RGBA) (minX, minY, maxX, maxY, count int) {
	b := img.Bounds()
	minX, minY = b.Max.X, b.Max.Y
	maxX, maxY = -1, -1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y) != bg {
				count++
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	return minX, minY, maxX, maxY, count
}

// TestContext2DFillTextFormattingAndRotation verifies FontSize, FontWeight,
// Save/Restore, and TextRotation (-90, 90, 180) on a 60x270 canvas.
func TestContext2DFillTextFormattingAndRotation(t *testing.T) {
	bg := color.RGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 255}

	for _, rot := range []int{-90, 90, 180} {
		c := NewCanvas(60, 270)
		ctx := c.GetContext2D()
		ctx.FillStyle = "#0f172a"
		ctx.FillRect(0, 0, 60, 270)

		ctx.FillStyle = "#ffffff"
		ctx.Font = "12px Arial"
		ctx.FontSize = 28
		ctx.FontWeight = "bold"
		ctx.TextAlign = "center"
		ctx.TextBaseline = "middle"
		ctx.TextRotation = rot

		ctx.Save()
		ctx.FontSize = 10
		ctx.FontWeight = "normal"
		ctx.TextRotation = 0
		ctx.Restore()

		if ctx.FontSize != 28 || ctx.FontWeight != "bold" || ctx.TextRotation != rot {
			t.Fatalf("Restore() did not preserve FontSize/FontWeight/TextRotation: %+v", ctx)
		}

		ctx.FillText("POWER", 30, 135)

		minX, minY, maxX, maxY, count := nonBackgroundBounds(c.Img, bg)
		if count == 0 {
			t.Fatalf("rot=%d: expected non-background text pixels, got 0", rot)
		}
		w := maxX - minX + 1
		h := maxY - minY + 1

		if rot == -90 || rot == 90 {
			if h <= w {
				t.Fatalf("rot=%d: expected vertical bounding box height > width for \"POWER\", got w=%d h=%d", rot, w, h)
			}
		} else if rot == 180 {
			if w <= h {
				t.Fatalf("rot=%d: expected horizontal bounding box width > height for \"POWER\", got w=%d h=%d", rot, w, h)
			}
		}

		centerX := float64(minX+maxX) / 2.0
		centerY := float64(minY+maxY) / 2.0
		if centerX < 20 || centerX > 40 {
			t.Fatalf("rot=%d: expected text horizontally centered near x=30, got centerX=%.1f (minX=%d, maxX=%d)", rot, centerX, minX, maxX)
		}
		if centerY < 115 || centerY > 155 {
			t.Fatalf("rot=%d: expected text vertically centered near y=135, got centerY=%.1f (minY=%d, maxY=%d)", rot, centerY, minY, maxY)
		}
	}
}
