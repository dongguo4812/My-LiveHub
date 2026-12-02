package lolhex

import "testing"

func TestMatchAugmentExactAndPreservesOCRText(t *testing.T) {
	candidates := []AugmentCandidate{{ID: "a1", Name: "火焰飞弹", Level: "kGold"}}
	got := MatchAugment("火焰飞弹", candidates)
	if got.AugmentID != "a1" || got.Name != "火焰飞弹" || got.Level != "kGold" || got.Reason != MatchReasonExact {
		t.Fatalf("unexpected exact match: %+v", got)
	}
	if got.OCRText != "火焰飞弹" || got.IsMutated {
		t.Fatalf("OCR metadata was not preserved: %+v", got)
	}
}

func TestMatchAugmentNormalized(t *testing.T) {
	got := MatchAugment("火焰 飞弹！", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}})
	if got.AugmentID != "a1" || got.Reason != MatchReasonNormalized {
		t.Fatalf("unexpected normalized match: %+v", got)
	}
}

func TestMatchAugmentMutatedPrefix(t *testing.T) {
	for _, input := range []string{"已质变：火焰飞弹", "已质变:火焰飞弹"} {
		got := MatchAugment(input, []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}})
		if !got.IsMutated || got.AugmentID != "a1" || got.Name != "火焰飞弹" || got.OCRText != input {
			t.Fatalf("mutated OCR prefix was not handled: input=%q result=%+v", input, got)
		}
	}
}

func TestMatchAugmentAmbiguousExactAndNormalizedNeverGuess(t *testing.T) {
	tests := []struct {
		name       string
		ocr        string
		candidates []AugmentCandidate
	}{
		{"exact", "火焰飞弹", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}, {ID: "a2", Name: "火焰飞弹"}}},
		{"normalized", "火焰 飞弹", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}, {ID: "a2", Name: "火焰-飞弹"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := MatchAugment(test.ocr, test.candidates)
			if got.Reason != MatchReasonAmbiguous || got.AugmentID != "" || got.Name != "" {
				t.Fatalf("ambiguous candidates must not be selected: %+v", got)
			}
		})
	}
}

func TestMatchAugmentContainsRequiresThreeCharacters(t *testing.T) {
	short := MatchAugment("火焰", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}})
	if short.Reason != MatchReasonUnmatched {
		t.Fatalf("short substring must not match: %+v", short)
	}
	long := MatchAugment("火焰飞弹强化", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}})
	if long.AugmentID != "a1" || long.Reason != MatchReasonContains {
		t.Fatalf("safe contains match failed: %+v", long)
	}
}

func TestMatchAugmentNoTextAndNoCandidates(t *testing.T) {
	if got := MatchAugment(" ", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}}); got.Reason != MatchReasonUnmatched {
		t.Fatalf("empty OCR should remain unmatched: %+v", got)
	}
	if got := MatchAugment("火焰飞弹", nil); got.Reason != MatchReasonUnmatched {
		t.Fatalf("missing index should remain unmatched: %+v", got)
	}
}

func TestMatchAugmentDuplicateRecordsForSameIDAreNotAmbiguous(t *testing.T) {
	got := MatchAugment("火焰飞弹", []AugmentCandidate{{ID: "a1", Name: "火焰飞弹"}, {ID: "a1", Name: "火焰飞弹"}})
	if got.AugmentID != "a1" || got.Reason != MatchReasonExact {
		t.Fatalf("duplicate records for one ID should collapse: %+v", got)
	}
}
