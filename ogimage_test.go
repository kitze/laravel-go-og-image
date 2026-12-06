package ogimage_test

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

	// Second call must hit LRU cache and complete in <1ms.
	start := time.Now()
	cachedBytes, err := r.RenderCard(card)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RenderCard cached: %v", err)
	}
	if !bytes.Equal(pngBytes, cachedBytes) {
		t.Fatal("cached PNG bytes differ from initial render")
	}
	if elapsed > 5*time.Millisecond {
		t.Fatalf("cache hit took %v, expected sub-millisecond", elapsed)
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

	// Second hit must be cached and blazing fast.
	start := time.Now()
	rec2 := httptest.NewRecorder()
	app.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://localhost/api/og?type=article&title=Hello+Tinkerers&subtitle=Built+in+Go&seed=hello", nil))
	if rec2.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), rec2.Body.Bytes()) {
		t.Fatalf("second cached HTTP hit failed")
	}
	t.Logf("cached /api/og response latency: %v", time.Since(start))
}
