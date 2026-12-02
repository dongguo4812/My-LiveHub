package tft

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestTFTRankIconURLAllowsOnlyKnownTiers(t *testing.T) {
	for _, tier := range tftRankIconTiers {
		url, ok := tftRankIconURL(tier)
		if !ok || url != tftRankIconBaseURL+"tft_regalia_"+tier+".png" {
			t.Fatalf("unexpected icon URL for %q: %q, allowed=%v", tier, url, ok)
		}
	}
	for _, tier := range []string{"", "../iron", "provisional", "CHALLENGER?x=1"} {
		if url, ok := tftRankIconURL(tier); ok || url != "" {
			t.Fatalf("unexpectedly accepted invalid tier %q: %q", tier, url)
		}
	}
}

func TestCropRankIconPNGTrimsMarginsAndKeepsSquareCanvas(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 12, 10))
	// Visible artwork is 6x4, deliberately not square. Trimming must retain
	// those exact dimensions and center it on a 6x6 transparent canvas.
	for y := 3; y < 7; y++ {
		for x := 2; x < 8; x++ {
			source.SetNRGBA(x, y, color.NRGBA{R: 220, G: 40, B: 30, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}

	got, err := cropRankIconPNG(encoded.Bytes())
	if err != nil {
		t.Fatalf("cropRankIconPNG() error = %v", err)
	}
	result, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("decode cropped PNG: %v", err)
	}
	if result.Bounds().Dx() != 6 || result.Bounds().Dy() != 6 {
		t.Fatalf("cropped canvas = %v, want 6x6 square", result.Bounds())
	}

	minX, minY := 6, 6
	maxX, maxY := -1, -1
	visible := 0
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			_, _, _, alpha := result.At(x, y).RGBA()
			if alpha == 0 {
				continue
			}
			visible++
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if visible != 24 || maxX-minX+1 != 6 || maxY-minY+1 != 4 {
		t.Fatalf("visible artwork bounds = (%d,%d)-(%d,%d), pixels=%d; want 6x4 and 24 pixels", minX, minY, maxX, maxY, visible)
	}
}

func TestCropRankIconPNGRejectsFullyTransparentImage(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	if _, err := cropRankIconPNG(encoded.Bytes()); err == nil {
		t.Fatal("expected fully transparent image to be rejected")
	}
}
