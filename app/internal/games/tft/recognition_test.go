package tft

import (
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/ocr"
)

func TestMatchTFTAugmentMirrorsHexMatchingStages(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{
		{APIName: "TFT_Augment_PowerThrough", Name: "力量通行"},
		{APIName: "TFT_Augment_SecondWind", Name: "复苏之风", Aliases: []string{"Second Wind"}},
	}}
	tests := []struct {
		name, input, wantAPI string
	}{
		{name: "raw exact", input: "力量通行", wantAPI: "TFT_Augment_PowerThrough"},
		{name: "normalized exact alias", input: "Second-Wind", wantAPI: "TFT_Augment_SecondWind"},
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

func TestMatchTFTAugmentsDoesNotApplyHexExclusiveConfidenceThreshold(t *testing.T) {
	index := TFTAugmentIndex{Augments: []TFTAugmentRecord{{APIName: "known", Name: "力量通行"}}}
	items := matchTFTAugments(index, ocr.Result{Lines: []ocr.TextLine{{Text: "力量通行", Confidence: 0.1}}})
	if len(items) != 1 || !items[0].Recognized {
		t.Fatalf("low OCR confidence should not independently reject a Hex-style name match: %+v", items)
	}
}
