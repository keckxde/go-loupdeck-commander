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

// TestContext2DTextOutlineAndStrokeRect verifies TextOutlineColor/TextOutlineWidth
// (including Save/Restore and rotated text) and StrokeRect border rendering.
func TestContext2DTextOutlineAndStrokeRect(t *testing.T) {
	bg := color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 255}
	outline := color.RGBA{R: 0xff, G: 0x00, B: 0x00, A: 255}
	fill := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}

	// 1. Save/Restore preserves TextOutlineColor and TextOutlineWidth
	c := NewCanvas(120, 90)
	ctx := c.GetContext2D()
	ctx.TextOutlineColor = "#ff0000"
	ctx.TextOutlineWidth = 2
	ctx.Save()
	ctx.TextOutlineColor = "#00ff00"
	ctx.TextOutlineWidth = 4
	ctx.Restore()
	if ctx.TextOutlineColor != "#ff0000" || ctx.TextOutlineWidth != 2 {
		t.Fatalf("Restore() did not restore TextOutline fields: %+v", ctx)
	}

	// 2. Horizontal outlined text draws both outline and fill pixels, plus default width=1
	ctx.FillStyle = "#102030"
	ctx.FillRect(0, 0, 120, 90)
	ctx.FillStyle = "#ffffff"
	ctx.Font = "bold 24px Arial"
	ctx.TextAlign = "center"
	ctx.TextBaseline = "middle"
	ctx.TextOutlineColor = "#ff0000"
	ctx.TextOutlineWidth = 0 // should default to 1
	ctx.FillText("HI", 60, 45)

	outlineCount, fillCount := 0, 0
	for y := 0; y < 90; y++ {
		for x := 0; x < 120; x++ {
			px := c.Img.RGBAAt(x, y)
			if px == outline {
				outlineCount++
			} else if px == fill {
				fillCount++
			}
		}
	}
	if outlineCount == 0 || fillCount == 0 {
		t.Fatalf("expected both outline (%d) and fill (%d) pixels for horizontal text", outlineCount, fillCount)
	}

	// 3. Rotated outlined text (rot = -90) with width=2 is not clipped
	cRot := NewCanvas(60, 270)
	ctxRot := cRot.GetContext2D()
	ctxRot.FillStyle = "#102030"
	ctxRot.FillRect(0, 0, 60, 270)
	ctxRot.FillStyle = "#ffffff"
	ctxRot.FontSize = 24
	ctxRot.FontWeight = "bold"
	ctxRot.TextAlign = "center"
	ctxRot.TextBaseline = "middle"
	ctxRot.TextRotation = -90
	ctxRot.TextOutlineColor = "#ff0000"
	ctxRot.TextOutlineWidth = 2
	ctxRot.FillText("TEST", 30, 135)

	rotOutline, rotFill := 0, 0
	for y := 0; y < 270; y++ {
		for x := 0; x < 60; x++ {
			px := cRot.Img.RGBAAt(x, y)
			if px == outline {
				rotOutline++
			} else if px == fill {
				rotFill++
			}
		}
	}
	if rotOutline == 0 || rotFill == 0 {
		t.Fatalf("expected both outline (%d) and fill (%d) pixels for rotated text", rotOutline, rotFill)
	}

	// 4. StrokeRect draws border strips inside bounds and leaves interior untouched
	cBorder := NewCanvas(90, 90)
	ctxBorder := cBorder.GetContext2D()
	ctxBorder.FillStyle = "#102030"
	ctxBorder.FillRect(0, 0, 90, 90)
	ctxBorder.FillStyle = "#00ff00"
	ctxBorder.StrokeRect(10, 10, 40, 30, 3)

	green := color.RGBA{R: 0x00, G: 0xff, B: 0x00, A: 255}
	for _, pt := range [][2]int{{10, 10}, {49, 10}, {10, 39}, {49, 39}, {25, 12}, {12, 25}} {
		if got := cBorder.Img.RGBAAt(pt[0], pt[1]); got != green {
			t.Fatalf("expected border pixel %v to be green, got %+v", pt, got)
		}
	}
	for _, pt := range [][2]int{{13, 13}, {30, 25}, {9, 10}, {50, 10}} {
		if got := cBorder.Img.RGBAAt(pt[0], pt[1]); got != bg {
			t.Fatalf("expected non-border pixel %v to stay background, got %+v", pt, got)
		}
	}
}
