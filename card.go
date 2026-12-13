package ogimage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
)

// Card describes an editorial OpenGraph card (ZTS & general sites).
type Card struct {
	Title           string
	Subtitle        string
	Eyebrow         string
	Footer          string
	Badge           string
	Background      string // default "#0F172A"
	BackgroundEnd   string // optional gradient end; defaults to darkened/tinted Background
	Foreground      string // default "#F8FAFC"
	Muted           string // default "#94A3B8"
	Accent          string // default "#6366F1"
	AccentSecondary string // default "#EC4899"
	Width           int    // default 1200
	Height          int    // default 630
}

// DefaultCard returns a Card pre-filled with the default dark editorial palette.
func DefaultCard(title string) Card {
	return Card{
		Title:           title,
		Background:      "#0F172A",
		BackgroundEnd:   "#1E1B4B",
		Foreground:      "#F8FAFC",
		Muted:           "#94A3B8",
		Accent:          "#6366F1",
		AccentSecondary: "#EC4899",
		Width:           DefaultWidth,
		Height:          DefaultHeight,
	}
}

// RenderCard renders an editorial OpenGraph card to PNG bytes, consulting the
// Renderer's LRU/TTL cache first.
func (r *Renderer) RenderCard(card Card) ([]byte, error) {
	if card.Width == 0 {
		card.Width = r.cfg.DefaultWidth
	}
	if card.Height == 0 {
		card.Height = r.cfg.DefaultHeight
	}
	cacheKey := cardCacheKey(card)
	if cached, ok := r.cache.Get(cacheKey); ok {
		return cached, nil
	}
	data, err := RenderCardPNG(card)
	if err != nil {
		return nil, err
	}
	r.cache.Set(cacheKey, data)
	return data, nil
}

// RenderCardPNG renders an editorial OpenGraph card directly to PNG bytes.
func RenderCardPNG(card Card) ([]byte, error) {
	if err := loadEmbeddedFonts(); err != nil {
		return nil, err
	}
	if card.Width == 0 {
		card.Width = DefaultWidth
	}
	if card.Height == 0 {
		card.Height = DefaultHeight
	}
	if err := ValidateDimensions(card.Width, card.Height); err != nil {
		return nil, err
	}
	if card.Background == "" {
		card.Background = "#0F172A"
	}
	if card.BackgroundEnd == "" {
		card.BackgroundEnd = "#1E1B4B"
	}
	if card.Foreground == "" {
		card.Foreground = "#F8FAFC"
	}
	if card.Muted == "" {
		card.Muted = "#94A3B8"
	}
	if card.Accent == "" {
		card.Accent = "#6366F1"
	}
	if card.AccentSecondary == "" {
		card.AccentSecondary = "#EC4899"
	}

	bgStart, err := parseHexColor(card.Background)
	if err != nil {
		return nil, err
	}
	bgEnd, err := parseHexColor(card.BackgroundEnd)
	if err != nil {
		return nil, err
	}
	fgCol, err := parseHexColor(card.Foreground)
	if err != nil {
		return nil, err
	}
	mutedCol, err := parseHexColor(card.Muted)
	if err != nil {
		return nil, err
	}
	accentCol, err := parseHexColor(card.Accent)
	if err != nil {
		return nil, err
	}
	accent2Col, err := parseHexColor(card.AccentSecondary)
	if err != nil {
		return nil, err
	}

	w, h := card.Width, card.Height
	wf, hf := float64(w), float64(h)
	scale := min(wf/1200.0, hf/630.0)

	img := image.NewRGBA(image.Rect(0, 0, w, h))

	// 1. Diagonal background gradient + subtle ambient glows.
	fillLinearGradient(img, []gradStop{{0, bgStart}, {1, bgEnd}}, 1, 1)
	drawRadialGlow(img, wf*0.85, hf*0.16, wf*0.50, accentCol, 0.28)
	drawRadialGlow(img, wf*0.15, hf*0.88, wf*0.45, accent2Col, 0.22)

	// 2. Top accent gradient bar + rounded inset card frame.
	barH := max(3, int(math.Round(8.0*scale)))
	drawHorizontalGradientRect(img, 0, 0, w, barH, accentCol, accent2Col)
	inset := math.Round(26.0 * scale)
	drawRoundedRect(img, inset, inset, wf-inset*2, hf-inset*2, math.Round(28.0*scale),
		color.RGBA{}, 0, fgCol, 0.14, max(1.5, 2.0*scale))

	padX := math.Round(76.0 * scale)
	padY := math.Round(68.0 * scale)
	textAreaW := max(120.0, wf-padX*2)

	// 3. Top row: Brand Badge pill (right) + Eyebrow (left), constrained so they never overlap or overflow.
	cursorY := padY + 24.0*scale
	badge := normalizeWhitespace(card.Badge)
	var (
		hasBadge  bool
		badgeText string
		badgeTW   float64
		badgeW    float64
		badgeH    float64
		badgeX    float64
		badgeY    float64
		badgeFace font.Face
	)
	if badge != "" {
		badgeSize := clampFloat(18.0*scale, 11, 28)
		face, err := newFace(fontBold, badgeSize)
		if err != nil {
			return nil, err
		}
		defer face.Close()
		badgePadX := 20.0 * scale
		maxBadgeW := max(64.0*scale, min(wf*0.40, textAreaW))
		maxBadgeTextW := max(0.0, maxBadgeW-badgePadX*2)
		badgeText = fitSingleLine(face, badge, maxBadgeTextW, 0)
		badgeTW = measureTextWidth(face, badgeText, 0)
		badgeH = math.Round(badgeSize * 2.05)
		badgeW = clampFloat(badgeTW+badgePadX*2, 64.0*scale, maxBadgeW)
		badgeX = max(padX, wf-padX-badgeW)
		badgeY = padY + 2.0*scale
		badgeFace = face
		hasBadge = true
	}

	eyebrow := strings.ToUpper(normalizeWhitespace(card.Eyebrow))
	eyebrowSize := clampFloat(20.0*scale, 11, 32)
	eyebrowSpacing := max(1.0, 2.2*scale)
	if eyebrow != "" {
		face, err := newFace(fontBold, eyebrowSize)
		if err != nil {
			return nil, err
		}
		defer face.Close()
		topRowY := padY + eyebrowSize + 10.0*scale
		dotR := max(3.0, 5.5*scale)
		dotCX := padX + dotR
		dotCY := topRowY - eyebrowSize*0.34
		eyebrowX := padX + dotR*2 + 12.0*scale
		eyebrowRight := wf - padX
		if hasBadge {
			eyebrowRight = badgeX - max(8.0, 20.0*scale)
		}
		eyebrowMaxW := eyebrowRight - eyebrowX
		eyebrowText := fitSingleLine(face, eyebrow, eyebrowMaxW, eyebrowSpacing)
		if eyebrowText != "" {
			drawFilledCircle(img, dotCX, dotCY, dotR, accentCol, 1.0)
			drawText(img, face, eyebrowText, eyebrowX, topRowY, accentCol, eyebrowSpacing)
			cursorY = topRowY + 42.0*scale
		}
	}

	if hasBadge {
		drawRoundedRect(img, badgeX, badgeY, badgeW, badgeH, badgeH/2.0,
			accentCol, 0.20, accentCol, 0.60, max(1.0, 1.5*scale))
		if badgeText != "" {
			textX := badgeX + (badgeW-badgeTW)/2.0
			textY := badgeY + badgeH*0.65
			drawText(img, badgeFace, badgeText, textX, textY, fgCol, 0)
		}
		if cursorY < badgeY+badgeH+34.0*scale {
			cursorY = badgeY + badgeH + 34.0*scale
		}
	}

	// 4. Responsive bold wrapped title + muted wrapped subtitle.
	titleText := normalizeWhitespace(card.Title)
	titleSize := editorialTitleSize(titleText, scale)
	titleLineH := math.Round(titleSize * 1.20)

	titleFace, err := newFace(fontBold, titleSize)
	if err != nil {
		return nil, err
	}
	defer titleFace.Close()
	titleLines := wrapTextPixel(titleFace, titleText, textAreaW, 3, -0.5*scale)

	subtitleSize := clampFloat(27.0*scale, 12, 44)
	subtitleLineH := math.Round(subtitleSize * 1.42)
	subFace, err := newFace(fontRegular, subtitleSize)
	if err != nil {
		return nil, err
	}
	defer subFace.Close()
	subtitleLines := wrapTextPixel(subFace, card.Subtitle, textAreaW, 2, 0)

	footer := normalizeWhitespace(card.Footer)
	footerReserved := padY
	if footer != "" {
		footerReserved = 96.0 * scale
	}
	availableBottom := max(cursorY+40.0, hf-footerReserved)
	titleBlockH := float64(len(titleLines)) * titleLineH
	subtitleGap := 0.0
	if len(titleLines) > 0 && len(subtitleLines) > 0 {
		subtitleGap = 24.0 * scale
	}
	subtitleBlockH := float64(len(subtitleLines)) * subtitleLineH
	contentH := titleBlockH + subtitleGap + subtitleBlockH
	remainingV := max(0.0, availableBottom-cursorY-contentH)
	y := cursorY + remainingV*0.38 + titleSize*0.85

	for _, line := range titleLines {
		drawText(img, titleFace, line, padX, y, fgCol, -0.5*scale)
		y += titleLineH
	}
	if len(subtitleLines) > 0 {
		y += subtitleGap - (titleLineH - titleSize) + subtitleSize*0.4
		for _, line := range subtitleLines {
			drawText(img, subFace, line, padX, y, mutedCol, 0)
			y += subtitleLineH
		}
	}

	// 5. Bottom divider + footer brand line.
	if footer != "" {
		dividerY := int(math.Round(hf - padY - 44.0*scale))
		drawHorizontalLine(img, int(padX), int(wf-padX), dividerY, fgCol, 0.16)
		footerSize := clampFloat(20.0*scale, 11, 30)
		fFace, err := newFace(fontRegular, footerSize)
		if err != nil {
			return nil, err
		}
		defer fFace.Close()
		footerY := math.Round(hf - padY + 4.0*scale)
		footerText := fitSingleLine(fFace, footer, textAreaW, 0)
		if footerText != "" {
			drawText(img, fFace, footerText, padX, footerY, mutedCol, 0)
		}
	}

	return encodePNG(img)
}

func editorialTitleSize(titleText string, scale float64) float64 {
	titleSize := 64.0 * scale
	n := utf8.RuneCountInString(titleText)
	if n > 55 {
		titleSize = 48.0 * scale
	} else if n > 30 {
		titleSize = 56.0 * scale
	}
	return clampFloat(titleSize, 18, 96)
}

func fitSingleLine(face font.Face, text string, maxWidth, letterSpacing float64) string {
	if text == "" || maxWidth <= 0 {
		return ""
	}
	if measureTextWidth(face, text, letterSpacing) <= maxWidth {
		return text
	}
	truncated := truncateToPixelWidth(face, text, maxWidth, letterSpacing)
	if measureTextWidth(face, truncated, letterSpacing) > maxWidth {
		return ""
	}
	return truncated
}

func cardCacheKey(c Card) string {
	h := sha256.New()
	for _, s := range []string{
		"card",
		c.Title, c.Subtitle, c.Eyebrow, c.Footer, c.Badge,
		c.Background, c.BackgroundEnd, c.Foreground, c.Muted, c.Accent, c.AccentSecondary,
	} {
		fmt.Fprintf(h, "%d:%s\x00", len(s), s)
	}
	fmt.Fprintf(h, "%d:%d", c.Width, c.Height)
	return hex.EncodeToString(h.Sum(nil))
}

func encodePNG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("ogimage: encode png: %w", err)
	}
	return buf.Bytes(), nil
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
