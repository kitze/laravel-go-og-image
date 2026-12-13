// Package ogimage renders 1200x630 PNG OpenGraph social cards in pure Go using
// embedded DejaVu TrueType fonts, anti-aliased gradients/frames/curves, and an
// in-memory LRU/TTL cache.
//
// Supports both clean editorial cards (for ZTS & general sites) and the exact
// deterministic seeded generative artwork renderer matching Tinkerer Club's
// /api/og (article, profile, page, and project variants).
package ogimage

import (
	"context"
	"embed"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/web"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

const (
	DefaultWidth          = 1200
	DefaultHeight         = 630
	MinDimension          = 200
	MaxDimension          = 2400
	DefaultCacheCapacity  = 256
	DefaultCacheTTL       = time.Hour
	DefaultCacheControl   = "public, max-age=86400, stale-while-revalidate=604800"
	ImmutableCacheControl = "public, max-age=31536000, immutable"
	ProfileCacheControl   = "public, max-age=3600, stale-while-revalidate=86400"
)

//go:embed fonts/*.ttf
var embeddedFonts embed.FS

var (
	fontsOnce   sync.Once
	fontRegular *opentype.Font
	fontBold    *opentype.Font
	fontMono    *opentype.Font
	fontsErr    error
)

func loadEmbeddedFonts() error {
	fontsOnce.Do(func() {
		parse := func(path string) (*opentype.Font, error) {
			data, err := embeddedFonts.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("ogimage: read embedded font %s: %w", path, err)
			}
			f, err := opentype.Parse(data)
			if err != nil {
				return nil, fmt.Errorf("ogimage: parse font %s: %w", path, err)
			}
			return f, nil
		}
		if fontRegular, fontsErr = parse("fonts/DejaVuSans.ttf"); fontsErr != nil {
			return
		}
		if fontBold, fontsErr = parse("fonts/DejaVuSans-Bold.ttf"); fontsErr != nil {
			return
		}
		if fontMono, fontsErr = parse("fonts/DejaVuSansMono.ttf"); fontsErr != nil {
			return
		}
	})
	return fontsErr
}

func newFace(f *opentype.Font, size float64) (font.Face, error) {
	return opentype.NewFace(f, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
}

// Config configures the ogimage Renderer Laravel package.
type Config struct {
	DefaultWidth   int
	DefaultHeight  int
	CacheCapacity  int
	CacheTTL       time.Duration
	CacheControl   string
	DefaultAppName string
}

// DefaultConfig returns sensible defaults for 1200x630 OpenGraph cards.
func DefaultConfig() Config {
	return Config{
		DefaultWidth:   DefaultWidth,
		DefaultHeight:  DefaultHeight,
		CacheCapacity:  DefaultCacheCapacity,
		CacheTTL:       DefaultCacheTTL,
		CacheControl:   DefaultCacheControl,
		DefaultAppName: "Tinkerer Club",
	}
}

func (cfg *Config) normalizeCache() {
	if cfg.CacheCapacity <= 0 {
		cfg.CacheCapacity = DefaultCacheCapacity
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = DefaultCacheTTL
	}
}

// Renderer renders and caches OpenGraph PNG images and implements laravel.Package.
type Renderer struct {
	configure []func(*Config)
	cfg       Config
	cache     *lruCache
}

// New creates a new ogimage Renderer package.
func New(configure ...func(*Config)) *Renderer {
	cfg := DefaultConfig()
	for _, fn := range configure {
		if fn != nil {
			fn(&cfg)
		}
	}
	cfg.normalizeCache()
	return &Renderer{
		configure: configure,
		cfg:       cfg,
		cache:     newLRUCache(cfg.CacheCapacity, cfg.CacheTTL),
	}
}

// Register installs ogimage into a Laravel application and validates embedded fonts.
func (r *Renderer) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := DefaultConfig()
	cfg.DefaultWidth = env.Int("OG_IMAGE_WIDTH", DefaultWidth)
	cfg.DefaultHeight = env.Int("OG_IMAGE_HEIGHT", DefaultHeight)
	cfg.CacheCapacity = env.Int("OG_IMAGE_CACHE_CAPACITY", DefaultCacheCapacity)
	ttlSecs := env.Int("OG_IMAGE_CACHE_TTL_SECS", int(DefaultCacheTTL/time.Second))
	if ttlSecs > 0 {
		cfg.CacheTTL = time.Duration(ttlSecs) * time.Second
	}
	cfg.CacheControl = env.String("OG_IMAGE_CACHE_CONTROL", DefaultCacheControl)
	cfg.DefaultAppName = env.String("APP_NAME", "Tinkerer Club")

	for _, fn := range r.configure {
		if fn != nil {
			fn(&cfg)
		}
	}
	cfg.normalizeCache()

	if err := ValidateDimensions(cfg.DefaultWidth, cfg.DefaultHeight); err != nil {
		return err
	}
	if err := loadEmbeddedFonts(); err != nil {
		return err
	}

	r.cfg = cfg
	r.cache = newLRUCache(cfg.CacheCapacity, cfg.CacheTTL)
	app.Services(r)
	return nil
}

// From returns the registered ogimage *Renderer from ctx.
func From(ctx context.Context) *Renderer {
	return laravel.ServicesOf[*Renderer](ctx)
}

// Config returns the active Renderer configuration.
func (r *Renderer) Config() Config { return r.cfg }

// ClearCache evicts all cached OG PNGs.
func (r *Renderer) ClearCache() {
	if r.cache != nil {
		r.cache.Clear()
	}
}

// CacheLen returns the number of entries currently in the LRU cache.
func (r *Renderer) CacheLen() int {
	if r.cache == nil {
		return 0
	}
	return r.cache.Len()
}

// Response builds a Laravel *web.Response serving a PNG image with caching headers.
func Response(pngBytes []byte, cacheControl string) *web.Response {
	if strings.TrimSpace(cacheControl) == "" {
		cacheControl = DefaultCacheControl
	}
	return &web.Response{
		Status: http.StatusOK,
		Header: http.Header{
			"Content-Type":           {"image/png"},
			"Cache-Control":          {cacheControl},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body: pngBytes,
	}
}

// ServeCard renders (or serves cached) card as a PNG *web.Response.
func (r *Renderer) ServeCard(card Card) *web.Response {
	pngBytes, err := r.RenderCard(card)
	if err != nil {
		return web.Fail(err)
	}
	return Response(pngBytes, r.cfg.CacheControl)
}

// ServeTinkererOG handles Tinkerer Club's `GET /api/og?type=&title=&subtitle=&seed=`
// endpoint directly, matching apps/web/src/app/api/og/route.tsx headers & defaults.
func (r *Renderer) ServeTinkererOG(req *web.Request) *web.Response {
	if req == nil || req.URL == nil {
		return &web.Response{
			Status: http.StatusBadRequest,
			Header: http.Header{
				"Content-Type":           {"text/plain; charset=utf-8"},
				"Cache-Control":          {"no-store"},
				"X-Content-Type-Options": {"nosniff"},
			},
			Body: []byte("invalid request"),
		}
	}
	q, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return &web.Response{
			Status: http.StatusBadRequest,
			Header: http.Header{
				"Content-Type":           {"text/plain; charset=utf-8"},
				"Cache-Control":          {"no-store"},
				"X-Content-Type-Options": {"nosniff"},
			},
			Body: []byte("invalid query parameters"),
		}
	}
	appName := r.cfg.DefaultAppName
	if strings.TrimSpace(appName) == "" {
		appName = "Tinkerer Club"
	}
	opts := TinkererCard{
		Type:     TinkererCardType(strings.ToLower(strings.TrimSpace(q.Get("type")))),
		Title:    q.Get("title"),
		Subtitle: q.Get("subtitle"),
		Seed:     q.Get("seed"),
		AppName:  appName,
	}
	pngBytes, err := r.RenderTinkererCard(opts)
	if err != nil {
		return web.Fail(err)
	}
	cc := ImmutableCacheControl
	if opts.Type == TinkererTypeProfile {
		cc = ProfileCacheControl
	}
	return Response(pngBytes, cc)
}

// ValidateDimensions validates output dimensions against [MinDimension..MaxDimension].
func ValidateDimensions(width, height int) error {
	if width < MinDimension || width > MaxDimension {
		return fmt.Errorf("ogimage: width %d must be between %d and %d", width, MinDimension, MaxDimension)
	}
	if height < MinDimension || height > MaxDimension {
		return fmt.Errorf("ogimage: height %d must be between %d and %d", height, MinDimension, MaxDimension)
	}
	return nil
}
