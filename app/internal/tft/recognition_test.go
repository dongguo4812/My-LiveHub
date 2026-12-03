package tft

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/config"
	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
)

func TestMatchTFTAugmentMirrorsHexMatchingStages(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "TFT_Augment_PowerThrough", Name: "力量通行"},
		{APIName: "TFT_Augment_SecondWind", Name: "Second Wind", Aliases: []string{"复苏之风"}},
	}}
	tests := []struct { name, input, wantAPI string }{
		{name: "raw exact", input: "力量通行", wantAPI: "TFT_Augment_PowerThrough"},
		{name: "normalized exact", input: "Second-Wind", wantAPI: "TFT_Augment_SecondWind"},
		{name: "bidirectional containment", input: "这就是力量通行的效果", wantAPI: "TFT_Augment_PowerThrough"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, reason := matchTFTAugment(index, test.input)
			if got == nil || got.APIName != test.wantAPI {
				t.Fatalf("matchTFTAugment(%q) = %v, reason %q; want %q", test.input, got, reason, test.wantAPI)
			}
		})
	}
}

func TestMatchTFTAugmentRejectsAmbiguousContainment(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "first", Name: "力量通行"},
		{APIName: "second", Name: "力量通行强化"},
	}}
	got, reason := matchTFTAugment(index, "这是力量通行强化版本")
	if got != nil || reason != "名称匹配存在歧义，未自动猜测" {
		t.Fatalf("ambiguous match = %v, reason %q", got, reason)
	}
}

func TestMatchTFTAugmentUsesFirstNormalizedExactMatchLikeHex(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "first", Name: "力量 通行"},
		{APIName: "second", Name: "力量-通行"},
	}}
	got, reason := matchTFTAugment(index, "力量通行")
	if got == nil || got.APIName != "first" || reason != "" {
		t.Fatalf("normalized exact match = %v, reason %q; want first index entry", got, reason)
	}
}

func TestMatchTFTAugmentsConcatenatesOCRLinesAndReturnsOneResult(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{{APIName: "wrapped", Name: "声浪高涨心跳合拍"}}}
	result := ocr.Result{
		Text: "声浪高涨心跳合拍",
		Lines: []ocr.TextLine{
			{Text: "声浪高涨", Confidence: 0.9},
			{Text: "心跳合拍", Confidence: 0.8},
		},
	}
	items := matchTFTAugments(index, result)
	if len(items) != 1 || !items[0].Recognized || items[0].APIName != "wrapped" {
		t.Fatalf("split OCR lines must be concatenated and matched as one Hex-style result: %+v", items)
	}
}

func TestMatchTFTAugmentsJoinsLinesWhenWorkerTextIsMissing(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{{APIName: "wrapped", Name: "力量通行"}}}
	result := ocr.Result{Lines: []ocr.TextLine{{Text: "力量"}, {Text: "通行"}}}
	items := matchTFTAugments(index, result)
	if len(items) != 1 || !items[0].Recognized || items[0].Text != "力量通行" {
		t.Fatalf("line-only OCR response should follow Hex concatenation: %+v", items)
	}
}

func TestMatchTFTAugmentsDoesNotApplyHexExclusiveConfidenceThreshold(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{{APIName: "known", Name: "力量通行"}}}
	items := matchTFTAugments(index, ocr.Result{Lines: []ocr.TextLine{{Text: "力量通行", Confidence: 0.1}}})
	if len(items) != 1 || !items[0].Recognized {
		t.Fatalf("low OCR confidence should not independently reject a Hex-style name match: %+v", items)
	}
}

func TestTFTAugmentIconDataURLUsesOnlyTFTCache(t *testing.T) {
	root := t.TempDir()
	iconPath := filepath.Join(root, "augments", "icons", "sets", "set16", "icon.png")
	if err := os.MkdirAll(filepath.Dir(iconPath), 0700); err != nil { t.Fatal(err) }
	if err := os.WriteFile(iconPath, []byte("png-data"), 0600); err != nil { t.Fatal(err) }
	service := NewTFTService(config.TFTConfig{}, root)
	got := service.augmentIconDataURL("augments/icons/sets/set16/icon.png")
	if !strings.HasPrefix(got, "data:image/png;base64,") { t.Fatalf("expected PNG data URL, got %q", got) }
	if service.augmentIconDataURL("../../outside.png") != "" { t.Fatal("icon path traversal must be rejected") }
	if service.augmentIconDataURL("augments/icons/sets/set16/missing.png") != "" { t.Fatal("missing icon must remain empty") }
}
 
func TestMatchTFTAugmentTreatsSameAPINameAsDistinctChineseNames(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "shared-api", Name: "盲盒甲"},
		{APIName: "shared-api", Name: "盲盒乙"},
	}}
	got, reason := matchTFTAugment(index, "这是盲盒甲和盲盒乙")
	if got != nil || reason != "名称匹配存在歧义，未自动猜测" {
		t.Fatalf("different Chinese names sharing apiName must remain distinct candidates: got=%v reason=%q", got, reason)
	}
}
