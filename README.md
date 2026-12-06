# laravel-go-og-image

[![Go Reference](https://pkg.go.dev/badge/github.com/kitze/laravel-go-og-image.svg)](https://pkg.go.dev/github.com/kitze/laravel-go-og-image)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Pure-Go dynamic 1200x630 OpenGraph PNG image renderer with embedded TTF fonts, LRU/TTL caching, and zero Node or Chromium dependencies for Laravel for Go.

Built for [Laravel for Go (`go.laravel.com`)](https://go.laravel.com).

## Installation

```bash
go get github.com/kitze/laravel-go-og-image
```

## Key Features

- Pure-Go 1200x630 PNG rendering with embedded DejaVu Sans TTF fonts — zero Node.js, Satori, or Chromium.
- Built-in LRU + TTL in-memory cache with ETag / `304 Not Modified` HTTP caching support.
- Editorial cards (`DefaultCard`) and deterministic seeded artwork cards (`TinkererCard`, `ArticleArtwork`).
- Drop-in Laravel package exposing `ogimage.From(r)` for `/opengraph-image` handlers.

## Quick Start

Register the package in your Laravel for Go `bootstrap/app.go`:

```go
package bootstrap

import (
	"github.com/kitze/laravel-go-og-image"
	laravel "go.laravel.com"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			ogimage.New(),
		},
	}
}

// Render a PNG card inside a route handler:
// pngBytes, err := ogimage.From(r).RenderCard(ogimage.DefaultCard("Hello World"))
```

## Verification

```bash
go vet ./...
go test -race -count=1 ./...
```

## License

MIT — see [LICENSE](LICENSE).
