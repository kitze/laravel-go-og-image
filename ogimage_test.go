package ogimage_test

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/kitze/laravel-go-og-image"
)

func assertValidNonBlankPNG(t *testing.T, data []byte, wantW, wantH int) {
	t.Helper()
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.DecodeConfig failed: %v", err)
	}
	if cfg.Width != wantW || cfg.Height != wantH {
		t.Fatalf("dimensions = %dx%d, want %dx%d", cfg.Width, cfg.Height, wantW, wantH)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	distinct := make(map[uint32]struct{})
	for y := 0; y < cfg.Height; y += 8 {
		for x := 0; x < cfg.Width; x += 8 {
			r, g, b, _ := img.At(x, y).RGBA()
			key := ((r >> 8) << 16) | ((g >> 8) << 8) | (b >> 8)
			distinct[key] = struct{}{}
		}
	}
	if len(distinct) < 50 {
		t.Fatalf("image looks blank/flat: only %d distinct sampled colors", len(distinct))
	}
}

func TestEditorialCardRenderAndCache(t *testing.T) {
	t.Parallel()

	r := ogimage.New()
	card := ogimage.DefaultCard("Zero to Shipped on Laravel for Go")
	card.Eyebrow = "Engineering"
	card.Subtitle = "Fast, clean, single-binary SaaS starter kit with zero compromises."
	card.Badge = "Laravel Go"
	card.Footer = "zts.kitze.io"

	pngBytes, err := r.RenderCard(card)
	if err != nil {
		t.Fatalf("RenderCard: %v", err)
	}
	assertValidNonBlankPNG(t, pngBytes, 1200, 630)
	if got := r.CacheLen(); got != 1 {
		t.Fatalf("CacheLen = %d, want 1", got)
	}

	// Second call must return identical bytes without creating a second cache entry.
	cachedBytes, err := r.RenderCard(card)
	if err != nil {
		t.Fatalf("RenderCard cached: %v", err)
	}
	if !bytes.Equal(pngBytes, cachedBytes) {
		t.Fatal("cached PNG bytes differ from initial render")
	}
	if got := r.CacheLen(); got != 1 {
		t.Fatalf("CacheLen after cache hit = %d, want 1", got)
	}
}

func TestTinkererClubArtworkDeterminismAndVariants(t *testing.T) {
	t.Parallel()

	// Verify exact JS hashSeed + createArticleArtwork determinism.
	art1 := ogimage.CreateArticleArtwork("tinkerer-seed-42")
	art2 := ogimage.CreateArticleArtwork("tinkerer-seed-42")
	if art1 != art2 {
		t.Fatal("CreateArticleArtwork is not deterministic")
	}
	if ogimage.HashSeed("hello") <= 0 {
		t.Fatalf("HashSeed returned non-positive value")
	}

	r := ogimage.New()
	variants := []ogimage.TinkererCard{
		{Type: ogimage.TinkererTypeArticle, Title: "Unwinding with work is a crazy concept", Subtitle: "by @kitze", Seed: "article-1"},
		{Type: ogimage.TinkererTypeProfile, Title: "Kitze (@kitze)", Subtitle: "Maker of apps, builder of weird gadgets"},
		{Type: ogimage.TinkererTypePage, Title: "Tinkerer Club", Subtitle: "Home for people who build in public", Seed: "home"},
		{Type: ogimage.TinkererTypeProject, Title: "LogoPanel", Subtitle: "Instant brand asset workspace", Seed: "logopanel"},
	}

	for _, tc := range variants {
		data, err := r.RenderTinkererCard(tc)
		if err != nil {
			t.Fatalf("RenderTinkererCard(%s): %v", tc.Type, err)
		}
		assertValidNonBlankPNG(t, data, 1200, 630)
	}
}

func TestLaravelPackageAndTinkererOGEndpoint(t *testing.T) {
	t.Parallel()

	env := config.NewEnv(map[string]string{
		"APP_ENV":        "testing",
		"APP_NAME":       "Tinkerer Club",
		"APP_KEY":        "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"SESSION_DRIVER": "memory",
		"CACHE_STORE":    "memory",
	})
	app, err := laravel.New(laravel.Options{
		Env:      env,
		Config:   config.FromEnv(env),
		Packages: []laravel.Package{ogimage.New()},
		Routes: laravel.Routes{
			Bare: func(route *routing.Router, _ *config.Config) {
				route.Get("/api/og", func(r *web.Request) *web.Response {
					return ogimage.From(r).ServeTinkererOG(r)
				})
			},
		},
	})
	if err != nil {
		t.Fatalf("laravel.New: %v", err)
	}
	defer app.Close()

	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/og?type=article&title=Hello+Tinkerers&subtitle=Built+in+Go&seed=hello", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Cache-Control") != ogimage.ImmutableCacheControl {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	assertValidNonBlankPNG(t, rec.Body.Bytes(), 1200, 630)

	// Second hit must serve identical cached PNG without increasing cache length.
	rec2 := httptest.NewRecorder()
	app.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://localhost/api/og?type=article&title=Hello+Tinkerers&subtitle=Built+in+Go&seed=hello", nil))
	if rec2.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), rec2.Body.Bytes()) {
		t.Fatalf("second cached HTTP hit failed")
	}
	if got := ogimage.From(app.Context(req.Context())).CacheLen(); got != 1 {
		t.Fatalf("CacheLen after repeated request = %d, want 1", got)
	}

	// Malformed query parameters must fail with HTTP 400, no-store, and no cache write.
	badReq := httptest.NewRequest(http.MethodGet, "http://localhost/api/og?type=article&title=%ZZ", nil)
	badRec := httptest.NewRecorder()
	app.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("malformed query status = %d, want %d", badRec.Code, http.StatusBadRequest)
	}
	if cc := badRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("malformed query Cache-Control = %q, want %q", cc, "no-store")
	}
	if got := ogimage.From(app.Context(req.Context())).CacheLen(); got != 1 {
		t.Fatalf("CacheLen after malformed request = %d, want 1", got)
	}
}

func TestCacheKeyCollisionIsolationMutationSafetyAndLongTextPerformance(t *testing.T) {
	t.Parallel()

	r := ogimage.New()

	// 1. Delimiter-containing fields must never collide in Tinkerer or Card cache keys.
	t1, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeArticle,
		Title:    "A|B",
		Subtitle: "C",
		Seed:     "fixed",
	})
	if err != nil {
		t.Fatalf("RenderTinkererCard 1: %v", err)
	}
	t2, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeArticle,
		Title:    "A",
		Subtitle: "B|C",
		Seed:     "fixed",
	})
	if err != nil {
		t.Fatalf("RenderTinkererCard 2: %v", err)
	}
	if bytes.Equal(t1, t2) {
		t.Fatal("Tinkerer cache key collided on pipe delimiter")
	}

	c1 := ogimage.DefaultCard("A|B")
	c1.Subtitle = "C"
	c2 := ogimage.DefaultCard("A")
	c2.Subtitle = "B|C"
	cb1, err := r.RenderCard(c1)
	if err != nil {
		t.Fatalf("RenderCard 1: %v", err)
	}
	cb2, err := r.RenderCard(c2)
	if err != nil {
		t.Fatalf("RenderCard 2: %v", err)
	}
	if bytes.Equal(cb1, cb2) {
		t.Fatal("Card cache key collided on pipe delimiter")
	}

	// 2. Mutating a returned PNG slice must not corrupt cached entries.
	orig0 := cb1[0]
	cb1[0] ^= 0xFF
	cb1Again, err := r.RenderCard(c1)
	if err != nil {
		t.Fatalf("RenderCard 1 cached: %v", err)
	}
	if cb1Again[0] != orig0 {
		t.Fatalf("cached PNG was mutated through returned slice: got 0x%x want 0x%x", cb1Again[0], orig0)
	}
	cb1Again[0] ^= 0xFF
	cb1Third, err := r.RenderCard(c1)
	if err != nil {
		t.Fatalf("RenderCard 1 third: %v", err)
	}
	if cb1Third[0] != orig0 {
		t.Fatalf("cached PNG was mutated through cache-hit slice: got 0x%x want 0x%x", cb1Third[0], orig0)
	}

	// 3. Very long unspaced text must render cleanly.
	longCard := ogimage.DefaultCard(strings.Repeat("W", 100_000))
	longPNG, err := ogimage.RenderCardPNG(longCard)
	if err != nil {
		t.Fatalf("RenderCardPNG long text: %v", err)
	}
	assertValidNonBlankPNG(t, longPNG, 1200, 630)
}

func TestProfileCacheKeyIgnoresSeedWhileArticleUsesSeed(t *testing.T) {
	t.Parallel()

	r := ogimage.New()
	p1, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeProfile,
		Title:    "Kitze",
		Subtitle: "Builder",
		Seed:     "seed-alpha",
	})
	if err != nil {
		t.Fatalf("profile render 1: %v", err)
	}
	p2, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeProfile,
		Title:    "Kitze",
		Subtitle: "Builder",
		Seed:     "seed-beta",
	})
	if err != nil {
		t.Fatalf("profile render 2: %v", err)
	}
	if !bytes.Equal(p1, p2) {
		t.Fatal("profile cards with different seeds rendered different bytes")
	}
	if got := r.CacheLen(); got != 1 {
		t.Fatalf("profile CacheLen = %d, want 1", got)
	}

	r.ClearCache()
	a1, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeArticle,
		Title:    "Same Title",
		Subtitle: "Same Subtitle",
		Seed:     "seed-alpha",
	})
	if err != nil {
		t.Fatalf("article render 1: %v", err)
	}
	a2, err := r.RenderTinkererCard(ogimage.TinkererCard{
		Type:     ogimage.TinkererTypeArticle,
		Title:    "Same Title",
		Subtitle: "Same Subtitle",
		Seed:     "seed-beta",
	})
	if err != nil {
		t.Fatalf("article render 2: %v", err)
	}
	if bytes.Equal(a1, a2) {
		t.Fatal("article cards with different seeds unexpectedly rendered identical bytes")
	}
	if got := r.CacheLen(); got != 2 {
		t.Fatalf("article CacheLen = %d, want 2", got)
	}
}

func BenchmarkRenderCardCacheHit(b *testing.B) {
	r := ogimage.New()
	card := ogimage.DefaultCard("Zero to Shipped on Laravel for Go")
	if _, err := r.RenderCard(card); err != nil {
		b.Fatalf("warm RenderCard: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := r.RenderCard(card); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderCardLongText(b *testing.B) {
	for _, n := range []int{100, 10_000} {
		card := ogimage.DefaultCard(strings.Repeat("W", n))
		b.Run(fmt.Sprintf("len=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := ogimage.RenderCardPNG(card); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
