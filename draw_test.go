package ogimage

import (
	"image"
	"image/color"
	"testing"
)

func TestDrawRoundedRectFractionalSkipTerminates(t *testing.T) {
	t.Parallel()

	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	// Fractional x+w-margin (.7) previously caused an infinite loop when fillAlpha == 0.
	drawRoundedRect(img, 10, 10, 100.7, 100.7, 8,
		color.RGBA{}, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 1.0, 2.0)
}
