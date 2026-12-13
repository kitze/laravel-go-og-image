package ogimage

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// stubMissingGlyphFace is a deterministic font.Face where unsupported runes
// return ok == false along with a nonzero replacement (.notdef) advance,
// matching opentype.Face behavior.
type stubMissingGlyphFace struct {
	supported   map[rune]fixed.Int26_6
	fallbackAdv fixed.Int26_6
	drawnDots   []fixed.Point26_6
	drawnRunes  []rune
}

func (f *stubMissingGlyphFace) Close() error { return nil }

func (f *stubMissingGlyphFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	f.drawnDots = append(f.drawnDots, dot)
	f.drawnRunes = append(f.drawnRunes, r)
	adv, ok := f.GlyphAdvance(r)
	return image.Rectangle{}, nil, image.Point{}, adv, ok
}

func (f *stubMissingGlyphFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	adv, ok := f.GlyphAdvance(r)
	return fixed.Rectangle26_6{}, adv, ok
}

func (f *stubMissingGlyphFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	if adv, ok := f.supported[r]; ok {
		return adv, true
	}
	return f.fallbackAdv, false
}

func (f *stubMissingGlyphFace) Kern(_, _ rune) fixed.Int26_6 { return 0 }

func (f *stubMissingGlyphFace) Metrics() font.Metrics {
	return font.Metrics{
		Height:  fixed.I(16),
		Ascent:  fixed.I(12),
		Descent: fixed.I(4),
	}
}

func TestMissingGlyphAdvanceConsistency(t *testing.T) {
	t.Parallel()

	face := &stubMissingGlyphFace{
		supported: map[rune]fixed.Int26_6{
			'A': fixed.I(10),
			'B': fixed.I(10),
			'…': fixed.I(10),
		},
		fallbackAdv: fixed.I(12), // returned with ok == false for unsupported runes like '界'
	}

	// Zero and non-zero letter spacing must both count the fallback glyph advance.
	if got := measureTextWidth(face, "A界B", 0); got != 32 {
		t.Fatalf("measureTextWidth(letterSpacing=0) = %v, want 32", got)
	}
	if got := measureTextWidth(face, "A界B", -2); got != 28 {
		t.Fatalf("measureTextWidth(letterSpacing=-2) = %v, want 28", got)
	}

	// drawText with negative letterSpacing must advance forward past '界', never backward.
	img := image.NewRGBA(image.Rect(0, 0, 100, 40))
	drawText(img, face, "A界B", 10, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, -2)
	if len(face.drawnDots) != 3 {
		t.Fatalf("drawn glyph count = %d, want 3", len(face.drawnDots))
	}
	// Expected X dots: A at 10, '界' at 10 + 10 - 2 = 18, B at 18 + 12 - 2 = 28.
	wantDots := []fixed.Int26_6{fixed.I(10), fixed.I(18), fixed.I(28)}
	for i, want := range wantDots {
		if face.drawnDots[i].X != want {
			t.Fatalf("glyph %d (%q) dot.X = %v, want %v", i, face.drawnRunes[i], face.drawnDots[i].X, want)
		}
	}

	// splitWordToWidth and truncateToPixelWidth must account for unsupported rune widths.
	head, tail := splitWordToWidth(face, "界界界界", 25, 0)
	if head != "界界" || tail != "界界" {
		t.Fatalf("splitWordToWidth = (%q, %q), want (%q, %q)", head, tail, "界界", "界界")
	}
	trunc := truncateToPixelWidth(face, "界界界界", 25, 0)
	if trunc != "界…" {
		t.Fatalf("truncateToPixelWidth = %q, want %q", trunc, "界…")
	}
	if w := measureTextWidth(face, trunc, 0); w > 25 {
		t.Fatalf("truncated width %v exceeds maxWidth 25", w)
	}
}

func TestEditorialSingleLineLayoutBounds(t *testing.T) {
	t.Parallel()

	if err := loadEmbeddedFonts(); err != nil {
		t.Fatalf("loadEmbeddedFonts: %v", err)
	}

	longEyebrow := strings.Repeat("VERY LONG EDITORIAL CATEGORY EYEBROW ", 8)
	longBadge := strings.Repeat("SUPER LONG BRAND BADGE LABEL ", 8)
	longFooter := strings.Repeat("very-long-footer-domain.example.com/path/segment ", 8)

	for _, dims := range [][2]int{
		{DefaultWidth, DefaultHeight},
		{MinDimension, MinDimension},
	} {
		w, h := dims[0], dims[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			wf, hf := float64(w), float64(h)
			scale := min(wf/1200.0, hf/630.0)
			padX := math.Round(76.0 * scale)
			textAreaW := max(120.0, wf-padX*2)

			badgeSize := clampFloat(18.0*scale, 11, 28)
			badgeFace, err := newFace(fontBold, badgeSize)
			if err != nil {
				t.Fatal(err)
			}
			defer badgeFace.Close()

			badgePadX := 20.0 * scale
			maxBadgeW := max(64.0*scale, min(wf*0.40, textAreaW))
			maxBadgeTextW := max(0.0, maxBadgeW-badgePadX*2)
			badgeText := fitSingleLine(badgeFace, normalizeWhitespace(longBadge), maxBadgeTextW, 0)
			badgeTW := measureTextWidth(badgeFace, badgeText, 0)
			badgeW := clampFloat(badgeTW+badgePadX*2, 64.0*scale, maxBadgeW)
			badgeX := max(padX, wf-padX-badgeW)

			if badgeTW > maxBadgeTextW+0.01 {
				t.Fatalf("badge text width %.2f exceeds maxBadgeTextW %.2f", badgeTW, maxBadgeTextW)
			}
			textX := badgeX + (badgeW-badgeTW)/2.0
			if textX < badgeX || textX+badgeTW > badgeX+badgeW+0.01 {
				t.Fatalf("badge text [%.2f..%.2f] escapes badge pill [%.2f..%.2f]", textX, textX+badgeTW, badgeX, badgeX+badgeW)
			}

			eyebrowSize := clampFloat(20.0*scale, 11, 32)
			eyebrowSpacing := max(1.0, 2.2*scale)
			eyebrowFace, err := newFace(fontBold, eyebrowSize)
			if err != nil {
				t.Fatal(err)
			}
			defer eyebrowFace.Close()
			dotR := max(3.0, 5.5*scale)
			eyebrowX := padX + dotR*2 + 12.0*scale
			gap := max(8.0, 20.0*scale)
			eyebrowMaxW := badgeX - gap - eyebrowX
			eyebrowText := fitSingleLine(eyebrowFace, strings.ToUpper(normalizeWhitespace(longEyebrow)), eyebrowMaxW, eyebrowSpacing)
			eyebrowTW := measureTextWidth(eyebrowFace, eyebrowText, eyebrowSpacing)
			if eyebrowX+eyebrowTW > badgeX-gap+0.01 {
				t.Fatalf("eyebrow right edge %.2f overlaps badge gap limit %.2f", eyebrowX+eyebrowTW, badgeX-gap)
			}

			footerSize := clampFloat(20.0*scale, 11, 30)
			footerFace, err := newFace(fontRegular, footerSize)
			if err != nil {
				t.Fatal(err)
			}
			defer footerFace.Close()
			footerText := fitSingleLine(footerFace, normalizeWhitespace(longFooter), textAreaW, 0)
			footerTW := measureTextWidth(footerFace, footerText, 0)
			if footerTW > textAreaW+0.01 {
				t.Fatalf("footer width %.2f exceeds textAreaW %.2f", footerTW, textAreaW)
			}

			// End-to-end render must also succeed cleanly.
			card := DefaultCard("Title")
			card.Width = w
			card.Height = h
			card.Eyebrow = longEyebrow
			card.Badge = longBadge
			card.Footer = longFooter
			pngBytes, err := RenderCardPNG(card)
			if err != nil {
				t.Fatalf("RenderCardPNG(%dx%d): %v", w, h, err)
			}
			if len(pngBytes) == 0 {
				t.Fatal("empty PNG bytes")
			}
		})
	}
}

func TestEditorialTitleSizeUsesRuneCount(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		title string
		want  float64
	}{
		{"ascii-30", strings.Repeat("a", 30), 64},
		{"ascii-31", strings.Repeat("a", 31), 56},
		{"ascii-55", strings.Repeat("a", 55), 56},
		{"ascii-56", strings.Repeat("a", 56), 48},
		{"multibyte-28", strings.Repeat("é", 28), 64}, // 56 bytes, 28 runes
		{"multibyte-30", strings.Repeat("é", 30), 64},
		{"multibyte-31", strings.Repeat("é", 31), 56},
		{"multibyte-55", strings.Repeat("é", 55), 56},
		{"multibyte-56", strings.Repeat("é", 56), 48},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := editorialTitleSize(tc.title, 1.0); got != tc.want {
				t.Fatalf("editorialTitleSize(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestLRUCachePurgesExpiredBeforeEvictingValid(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	c := newLRUCache(2, time.Second)
	c.now = clock

	// 1. Insert A at t=0 (expires at t=1000ms).
	c.Set("A", []byte("valA"))
	// 2. Insert B at t=500ms (expires at t=1500ms).
	advance(500 * time.Millisecond)
	c.Set("B", []byte("valB"))
	// 3. Access A at t=600ms, making A MRU and B LRU.
	advance(100 * time.Millisecond)
	if v, ok := c.Get("A"); !ok || !bytes.Equal(v, []byte("valA")) {
		t.Fatalf("Get(A) = (%q, %v), want (valA, true)", v, ok)
	}
	// 4. Advance to t=1100ms: A is expired, B is still valid.
	advance(500 * time.Millisecond)
	if got := c.Len(); got != 1 {
		t.Fatalf("Len() with 1 expired and 1 live = %d, want 1", got)
	}
	// Re-run the exact eviction sequence without calling Len() beforehand.
	c.Clear()
	c.Set("A", []byte("valA"))
	advance(500 * time.Millisecond)
	c.Set("B", []byte("valB"))
	advance(100 * time.Millisecond)
	if _, ok := c.Get("A"); !ok {
		t.Fatal("expected A hit before expiration")
	}
	advance(500 * time.Millisecond) // A expired, B valid
	// 5. Insert C: expired A must be purged rather than evicting valid B.
	c.Set("C", []byte("valC"))

	if v, ok := c.Get("B"); !ok || !bytes.Equal(v, []byte("valB")) {
		t.Fatalf("valid entry B was displaced by expired A: Get(B) = (%q, %v)", v, ok)
	}
	if v, ok := c.Get("C"); !ok || !bytes.Equal(v, []byte("valC")) {
		t.Fatalf("Get(C) = (%q, %v), want (valC, true)", v, ok)
	}
	if _, ok := c.Get("A"); ok {
		t.Fatal("expired entry A should not be present")
	}
	if got := c.Len(); got != 2 {
		t.Fatalf("Len() = %d, want 2", got)
	}
}

func TestLRUCacheGetEvaluatesTTLUnderLock(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := newLRUCache(4, time.Second)
	c.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	c.Set("k", []byte("v"))

	// Hold the cache mutex while starting a Get goroutine, then advance the clock
	// past expiration before unlocking. Get must evaluate TTL using the post-lock clock.
	c.mu.Lock()
	done := make(chan bool, 1)
	go func() {
		_, ok := c.Get("k")
		done <- ok
	}()
	// Give the goroutine a moment to block on c.mu.Lock().
	time.Sleep(15 * time.Millisecond)
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	c.mu.Unlock()

	if ok := <-done; ok {
		t.Fatal("Get returned expired entry using a pre-lock timestamp")
	}
	if got := c.Len(); got != 0 {
		t.Fatalf("Len() after expired Get = %d, want 0", got)
	}
}

func TestConfigNormalizationMatchesEffectiveCacheSettings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		capIn   int
		ttlIn   time.Duration
		wantCap int
		wantTTL time.Duration
	}{
		{"zero", 0, 0, DefaultCacheCapacity, DefaultCacheTTL},
		{"negative", -10, -5 * time.Second, DefaultCacheCapacity, DefaultCacheTTL},
		{"positive", 42, 3 * time.Minute, 42, 3 * time.Minute},
	}

	for _, tc := range cases {
		t.Run("New/"+tc.name, func(t *testing.T) {
			r := New(func(cfg *Config) {
				cfg.CacheCapacity = tc.capIn
				cfg.CacheTTL = tc.ttlIn
			})
			got := r.Config()
			if got.CacheCapacity != tc.wantCap || got.CacheTTL != tc.wantTTL {
				t.Fatalf("New Config() = (cap=%d, ttl=%v), want (%d, %v)", got.CacheCapacity, got.CacheTTL, tc.wantCap, tc.wantTTL)
			}
			if r.cache.capacity != tc.wantCap || r.cache.ttl != tc.wantTTL {
				t.Fatalf("New cache = (cap=%d, ttl=%v), want (%d, %v)", r.cache.capacity, r.cache.ttl, tc.wantCap, tc.wantTTL)
			}
		})

		t.Run("Register/"+tc.name, func(t *testing.T) {
			env := config.NewEnv(map[string]string{
				"APP_ENV":                 "testing",
				"APP_NAME":                "TestApp",
				"APP_KEY":                 "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
				"SESSION_DRIVER":          "memory",
				"CACHE_STORE":             "memory",
				"OG_IMAGE_CACHE_CAPACITY": fmt.Sprintf("%d", tc.capIn),
				"OG_IMAGE_CACHE_TTL_SECS": fmt.Sprintf("%d", int(tc.ttlIn/time.Second)),
			})
			r := New(func(cfg *Config) {
				cfg.CacheCapacity = tc.capIn
				cfg.CacheTTL = tc.ttlIn
			})
			app, err := laravel.New(laravel.Options{
				Env:      env,
				Config:   config.FromEnv(env),
				Packages: []laravel.Package{r},
			})
			if err != nil {
				t.Fatalf("laravel.New: %v", err)
			}
			defer app.Close()

			got := r.Config()
			if got.CacheCapacity != tc.wantCap || got.CacheTTL != tc.wantTTL {
				t.Fatalf("Register Config() = (cap=%d, ttl=%v), want (%d, %v)", got.CacheCapacity, got.CacheTTL, tc.wantCap, tc.wantTTL)
			}
			if r.cache.capacity != tc.wantCap || r.cache.ttl != tc.wantTTL {
				t.Fatalf("Register cache = (cap=%d, ttl=%v), want (%d, %v)", r.cache.capacity, r.cache.ttl, tc.wantCap, tc.wantTTL)
			}
		})
	}
}
