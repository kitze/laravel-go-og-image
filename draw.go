package ogimage

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// parseHexColor parses #RGB or #RRGGBB hex colors into color.RGBA.
func parseHexColor(raw string) (color.RGBA, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "#") {
		return color.RGBA{}, fmt.Errorf("ogimage: invalid hex color %q", raw)
	}
	hexPart := s[1:]
	switch len(hexPart) {
	case 3:
		r, err1 := strconv.ParseUint(string([]byte{hexPart[0], hexPart[0]}), 16, 8)
		g, err2 := strconv.ParseUint(string([]byte{hexPart[1], hexPart[1]}), 16, 8)
		b, err3 := strconv.ParseUint(string([]byte{hexPart[2], hexPart[2]}), 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return color.RGBA{}, fmt.Errorf("ogimage: invalid hex color %q", raw)
		}
		return color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}, nil
	case 6:
		v, err := strconv.ParseUint(hexPart, 16, 32)
		if err != nil {
			return color.RGBA{}, fmt.Errorf("ogimage: invalid hex color %q", raw)
		}
		return color.RGBA{
			R: uint8((v >> 16) & 0xFF),
			G: uint8((v >> 8) & 0xFF),
			B: uint8(v & 0xFF),
			A: 255,
		}, nil
	default:
		return color.RGBA{}, fmt.Errorf("ogimage: invalid hex color %q", raw)
	}
}

func mustHexColor(hex string) color.RGBA {
	c, err := parseHexColor(hex)
	if err != nil {
		panic(err)
	}
	return c
}

type gradStop struct {
	pos float64
	col color.RGBA
}

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.RGBA{
		R: uint8(math.Round(float64(a.R) + (float64(b.R)-float64(a.R))*t)),
		G: uint8(math.Round(float64(a.G) + (float64(b.G)-float64(a.G))*t)),
		B: uint8(math.Round(float64(a.B) + (float64(b.B)-float64(a.B))*t)),
		A: uint8(math.Round(float64(a.A) + (float64(b.A)-float64(a.A))*t)),
	}
}

func sampleStops(stops []gradStop, t float64) color.RGBA {
	if len(stops) == 0 {
		return color.RGBA{A: 255}
	}
	if t <= stops[0].pos {
		return stops[0].col
	}
	for i := 1; i < len(stops); i++ {
		if t <= stops[i].pos {
			span := stops[i].pos - stops[i-1].pos
			if span <= 0 {
				return stops[i].col
			}
			return lerpColor(stops[i-1].col, stops[i].col, (t-stops[i-1].pos)/span)
		}
	}
	return stops[len(stops)-1].col
}

// fillLinearGradient fills img with a diagonal linear gradient along (dx, dy).
// For CSS 135deg / "to bottom right", pass dx=1, dy=1.
func fillLinearGradient(img *image.RGBA, stops []gradStop, dx, dy float64) {
	b := img.Bounds()
	w := float64(b.Dx())
	h := float64(b.Dy())
	denom := math.Abs(dx)*w + math.Abs(dy)*h
	if denom == 0 {
		denom = 1
	}

	// Precompute a 1024-entry LUT for blazing-fast inner loops.
	var lut [1025]color.RGBA
	for i := 0; i <= 1024; i++ {
		lut[i] = sampleStops(stops, float64(i)/1024.0)
	}

	stride := img.Stride
	pix := img.Pix
	for y := 0; y < b.Dy(); y++ {
		rowOff := y * stride
		fy := float64(y) * dy
		for x := 0; x < b.Dx(); x++ {
			t := (float64(x)*dx + fy) / denom
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
			c := lut[int(t*1024)]
			off := rowOff + x*4
			pix[off] = c.R
			pix[off+1] = c.G
			pix[off+2] = c.B
			pix[off+3] = 255
		}
	}
}

// blendPixel alpha-composites (r,g,b) with alpha in [0,1] over img at (x,y).
func blendPixel(img *image.RGBA, x, y int, col color.RGBA, alpha float64) {
	if alpha <= 0 {
		return
	}
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if alpha > 1 {
		alpha = 1
	}
	off := (y-b.Min.Y)*img.Stride + (x-b.Min.X)*4
	inv := 1.0 - alpha
	img.Pix[off] = uint8(float64(col.R)*alpha + float64(img.Pix[off])*inv + 0.5)
	img.Pix[off+1] = uint8(float64(col.G)*alpha + float64(img.Pix[off+1])*inv + 0.5)
	img.Pix[off+2] = uint8(float64(col.B)*alpha + float64(img.Pix[off+2])*inv + 0.5)
	img.Pix[off+3] = 255
}

// drawRadialGlow blends a soft radial glow centered at (cx, cy) with radius r.
func drawRadialGlow(img *image.RGBA, cx, cy, radius float64, col color.RGBA, peakAlpha float64) {
	if radius <= 0 || peakAlpha <= 0 {
		return
	}
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(cx-radius)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+radius)))
	minY := max(b.Min.Y, int(math.Floor(cy-radius)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+radius)))
	r2 := radius * radius
	invR := 1.0 / radius
	stride := img.Stride
	pix := img.Pix
	cr, cg, cb := float64(col.R), float64(col.G), float64(col.B)

	for y := minY; y <= maxY; y++ {
		dy := float64(y) - cy
		dy2 := dy * dy
		rowOff := (y - b.Min.Y) * stride
		for x := minX; x <= maxX; x++ {
			dx := float64(x) - cx
			d2 := dx*dx + dy2
			if d2 >= r2 {
				continue
			}
			t := 1.0 - math.Sqrt(d2)*invR
			a := peakAlpha * t * t
			inv := 1.0 - a
			off := rowOff + (x-b.Min.X)*4
			pix[off] = uint8(cr*a + float64(pix[off])*inv + 0.5)
			pix[off+1] = uint8(cg*a + float64(pix[off+1])*inv + 0.5)
			pix[off+2] = uint8(cb*a + float64(pix[off+2])*inv + 0.5)
		}
	}
}

// drawHorizontalGradientRect fills a rectangle with a left-to-right gradient.
func drawHorizontalGradientRect(img *image.RGBA, x0, y0, x1, y1 int, left, right color.RGBA) {
	b := img.Bounds()
	x0 = max(b.Min.X, x0)
	y0 = max(b.Min.Y, y0)
	x1 = min(b.Max.X, x1)
	y1 = min(b.Max.Y, y1)
	w := float64(max(1, x1-x0))
	for x := x0; x < x1; x++ {
		c := lerpColor(left, right, float64(x-x0)/w)
		for y := y0; y < y1; y++ {
			off := (y-b.Min.Y)*img.Stride + (x-b.Min.X)*4
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = 255
		}
	}
}

// signedDistRoundedRect computes the signed distance to an axis-aligned rounded
// rectangle centered at (cx, cy) with half-extents (hx, hy) and corner radius r.
func signedDistRoundedRect(px, py, cx, cy, hx, hy, r float64) float64 {
	qx := math.Abs(px-cx) - (hx - r)
	qy := math.Abs(py-cy) - (hy - r)
	ox := max(0.0, qx)
	oy := max(0.0, qy)
	return math.Hypot(ox, oy) + min(max(qx, qy), 0.0) - r
}

// drawRoundedRect draws an anti-aliased filled and/or stroked rounded rectangle.
func drawRoundedRect(
	img *image.RGBA,
	x, y, w, h, radius float64,
	fillCol color.RGBA, fillAlpha float64,
	strokeCol color.RGBA, strokeAlpha, strokeWidth float64,
) {
	b := img.Bounds()
	cx := x + w/2
	cy := y + h/2
	hx := w / 2
	hy := h / 2
	if radius > min(hx, hy) {
		radius = min(hx, hy)
	}
	halfStroke := strokeWidth / 2.0
	margin := math.Ceil(halfStroke + 2)
	minX := max(b.Min.X, int(math.Floor(x-margin)))
	maxX := min(b.Max.X-1, int(math.Ceil(x+w+margin)))
	minY := max(b.Min.Y, int(math.Floor(y-margin)))
	maxY := min(b.Max.Y-1, int(math.Ceil(y+h+margin)))

	for py := minY; py <= maxY; py++ {
		// Fast skip for interior rows when only stroking (no fill).
		fpy := float64(py) + 0.5
		skipInner := fillAlpha <= 0 && fpy > y+radius+margin && fpy < y+h-radius-margin
		for px := minX; px <= maxX; px++ {
			fpx := float64(px) + 0.5
			if skipInner && fpx > x+margin && fpx < x+w-margin {
				next := int(math.Ceil(x + w - margin - 0.5))
				if next <= px {
					next = px + 1
				}
				px = next - 1
				continue
			}
			d := signedDistRoundedRect(fpx, fpy, cx, cy, hx, hy, radius)
			if fillAlpha > 0 {
				cov := clamp01(0.5 - d)
				if cov > 0 {
					blendPixel(img, px, py, fillCol, fillAlpha*cov)
				}
			}
			if strokeAlpha > 0 && strokeWidth > 0 {
				sd := math.Abs(d) - halfStroke
				cov := clamp01(0.5 - sd)
				if cov > 0 {
					blendPixel(img, px, py, strokeCol, strokeAlpha*cov)
				}
			}
		}
	}
}

// drawFilledCircle draws an anti-aliased filled circle.
func drawFilledCircle(img *image.RGBA, cx, cy, r float64, col color.RGBA, alpha float64) {
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(cx-r-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+r+1)))
	minY := max(b.Min.Y, int(math.Floor(cy-r-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+r+1)))
	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Hypot(dx, dy) - r
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(img, x, y, col, alpha*cov)
			}
		}
	}
}

// drawHorizontalLine blends a 1-2px horizontal line.
func drawHorizontalLine(img *image.RGBA, x0, x1, y int, col color.RGBA, alpha float64) {
	for x := x0; x <= x1; x++ {
		blendPixel(img, x, y, col, alpha)
	}
}

type point2 struct{ x, y float64 }

// drawCubicBezierStroke rasterizes a smooth anti-aliased cubic Bezier stroke
// with round caps and uniform opacity (without double-blending overlapping segments).
func drawCubicBezierStroke(
	img *image.RGBA,
	p0, p1, p2, p3 point2,
	strokeWidth float64,
	col color.RGBA,
	opacity float64,
) {
	if strokeWidth <= 0 || opacity <= 0 {
		return
	}
	const steps = 48
	pts := make([]point2, steps+1)
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		mt := 1.0 - t
		mt2 := mt * mt
		t2 := t * t
		pts[i] = point2{
			x: mt2*mt*p0.x + 3*mt2*t*p1.x + 3*mt*t2*p2.x + t2*t*p3.x,
			y: mt2*mt*p0.y + 3*mt2*t*p1.y + 3*mt*t2*p2.y + t2*t*p3.y,
		}
	}

	halfW := strokeWidth / 2.0
	pad := halfW + 1.5
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// Coverage mask ensures overlapping segments along one curve don't double-darken.
	covBuf := make([]uint8, w*h)

	for i := 0; i < steps; i++ {
		a, c := pts[i], pts[i+1]
		segMinX := max(0, int(math.Floor(min(a.x, c.x)-pad)))
		segMaxX := min(w-1, int(math.Ceil(max(a.x, c.x)+pad)))
		segMinY := max(0, int(math.Floor(min(a.y, c.y)-pad)))
		segMaxY := min(h-1, int(math.Ceil(max(a.y, c.y)+pad)))

		vx, vy := c.x-a.x, c.y-a.y
		segLen2 := vx*vx + vy*vy
		for py := segMinY; py <= segMaxY; py++ {
			fy := float64(py) + 0.5
			row := py * w
			for px := segMinX; px <= segMaxX; px++ {
				fx := float64(px) + 0.5
				var proj float64
				if segLen2 > 1e-9 {
					proj = ((fx-a.x)*vx + (fy-a.y)*vy) / segLen2
					if proj < 0 {
						proj = 0
					} else if proj > 1 {
						proj = 1
					}
				}
				cx := a.x + proj*vx
				cy := a.y + proj*vy
				dist := math.Hypot(fx-cx, fy-cy) - halfW
				if dist >= 0.75 {
					continue
				}
				cov := clamp01(0.5 - dist)
				q := uint8(cov*255 + 0.5)
				idx := row + px
				if q > covBuf[idx] {
					covBuf[idx] = q
				}
			}
		}
	}

	// Composite the stroke once using the max coverage mask.
	stride := img.Stride
	pix := img.Pix
	cr, cg, cb := float64(col.R), float64(col.G), float64(col.B)
	for py := 0; py < h; py++ {
		row := py * w
		pRow := py * stride
		for px := 0; px < w; px++ {
			q := covBuf[row+px]
			if q == 0 {
				continue
			}
			a := opacity * (float64(q) / 255.0)
			inv := 1.0 - a
			off := pRow + px*4
			pix[off] = uint8(cr*a + float64(pix[off])*inv + 0.5)
			pix[off+1] = uint8(cg*a + float64(pix[off+1])*inv + 0.5)
			pix[off+2] = uint8(cb*a + float64(pix[off+2])*inv + 0.5)
		}
	}
}

// measureTextWidth returns the pixel width of s rendered with face and extra
// per-rune letterSpacing.
func measureTextWidth(face font.Face, s string, letterSpacing float64) float64 {
	if s == "" {
		return 0
	}
	if letterSpacing == 0 {
		return float64(font.MeasureString(face, s)) / 64.0
	}
	var total fixed.Int26_6
	runes := []rune(s)
	var prev rune = -1
	for i, r := range runes {
		if prev >= 0 {
			total += face.Kern(prev, r)
		}
		if adv, ok := face.GlyphAdvance(r); ok {
			total += adv
		}
		if i < len(runes)-1 {
			total += fixed.Int26_6(math.Round(letterSpacing * 64.0))
		}
		prev = r
	}
	return float64(total) / 64.0
}

// drawText draws text with optional letterSpacing and non-premultiplied RGBA color.
func drawText(img *image.RGBA, face font.Face, text string, x, baselineY float64, col color.RGBA, letterSpacing float64) {
	if text == "" {
		return
	}
	// Convert to color.NRGBA so translucent alpha (A < 255) never overflows premultiplied RGBA math.
	src := image.NewUniform(color.NRGBA{R: col.R, G: col.G, B: col.B, A: col.A})
	if letterSpacing == 0 {
		d := &font.Drawer{
			Dst:  img,
			Src:  src,
			Face: face,
			Dot:  fixed.Point26_6{X: fixed.Int26_6(math.Round(x * 64)), Y: fixed.Int26_6(math.Round(baselineY * 64))},
		}
		d.DrawString(text)
		return
	}

	dotX := fixed.Int26_6(math.Round(x * 64))
	dotY := fixed.Int26_6(math.Round(baselineY * 64))
	spacingFixed := fixed.Int26_6(math.Round(letterSpacing * 64))
	d := &font.Drawer{Dst: img, Src: src, Face: face}
	var prev rune = -1
	for _, r := range text {
		if prev >= 0 {
			dotX += face.Kern(prev, r)
		}
		d.Dot = fixed.Point26_6{X: dotX, Y: dotY}
		d.DrawString(string(r))
		if adv, ok := face.GlyphAdvance(r); ok {
			dotX += adv
		}
		dotX += spacingFixed
		prev = r
	}
}

// wrapTextPixel wraps text to fit within maxWidth pixels using actual font glyph
// metrics, truncating with an ellipsis if maxLines is exceeded.
func wrapTextPixel(face font.Face, input string, maxWidth float64, maxLines int, letterSpacing float64) []string {
	if maxLines <= 0 {
		return nil
	}
	normalized := normalizeWhitespace(input)
	if normalized == "" {
		return nil
	}
	if maxWidth < 40 {
		maxWidth = 40
	}

	words := strings.Fields(normalized)
	var lines []string
	var current string
	truncated := false

	for i := 0; i < len(words); i++ {
		word := words[i]
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if measureTextWidth(face, candidate, letterSpacing) <= maxWidth {
			current = candidate
			continue
		}

		if current == "" {
			// Single long word exceeds line width: split on rune boundaries.
			if len(lines)+1 == maxLines {
				lines = append(lines, truncateToPixelWidth(face, word, maxWidth, letterSpacing))
				return lines
			}
			head, tail := splitWordToWidth(face, word, maxWidth, letterSpacing)
			lines = append(lines, head)
			if tail != "" {
				words[i] = tail
				i--
			}
			continue
		}

		if len(lines)+1 == maxLines {
			truncated = true
			break
		}
		lines = append(lines, current)
		current = ""
		i--
	}

	if current != "" && len(lines) < maxLines {
		if truncated {
			if measureTextWidth(face, current+"…", letterSpacing) <= maxWidth {
				lines = append(lines, current+"…")
			} else {
				lines = append(lines, truncateToPixelWidth(face, current, maxWidth, letterSpacing))
			}
		} else {
			lines = append(lines, current)
		}
	}
	return lines
}

func truncateToPixelWidth(face font.Face, text string, maxWidth, letterSpacing float64) string {
	const ellipsisRune = '…'
	const ellipsis = "…"
	runes := []rune(text)
	if len(runes) == 0 {
		return ellipsis
	}

	var spacingFixed fixed.Int26_6
	if letterSpacing != 0 {
		spacingFixed = fixed.Int26_6(math.Round(letterSpacing * 64.0))
	}
	ellipsisAdv, _ := face.GlyphAdvance(ellipsisRune)

	// Single linear pass to record exact cumulative advance for every prefix.
	prefixW := make([]fixed.Int26_6, len(runes)+1)
	var total fixed.Int26_6
	var prev rune = -1
	for i, r := range runes {
		if prev >= 0 {
			total += face.Kern(prev, r) + spacingFixed
		}
		if adv, ok := face.GlyphAdvance(r); ok {
			total += adv
		}
		prefixW[i+1] = total
		prev = r
	}

	for n := len(runes); n > 0; n-- {
		if runes[n-1] == ' ' {
			continue
		}
		w := prefixW[n] + face.Kern(runes[n-1], ellipsisRune) + spacingFixed + ellipsisAdv
		if float64(w)/64.0 <= maxWidth {
			return string(runes[:n]) + ellipsis
		}
	}
	return ellipsis
}

func splitWordToWidth(face font.Face, word string, maxWidth, letterSpacing float64) (string, string) {
	runes := []rune(word)
	if len(runes) == 0 {
		return "", ""
	}
	var spacingFixed fixed.Int26_6
	if letterSpacing != 0 {
		spacingFixed = fixed.Int26_6(math.Round(letterSpacing * 64.0))
	}
	best := 1
	var total fixed.Int26_6
	var prev rune = -1
	for i, r := range runes {
		if prev >= 0 {
			total += face.Kern(prev, r) + spacingFixed
		}
		if adv, ok := face.GlyphAdvance(r); ok {
			total += adv
		}
		if float64(total)/64.0 <= maxWidth {
			best = i + 1
		} else {
			break
		}
		prev = r
	}
	return string(runes[:best]), string(runes[best:])
}

func normalizeWhitespace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		} else if r >= 0x20 && r != 0x7F {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func clamp01(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}
