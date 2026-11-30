package tft

import (
	"testing"
	"os"
	"path/filepath"
	"strings"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/ocr"
	"github.com/dongguo4812/My-LiveHub/app/internal/config"
)

func TestMatchTFTAugmentsRequiresExactUnambiguousAliasAndGoodOCRConfidence(t *testing.T) {
	index := TFTAugmentIndex{SetNumber: 16, Augments: []TFTAugmentRecord{
		{APIName: "Set16_Augment_A", Name: "强化经济", Aliases: []string{"经济强化"}},
		{APIName: "Set16_Augment_B", Name: "强化战力", Aliases: []string{"战力强化"}},
	}}
	got := matchTFTAugments(index, ocr.Result{Lines: []ocr.TextLine{
		{Text: "强化经济", Confidence: .96},
		{Text: "强化战", Confidence: .98},
		{Text: "强化战力", Confidence: .60},
	}})
	if len(got) != 3 { t.Fatalf("got %d recognition lines", len(got)) }
	if !got[0].Recognized || got[0].APIName != "Set16_Augment_A" { t.Fatalf("exact alias was not matched: %+v", got[0]) }
	if got[1].Recognized { t.Fatalf("partial text must not be guessed: %+v", got[1]) }
	if got[2].Recognized { t.Fatalf("low confidence OCR must remain unrecognized: %+v", got[2]) }
}

func TestMatchTFTAugmentsMarksAmbiguousAliasesUnrecognized(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "A", Name: "强化经济"},
		{APIName: "B", Name: "强化经济"},
	}}
	got := matchTFTAugments(index, ocr.Result{Lines: []ocr.TextLine{{Text: "强化经济", Confidence: .99}}})
	if len(got) != 1 || got[0].Recognized { t.Fatalf("ambiguous match must remain unrecognized: %+v", got) }
}

func TestTFTAugmentIconDataURLUsesOnlyTFTCache(t *testing.T) {
	root := t.TempDir()
	iconPath := filepath.Join(root, "cache", "augments", "sets", "set16", "icon.png")
	if err := os.MkdirAll(filepath.Dir(iconPath), 0700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(iconPath, []byte("png-data"), 0600); err != nil { t.Fatal(err) }
	service := NewTFTService(config.TFTConfig{}, root)
	got := service.augmentIconDataURL("augments/sets/set16/icon.png")
	if !strings.HasPrefix(got, "data:image/png;base64,") { t.Fatalf("expected PNG data URL, got %q", got) }
	if service.augmentIconDataURL("../../outside.png") != "" { t.Fatal("icon path traversal must be rejected") }
	if service.augmentIconDataURL("augments/sets/set16/missing.png") != "" { t.Fatal("missing icon must remain empty") }
}
