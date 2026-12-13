package ogimage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// TinkererCardType selects the Tinkerer Club /api/og visual variant.
type TinkererCardType string

const (
	TinkererTypeArticle TinkererCardType = "article"
	TinkererTypeProfile TinkererCardType = "profile"
	TinkererTypePage    TinkererCardType = "page"
	TinkererTypeProject TinkererCardType = "project"
)

// TinkererCard matches the query parameters of Tinkerer Club's `/api/og`.
type TinkererCard struct {
	Type     TinkererCardType
	Title    string
	Subtitle string
	Seed     string
	AppName  string // defaults to "Tinkerer Club"
}

// ArtworkCurve represents one deterministic generative cubic Bezier curve.
type ArtworkCurve struct {
	StartX, StartY   float64
	FirstX, FirstY   float64
	SecondX, SecondY float64
	EndX, EndY       float64
	Opacity          float64
	StrokeHex        string
	StrokeWidth      float64
}

// ArticleArtwork holds the deterministic palette and 6 Bezier curves matching
// apps/web/src/lib/social-card-artwork.ts.
type ArticleArtwork struct {
	Palette [4]string
	Curves  [6]ArtworkCurve
}

var articlePalettes = [6][4]string{
	{"#f8d6a6", "#d86b45", "#562f38", "#fff2d8"},
	{"#d7e8cf", "#76a58c", "#315c57", "#f6edcf"},
	{"#ead8f4", "#a875ae", "#57406f", "#f9e7cc"},
	{"#f7e4a8", "#d99a40", "#a44832", "#fff4d6"},
	{"#cfe4e8", "#4f91a2", "#2e4b68", "#f2d7bb"},
	{"#f0cfd1", "#c76b6f", "#6b3b52", "#f7e8c8"},
}

// HashSeed reproduces social-card-artwork.ts `hashSeed(value)` identically.
func HashSeed(value string) int64 {
	var hash int64 = 7
	for _, r := range value {
		hash = (hash*31 + int64(r)) % 2147483647
	}
	if hash < 1 {
		return 1
	}
	return hash
}

// CreateArticleArtwork reproduces social-card-artwork.ts `createArticleArtwork`
// with exact Park-Miller LCG sequence, palette selection, and 6 cubic Bezier curves.
func CreateArticleArtwork(seedValue string) ArticleArtwork {
	seed := HashSeed(seedValue)
	nextRand := func() float64 {
		seed = (seed * 48271) % 2147483647
		return float64(seed) / 2147483647.0
	}
	palette := articlePalettes[seed%int64(len(articlePalettes))]
	var curves [6]ArtworkCurve
	for i := 0; i < 6; i++ {
		curves[i] = ArtworkCurve{
			StartX:      -80 + nextRand()*240,
			StartY:      50 + nextRand()*530,
			FirstX:      250 + nextRand()*260,
			FirstY:      nextRand() * 630,
			SecondX:     650 + nextRand()*300,
			SecondY:     nextRand() * 630,
			EndX:        1080 + nextRand()*230,
			EndY:        40 + nextRand()*550,
			Opacity:     0.13 + nextRand()*0.18,
			StrokeHex:   palette[(i+1)%len(palette)],
			StrokeWidth: 8 + nextRand()*18,
		}
	}
	return ArticleArtwork{Palette: palette, Curves: curves}
}

func cleanParam(value, fallback string, maxRunes int) string {
	cleaned := normalizeWhitespace(value)
	if cleaned == "" {
		cleaned = fallback
	}
	runes := []rune(cleaned)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return cleaned
}

// RenderTinkererCard renders (or returns cached) a 1200x630 PNG matching
// Tinkerer Club's `/api/og` route.
func (r *Renderer) RenderTinkererCard(opts TinkererCard) ([]byte, error) {
	if strings.TrimSpace(opts.AppName) == "" {
		opts.AppName = r.cfg.DefaultAppName
	}
	key := tinkererCacheKey(opts)
	if cached, ok := r.cache.Get(key); ok {
		return cached, nil
	}
	data, err := RenderTinkererCardPNG(opts)
	if err != nil {
		return nil, err
	}
	r.cache.Set(key, data)
	return data, nil
}

// RenderTinkererCardPNG renders a 1200x630 PNG matching apps/web/src/app/api/og/route.tsx.
func RenderTinkererCardPNG(opts TinkererCard) ([]byte, error) {
	if err := loadEmbeddedFonts(); err != nil {
		return nil, err
	}

	appName := strings.TrimSpace(opts.AppName)
	if appName == "" {
		appName = "Tinkerer Club"
	}

	isProfile := opts.Type == TinkererTypeProfile
	isPage := opts.Type == TinkererTypePage
	isProject := opts.Type == TinkererTypeProject

	defaultTitle := "Tinkerer article"
	eyebrow := "Article"
	switch {
	case isProfile:
		defaultTitle = "Tinkerer profile"
		eyebrow = "Tinkerer profile"
	case isPage:
		defaultTitle = appName
		eyebrow = appName
	case isProject:
		defaultTitle = "Tinkerer project"
		eyebrow = "Built in public"
	}

	title := cleanParam(opts.Title, defaultTitle, 120)
	subtitle := cleanParam(opts.Subtitle, appName, 100)
	var artwork ArticleArtwork
	if !isProfile {
		seed := cleanParam(opts.Seed, title, 160)
		artwork = CreateArticleArtwork(seed)
	}

	img := image.NewRGBA(image.Rect(0, 0, DefaultWidth, DefaultHeight))

	// 1. Background gradient matching route.tsx exactly.
	switch {
	case isProfile:
		fillLinearGradient(img, []gradStop{
			{0.0, mustHexColor("#f8f2e8")},
			{1.0, mustHexColor("#e4cfaf")},
		}, 1, 1)
	case isPage:
		fillLinearGradient(img, []gradStop{
			{0.0, mustHexColor("#f3e7d2")},
			{0.52, mustHexColor("#b97a4a")},
			{1.0, mustHexColor("#432b2a")},
		}, 1, 1)
	default:
		fillLinearGradient(img, []gradStop{
			{0.0, mustHexColor(artwork.Palette[0])},
			{0.48, mustHexColor(artwork.Palette[1])},
			{1.0, mustHexColor(artwork.Palette[2])},
		}, 1, 1)
	}

	// 2. Deterministic generative Bezier curves (omitted for profile variant).
	if !isProfile {
		for _, c := range artwork.Curves {
			strokeCol := mustHexColor(c.StrokeHex)
			drawCubicBezierStroke(
				img,
				point2{c.StartX, c.StartY},
				point2{c.FirstX, c.FirstY},
				point2{c.SecondX, c.SecondY},
				point2{c.EndX, c.EndY},
				c.StrokeWidth,
				strokeCol,
				c.Opacity,
			)
		}
	}

	// 3. Rounded inset border frame (inset 34px, radius 38px, 2px stroke).
	borderCol := mustHexColor("#fffaf0")
	borderAlpha := 0.30
	if isProfile {
		borderCol = color.RGBA{R: 81, G: 61, B: 37, A: 255}
		borderAlpha = 0.16
	}
	drawRoundedRect(img, 34, 34, DefaultWidth-68, DefaultHeight-68, 38,
		color.RGBA{}, 0, borderCol, borderAlpha, 2.0)

	// 4. Typography colors.
	var eyebrowCol, titleCol, subtitleCol, footerCol color.RGBA
	if isProfile {
		eyebrowCol = mustHexColor("#936227")
		titleCol = mustHexColor("#211d18")
		subtitleCol = mustHexColor("#716453")
		footerCol = mustHexColor("#8d7b65")
	} else {
		eyebrowCol = mustHexColor(artwork.Palette[3])
		titleCol = mustHexColor("#fffaf0")
		subtitleCol = color.RGBA{R: 255, G: 250, B: 240, A: 219} // rgba(255,250,240,.86)
		footerCol = color.RGBA{R: 255, G: 250, B: 240, A: 184}   // rgba(255,250,240,.72)
	}

	// 5. Measure & vertically center eyebrow + title + subtitle stack.
	eyebrowText := strings.ToUpper(eyebrow)
	eyebrowFace, err := newFace(fontBold, 24)
	if err != nil {
		return nil, err
	}
	defer eyebrowFace.Close()

	titleSize := 68.0
	if len([]rune(title)) > 68 {
		titleSize = 52.0
	}
	titleFace, err := newFace(fontBold, titleSize)
	if err != nil {
		return nil, err
	}
	defer titleFace.Close()

	subtitleFace, err := newFace(fontRegular, 28)
	if err != nil {
		return nil, err
	}
	defer subtitleFace.Close()

	footerFace, err := newFace(fontRegular, 22)
	if err != nil {
		return nil, err
	}
	defer footerFace.Close()

	titleSpacing := -1.5
	titleLineH := math.Round(titleSize * 1.12)
	titleLines := wrapTextPixel(titleFace, title, 980, 3, titleSpacing)

	subtitleLineH := 38.0
	subtitleLines := wrapTextPixel(subtitleFace, subtitle, 960, 2, 0)

	eyebrowH := 28.0
	titleBlockH := float64(len(titleLines)) * titleLineH
	subBlockH := float64(len(subtitleLines)) * subtitleLineH
	totalH := eyebrowH + 22.0 + titleBlockH + 26.0 + subBlockH

	// Center vertically inside the card (slightly above bottom footer).
	startY := (float64(DefaultHeight)-totalH)/2.0 - 10.0
	if startY < 96 {
		startY = 96
	}

	// Draw centered eyebrow.
	ew := measureTextWidth(eyebrowFace, eyebrowText, 4.0)
	eyebrowBaseline := startY + 24.0
	drawText(img, eyebrowFace, eyebrowText, (float64(DefaultWidth)-ew)/2.0, eyebrowBaseline, eyebrowCol, 4.0)

	// Draw centered title lines.
	y := eyebrowBaseline + 22.0 + titleSize*0.86
	for _, line := range titleLines {
		lw := measureTextWidth(titleFace, line, titleSpacing)
		drawText(img, titleFace, line, (float64(DefaultWidth)-lw)/2.0, y, titleCol, titleSpacing)
		y += titleLineH
	}

	// Draw centered subtitle lines.
	if len(subtitleLines) > 0 {
		y += 26.0 - (titleLineH - titleSize) + 22.0
		for _, line := range subtitleLines {
			sw := measureTextWidth(subtitleFace, line, 0)
			drawText(img, subtitleFace, line, (float64(DefaultWidth)-sw)/2.0, y, subtitleCol, 0)
			y += subtitleLineH
		}
	}

	// Draw centered footer at bottom: 64px.
	footerText := appName
	if isPage {
		footerText = "A community for people who make things"
	}
	fw := measureTextWidth(footerFace, footerText, 0)
	drawText(img, footerFace, footerText, (float64(DefaultWidth)-fw)/2.0, float64(DefaultHeight)-64.0, footerCol, 0)

	return encodePNG(img)
}

func tinkererCacheKey(o TinkererCard) string {
	appName := strings.TrimSpace(o.AppName)
	if appName == "" {
		appName = "Tinkerer Club"
	}
	canonicalType := TinkererTypeArticle
	defaultTitle := "Tinkerer article"
	switch o.Type {
	case TinkererTypeProfile:
		canonicalType = TinkererTypeProfile
		defaultTitle = "Tinkerer profile"
	case TinkererTypePage:
		canonicalType = TinkererTypePage
		defaultTitle = appName
	case TinkererTypeProject:
		canonicalType = TinkererTypeProject
		defaultTitle = "Tinkerer project"
	}
	title := cleanParam(o.Title, defaultTitle, 120)
	subtitle := cleanParam(o.Subtitle, appName, 100)
	seed := ""
	if canonicalType != TinkererTypeProfile {
		seed = cleanParam(o.Seed, title, 160)
	}

	h := sha256.New()
	for _, s := range []string{"tinkerer", string(canonicalType), title, subtitle, seed, appName} {
		fmt.Fprintf(h, "%d:%s\x00", len(s), s)
	}
	return hex.EncodeToString(h.Sum(nil))
}
