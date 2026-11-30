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

func TestCropTransparentPNGRemovesOnlyTransparentMargins(t *testing.T) {
	original := image.NewRGBA(image.Rect(0, 0, 12, 10))
	original.SetRGBA(3, 2, color.RGBA{R: 255, A: 128})
	original.SetRGBA(8, 7, color.RGBA{B: 255, A: 255})
	var input bytes.Buffer
	if err := png.Encode(&input, original); err != nil { t.Fatal(err) }

	croppedData, err := cropTransparentPNG(input.Bytes())
	if err != nil { t.Fatal(err) }
	cropped, err := png.Decode(bytes.NewReader(croppedData))
	if err != nil { t.Fatal(err) }
	if got := cropped.Bounds(); got != image.Rect(0, 0, 6, 6) {
		t.Fatalf("unexpected cropped bounds: %v", got)
	}
	if _, _, _, alpha := cropped.At(0, 0).RGBA(); alpha == 0 {
		t.Fatal("partially transparent edge pixel was lost")
	}
}

func TestCropTransparentPNGRejectsFullyTransparentImage(t *testing.T) {
	var input bytes.Buffer
	if err := png.Encode(&input, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil { t.Fatal(err) }
	if _, err := cropTransparentPNG(input.Bytes()); err == nil {
		t.Fatal("expected fully transparent image to be rejected")
	}
}
