package device

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/keckxde/loupedeck-commander-go/pkg/config"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// cachedIconEntry stores a decoded icon image alongside its file metadata for
// mtime-and-size cache invalidation.
type cachedIconEntry struct {
	img   image.Image
	mtime time.Time
	size  int64
}

// scaledIconKey uniquely identifies a cached bilinear-scaled RGBA image by
// source image reference and target pixel dimensions.
type scaledIconKey struct {
	src image.Image
	w   int
	h   int
}

var (
	iconCacheMu   sync.RWMutex
	iconCache     = make(map[string]cachedIconEntry)
	scaledCacheMu sync.RWMutex
	scaledCache   = make(map[scaledIconKey]*image.RGBA)
	fastPNGEnc    = &png.Encoder{CompressionLevel: png.BestSpeed}

	fontOnce    sync.Once
	regularFont *opentype.Font
	boldFont    *opentype.Font
	faceCacheMu sync.Mutex
	faceCache   = make(map[string]font.Face)
	fontSizeRe  = regexp.MustCompile(`(\d+(?:\.\d+)?)px`)
	rgbNumsRe   = regexp.MustCompile(`\d+`)
)

// initFonts lazily parses the embedded Go Regular and Go Bold TrueType fonts
// once per process.
func initFonts() {
	fontOnce.Do(func() {
		regularFont, _ = opentype.Parse(goregular.TTF)
		boldFont, _ = opentype.Parse(gobold.TTF)
	})
}

// getFontFace parses a CSS-like font specification (e.g., "bold 15px Arial") and
// returns a cached OpenType font.Face along with the resolved pixel size.
// Returns (nil, size) if font parsing or face creation fails.
func getFontFace(fontSpec string) (font.Face, float64) {
	initFonts()
	size := 15.0
	if m := fontSizeRe.FindStringSubmatch(fontSpec); len(m) >= 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
			size = v
		}
	}
	isBold := strings.Contains(strings.ToLower(fontSpec), "bold")
	cacheKey := strconv.FormatBool(isBold) + ":" + strconv.FormatFloat(size, 'f', 1, 64)

	faceCacheMu.Lock()
	defer faceCacheMu.Unlock()
	if f, ok := faceCache[cacheKey]; ok {
		return f, size
	}
	ttf := regularFont
	if isBold && boldFont != nil {
		ttf = boldFont
	}
	if ttf == nil {
		return nil, size
	}
	face, err := opentype.NewFace(ttf, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, size
	}
	faceCache[cacheKey] = face
	return face, size
}

// LoadCachedImage decodes an image (PNG, JPEG, or GIF) from filePath and caches
// the result in memory, invalidating the cache entry if the file's modification
// time or byte size changes.
func LoadCachedImage(filePath string) (image.Image, error) {
	stat, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}

	iconCacheMu.RLock()
	cached, exists := iconCache[filePath]
	iconCacheMu.RUnlock()
	if exists && cached.mtime.Equal(stat.ModTime()) && cached.size == stat.Size() {
		return cached.img, nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}

	iconCacheMu.Lock()
	iconCache[filePath] = cachedIconEntry{
		img:   img,
		mtime: stat.ModTime(),
		size:  stat.Size(),
	}
	iconCacheMu.Unlock()
	return img, nil
}

// Canvas represents an off-screen RGBA pixel surface used to render device screens.
type Canvas struct {
	Width  int
	Height int
	Img    *image.RGBA
}

// NewCanvas allocates a new Canvas of the given pixel width and height.
func NewCanvas(width, height int) *Canvas {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	return &Canvas{
		Width:  width,
		Height: height,
		Img:    img,
	}
}

// GetContext2D returns a new Context2D bound to the Canvas with default
// HTML5-style fill, font, alignment, and compositing properties.
func (c *Canvas) GetContext2D() *Context2D {
	return &Context2D{
		Canvas:                   c,
		FillStyle:                "#000000",
		Font:                     "15px Arial",
		TextAlign:                "left",
		TextBaseline:             "alphabetic",
		GlobalCompositeOperation: "source-over",
	}
}

// ToPNGBytes encodes the Canvas RGBA image into fast-compressed PNG bytes.
func (c *Canvas) ToPNGBytes() ([]byte, error) {
	var buf bytes.Buffer
	if err := fastPNGEnc.Encode(&buf, c.Img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ToDataURL encodes the Canvas as a base64-encoded PNG data URL, returning an
// empty string if PNG encoding fails.
func (c *Canvas) ToDataURL() string {
	b, err := c.ToPNGBytes()
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}

// ToRGB565 converts the Canvas RGBA pixels into packed RGB565 bytes using the
// specified endianness (big-endian if bigEndian is true, little-endian otherwise).
func (c *Canvas) ToRGB565(bigEndian bool) []byte {
	return Rgba2Rgb565(c.Img.Pix, c.Width*c.Height, bigEndian)
}

// contextState stores a snapshot of Context2D styling attributes for Save/Restore.
type contextState struct {
	FillStyle                string
	Font                     string
	FontSize                 float64
	FontWeight               string
	TextAlign                string
	TextBaseline             string
	TextRotation             int
	TextOutlineColor         string
	TextOutlineWidth         int
	GlobalCompositeOperation string
}

// Context2D provides an HTML5 Canvas 2D-like drawing API for rendering solid
// rectangles, scaled images, and aligned text onto a Canvas.
type Context2D struct {
	Canvas    *Canvas
	FillStyle string
	Font      string
	// FontSize overrides the pixel size parsed from Font when > 0.
	FontSize float64
	// FontWeight ("bold" or "normal", case-insensitive) overrides bold detection from Font when non-empty.
	FontWeight   string
	TextAlign    string
	TextBaseline string
	// TextRotation specifies clockwise text rotation in degrees (supported: 0, 90, -90, 180, 270).
	TextRotation int
	// TextOutlineColor specifies an optional #RRGGBB stroke/outline color drawn behind glyphs.
	TextOutlineColor string
	// TextOutlineWidth specifies an optional outline radius in pixels (0..5; defaults to 1 when TextOutlineColor is set and <= 0).
	TextOutlineWidth         int
	GlobalCompositeOperation string
	stack                    []contextState
}

// Save pushes the current Context2D styling attributes onto the state stack.
func (ctx *Context2D) Save() {
	ctx.stack = append(ctx.stack, contextState{
		FillStyle:                ctx.FillStyle,
		Font:                     ctx.Font,
		FontSize:                 ctx.FontSize,
		FontWeight:               ctx.FontWeight,
		TextAlign:                ctx.TextAlign,
		TextBaseline:             ctx.TextBaseline,
		TextRotation:             ctx.TextRotation,
		TextOutlineColor:         ctx.TextOutlineColor,
		TextOutlineWidth:         ctx.TextOutlineWidth,
		GlobalCompositeOperation: ctx.GlobalCompositeOperation,
	})
}

// Restore pops the most recently saved styling attributes from the state stack,
// or does nothing if the stack is empty.
func (ctx *Context2D) Restore() {
	if len(ctx.stack) == 0 {
		return
	}
	top := ctx.stack[len(ctx.stack)-1]
	ctx.stack = ctx.stack[:len(ctx.stack)-1]
	ctx.FillStyle = top.FillStyle
	ctx.Font = top.Font
	ctx.FontSize = top.FontSize
	ctx.FontWeight = top.FontWeight
	ctx.TextAlign = top.TextAlign
	ctx.TextBaseline = top.TextBaseline
	ctx.TextRotation = top.TextRotation
	ctx.TextOutlineColor = top.TextOutlineColor
	ctx.TextOutlineWidth = top.TextOutlineWidth
	ctx.GlobalCompositeOperation = top.GlobalCompositeOperation
}

// FillRect fills the rectangle at (x, y) with dimensions (width, height) using
// the current FillStyle color, clipped to the Canvas bounds.
func (ctx *Context2D) FillRect(x, y, width, height float64) {
	r, g, b := config.ColorToRGBBytes(ctx.FillStyle)
	col := color.RGBA{R: r, G: g, B: b, A: 255}
	rect := image.Rect(int(x), int(y), int(x+width), int(y+height)).Intersect(ctx.Canvas.Img.Bounds())
	if rect.Empty() {
		return
	}
	draw.Draw(ctx.Canvas.Img, rect, &image.Uniform{C: col}, image.Point{}, draw.Src)
}

// isValidCanvasColor reports whether colorStr is a valid #RRGGBB hex color or
// rgb(...)/rgba(...) CSS color supported by config.ColorToRGBBytes.
func isValidCanvasColor(colorStr string) bool {
	s := strings.TrimSpace(colorStr)
	if config.IsValidHexColor(s) {
		return true
	}
	if strings.HasPrefix(strings.ToLower(s), "rgb") {
		return len(rgbNumsRe.FindAllString(s, 3)) >= 3
	}
	return false
}

// FillCircle draws a filled circle centered at (cx, cy) with the given radius
// using ctx.FillStyle, clamped to the Canvas bounds. If radius <= 0 or the
// color is invalid, FillCircle is a no-op.
func (ctx *Context2D) FillCircle(cx, cy, radius float64) {
	if ctx == nil || ctx.Canvas == nil || ctx.Canvas.Img == nil || radius <= 0 || !isValidCanvasColor(ctx.FillStyle) {
		return
	}
	r, g, b := config.ColorToRGBBytes(ctx.FillStyle)
	col := color.RGBA{R: r, G: g, B: b, A: 255}
	bounds := ctx.Canvas.Img.Bounds()
	if bounds.Empty() {
		return
	}

	minX := int(math.Floor(cx - radius))
	maxX := int(math.Ceil(cx + radius))
	minY := int(math.Floor(cy - radius))
	maxY := int(math.Ceil(cy + radius))

	if minX < bounds.Min.X {
		minX = bounds.Min.X
	}
	if maxX >= bounds.Max.X {
		maxX = bounds.Max.X - 1
	}
	if minY < bounds.Min.Y {
		minY = bounds.Min.Y
	}
	if maxY >= bounds.Max.Y {
		maxY = bounds.Max.Y - 1
	}
	if minX > maxX || minY > maxY {
		return
	}

	r2 := radius * radius
	for py := minY; py <= maxY; py++ {
		dy := float64(py) - cy
		dy2 := dy * dy
		for px := minX; px <= maxX; px++ {
			dx := float64(px) - cx
			if dx*dx+dy2 <= r2 {
				ctx.Canvas.Img.SetRGBA(px, py, col)
			}
		}
	}
}

// StrokeRect draws a rectangular border of thickness strokeWidth inside
// (x, y, width, height) using the current FillStyle color, clipped to the Canvas bounds.
func (ctx *Context2D) StrokeRect(x, y, width, height float64, strokeWidth int) {
	if strokeWidth <= 0 || width <= 0 || height <= 0 {
		return
	}
	r, g, b := config.ColorToRGBBytes(ctx.FillStyle)
	col := color.RGBA{R: r, G: g, B: b, A: 255}
	bounds := ctx.Canvas.Img.Bounds()
	x1, y1 := int(x), int(y)
	x2, y2 := int(x+width), int(y+height)
	if x2 <= x1 || y2 <= y1 {
		return
	}

	topBottomY := y1 + strokeWidth
	if topBottomY > y2 {
		topBottomY = y2
	}
	bottomTopY := y2 - strokeWidth
	if bottomTopY < y1 {
		bottomTopY = y1
	}
	leftRightX := x1 + strokeWidth
	if leftRightX > x2 {
		leftRightX = x2
	}
	rightLeftX := x2 - strokeWidth
	if rightLeftX < x1 {
		rightLeftX = x1
	}

	strips := []image.Rectangle{
		image.Rect(x1, y1, x2, topBottomY),
		image.Rect(x1, bottomTopY, x2, y2),
		image.Rect(x1, y1, leftRightX, y2),
		image.Rect(rightLeftX, y1, x2, y2),
	}
	src := &image.Uniform{C: col}
	for _, strip := range strips {
		rect := strip.Intersect(bounds)
		if !rect.Empty() {
			draw.Draw(ctx.Canvas.Img, rect, src, image.Point{}, draw.Src)
		}
	}
}

// DrawImage scales src to (dw, dh) using bilinear interpolation (caching the
// scaled RGBA result) and alpha-composites it onto the Canvas at (dx, dy).
func (ctx *Context2D) DrawImage(src image.Image, dx, dy, dw, dh float64) {
	if src == nil {
		return
	}
	dstRect := image.Rect(int(dx), int(dy), int(dx+dw), int(dy+dh))
	if dstRect.Empty() {
		return
	}
	tw := dstRect.Dx()
	th := dstRect.Dy()
	key := scaledIconKey{src: src, w: tw, h: th}

	scaledCacheMu.RLock()
	scaled, ok := scaledCache[key]
	scaledCacheMu.RUnlock()

	if !ok {
		scaled = image.NewRGBA(image.Rect(0, 0, tw, th))
		xdraw.BiLinear.Scale(scaled, scaled.Bounds(), src, src.Bounds(), draw.Src, nil)
		scaledCacheMu.Lock()
		scaledCache[key] = scaled
		scaledCacheMu.Unlock()
	}

	draw.Draw(ctx.Canvas.Img, dstRect, scaled, image.Point{}, draw.Over)
}

// rotateRGBA returns a pixel-exact copy of src rotated clockwise by rot
// degrees (supported values: 90, 180, 270).
func rotateRGBA(src *image.RGBA, rot int) *image.RGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	var rotW, rotH int
	switch rot {
	case 90, 270:
		rotW, rotH = srcH, srcW
	case 180:
		rotW, rotH = srcW, srcH
	default:
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, rotW, rotH))
	for sy := 0; sy < srcH; sy++ {
		for sx := 0; sx < srcW; sx++ {
			var dx, dy int
			switch rot {
			case 90:
				dx = srcH - 1 - sy
				dy = sx
			case 270:
				dx = sy
				dy = srcW - 1 - sx
			case 180:
				dx = srcW - 1 - sx
				dy = srcH - 1 - sy
			}
			srcOff := src.PixOffset(sx, sy)
			dstOff := dst.PixOffset(dx, dy)
			copy(dst.Pix[dstOff:dstOff+4], src.Pix[srcOff:srcOff+4])
		}
	}
	return dst
}

// drawStringWithOutline renders text onto dst at (x, y), optionally drawing an
// outline behind glyphs at all circular integer offsets within outlineWidth.
func drawStringWithOutline(dst *image.RGBA, face font.Face, text string, x, y int, fillCol color.RGBA, outlineCol *color.RGBA, outlineWidth int) {
	if outlineCol != nil && outlineWidth > 0 {
		outlineSrc := image.NewUniform(*outlineCol)
		r2 := outlineWidth * outlineWidth
		for dy := -outlineWidth; dy <= outlineWidth; dy++ {
			for dx := -outlineWidth; dx <= outlineWidth; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				if dx*dx+dy*dy <= r2 {
					d := &font.Drawer{
						Dst:  dst,
						Src:  outlineSrc,
						Face: face,
						Dot:  fixed.P(x+dx, y+dy),
					}
					d.DrawString(text)
				}
			}
		}
	}
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(fillCol),
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

// FillText renders text at (x, y) using the current Font, FontSize, FontWeight,
// FillStyle, TextAlign, TextBaseline, TextRotation, and TextOutline* properties.
func (ctx *Context2D) FillText(text string, x, y float64) {
	if text == "" {
		return
	}
	faceCacheMu.Lock()
	defer faceCacheMu.Unlock()

	initFonts()
	size := 15.0
	if m := fontSizeRe.FindStringSubmatch(ctx.Font); len(m) >= 2 {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v > 0 {
			size = v
		}
	}
	if ctx.FontSize > 0 {
		size = ctx.FontSize
	}
	isBold := strings.Contains(strings.ToLower(ctx.Font), "bold")
	if fw := strings.ToLower(strings.TrimSpace(ctx.FontWeight)); fw == "bold" {
		isBold = true
	} else if fw == "normal" {
		isBold = false
	}
	cacheKey := strconv.FormatBool(isBold) + ":" + strconv.FormatFloat(size, 'f', 1, 64)
	face, ok := faceCache[cacheKey]
	if !ok {
		ttf := regularFont
		if isBold && boldFont != nil {
			ttf = boldFont
		}
		if ttf == nil {
			return
		}
		var err error
		face, err = opentype.NewFace(ttf, &opentype.FaceOptions{
			Size:    size,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			return
		}
		faceCache[cacheKey] = face
	}

	r, g, b := config.ColorToRGBBytes(ctx.FillStyle)
	col := color.RGBA{R: r, G: g, B: b, A: 255}

	var outlineCol *color.RGBA
	outlineWidth := ctx.TextOutlineWidth
	if outlineWidth > 5 {
		outlineWidth = 5
	} else if outlineWidth < 0 {
		outlineWidth = 0
	}
	if strings.TrimSpace(ctx.TextOutlineColor) != "" {
		or, og, ob := config.ColorToRGBBytes(ctx.TextOutlineColor)
		oc := color.RGBA{R: or, G: og, B: ob, A: 255}
		outlineCol = &oc
		if outlineWidth <= 0 {
			outlineWidth = 1
		}
	}

	lines := strings.Split(text, "\n")
	metrics := face.Metrics()
	ascent := float64(metrics.Ascent.Round())
	descent := float64(metrics.Descent.Round())
	lineHeight := math.Ceil(ascent + descent + 2)
	totalHeight := float64(len(lines)-1) * lineHeight

	align := strings.ToLower(ctx.TextAlign)

	rot := ((ctx.TextRotation % 360) + 360) % 360
	if rot == 90 || rot == 180 || rot == 270 {
		lineWidths := make([]float64, len(lines))
		maxLineW := 0.0
		for i, line := range lines {
			if line == "" {
				continue
			}
			adv := font.MeasureString(face, line)
			lw := float64(adv) / 64.0
			lineWidths[i] = lw
			if lw > maxLineW {
				maxLineW = lw
			}
		}

		pad := 2
		if outlineCol != nil && outlineWidth > 0 {
			pad += outlineWidth
		}
		bufW := int(math.Ceil(maxLineW)) + 2*pad
		bufH := int(math.Ceil(ascent+descent+float64(len(lines)-1)*lineHeight)) + 2*pad
		if bufW <= 0 || bufH <= 0 {
			return
		}

		tmp := image.NewRGBA(image.Rect(0, 0, bufW, bufH))
		for i, line := range lines {
			if line == "" {
				continue
			}
			lw := lineWidths[i]
			drawX := float64(pad)
			switch align {
			case "center":
				drawX = (float64(bufW) - lw) / 2.0
			case "right", "end":
				drawX = float64(bufW) - float64(pad) - lw
			}
			drawY := float64(pad) + ascent + float64(i)*lineHeight
			drawStringWithOutline(tmp, face, line, int(math.Round(drawX)), int(math.Round(drawY)), col, outlineCol, outlineWidth)
		}

		rotImg := rotateRGBA(tmp, rot)
		rotW := rotImg.Bounds().Dx()
		rotH := rotImg.Bounds().Dy()

		dstX := int(math.Round(x))
		switch align {
		case "center":
			dstX = int(math.Round(x - float64(rotW)/2.0))
		case "right", "end":
			dstX = int(math.Round(x - float64(rotW)))
		}

		dstY := int(math.Round(y - float64(rotH)/2.0))
		switch strings.ToLower(ctx.TextBaseline) {
		case "top", "hanging":
			dstY = int(math.Round(y))
		case "middle":
			dstY = int(math.Round(y - float64(rotH)/2.0))
		case "bottom", "ideographic":
			dstY = int(math.Round(y - float64(rotH)))
		}

		draw.Draw(ctx.Canvas.Img, image.Rect(dstX, dstY, dstX+rotW, dstY+rotH), rotImg, image.Point{}, draw.Over)
		return
	}

	startY := y
	switch strings.ToLower(ctx.TextBaseline) {
	case "top", "hanging":
		startY = y + ascent
	case "middle":
		startY = y + (ascent-descent)/2.0 - totalHeight/2.0
	case "bottom", "ideographic":
		startY = y - descent - totalHeight
	}

	for i, line := range lines {
		if line == "" {
			continue
		}
		adv := font.MeasureString(face, line)
		textWidth := float64(adv.Round())
		drawX := x
		switch align {
		case "center":
			drawX = x - textWidth/2.0
		case "right", "end":
			drawX = x - textWidth
		}
		drawY := startY + float64(i)*lineHeight
		drawStringWithOutline(ctx.Canvas.Img, face, line, int(drawX), int(drawY), col, outlineCol, outlineWidth)
	}
}
