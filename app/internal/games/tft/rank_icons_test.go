package tft

import (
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
