package lolhex

import (
	"strings"
	"unicode"
)

const (
	MatchReasonExact       = "名称完全匹配"
	MatchReasonNormalized  = "名称规范化匹配"
	MatchReasonContains    = "名称安全包含匹配"
	MatchReasonUnmatched   = "OCR 文本未匹配到海克斯名称"
	MatchReasonAmbiguous   = "存在多个候选海克斯，未自动选择"
)

const mutatedPrefix = "已质变"

type AugmentCandidate struct {
	ID    string `json:"augment_id"`
	Name  string `json:"name"`
	Level string `json:"level,omitempty"`
}

type AugmentMatch struct {
	OCRText   string `json:"ocr_text"`
	Name      string `json:"name,omitempty"`
	AugmentID string `json:"augment_id,omitempty"`
	Level     string `json:"level,omitempty"`
	Reason    string `json:"reason"`
	IsMutated bool   `json:"is_mutated"`
}

// MatchAugment preserves the original OCR text and never guesses when more
// than one distinct augment can satisfy the same matching stage.
func MatchAugment(ocrText string, candidates []AugmentCandidate) AugmentMatch {
	result := AugmentMatch{OCRText: strings.TrimSpace(ocrText), Reason: MatchReasonUnmatched}
	query := strings.TrimSpace(ocrText)
	if strings.HasPrefix(query, mutatedPrefix+"：") || strings.HasPrefix(query, mutatedPrefix+":") {
		result.IsMutated = true
		query = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(query, mutatedPrefix+"："), mutatedPrefix+":"))
	}
	if query == "" || len(candidates) == 0 {
		return result
	}

	stages := []struct {
		reason string
		match  func(string, string) bool
	}{
		{MatchReasonExact, func(a, b string) bool { return a == b }},
		{MatchReasonNormalized, func(a, b string) bool { na, nb := normalizeAugmentName(a), normalizeAugmentName(b); return na != "" && na == nb }},
	}
	for _, stage := range stages {
		matches := matchingCandidates(query, candidates, stage.match)
		if len(matches) > 0 {
			return resolveAugmentMatches(result, matches, stage.reason)
		}
	}

	normalizedQuery := normalizeAugmentName(query)
	if len([]rune(normalizedQuery)) >= 3 {
		matches := matchingCandidates(query, candidates, func(a, b string) bool {
			na, nb := normalizeAugmentName(a), normalizeAugmentName(b)
			return len([]rune(nb)) >= 3 && na != "" && nb != "" && (strings.Contains(na, nb) || strings.Contains(nb, na))
		})
		if len(matches) > 0 {
			return resolveAugmentMatches(result, matches, MatchReasonContains)
		}
	}
	return result
}

func matchingCandidates(query string, candidates []AugmentCandidate, predicate func(string, string) bool) []AugmentCandidate {
	seen := make(map[string]struct{})
	matches := make([]AugmentCandidate, 0, 2)
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate.ID) == "" || strings.TrimSpace(candidate.Name) == "" || !predicate(query, candidate.Name) {
			continue
		}
		if _, exists := seen[candidate.ID]; exists {
			continue
		}
		seen[candidate.ID] = struct{}{}
		matches = append(matches, candidate)
	}
	return matches
}

func resolveAugmentMatches(result AugmentMatch, matches []AugmentCandidate, reason string) AugmentMatch {
	if len(matches) != 1 {
		result.Reason = MatchReasonAmbiguous
		return result
	}
	result.Name = matches[0].Name
	result.AugmentID = matches[0].ID
	result.Level = matches[0].Level
	result.Reason = reason
	return result
}

func normalizeAugmentName(value string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		builder.WriteRune(r)
	}
	return builder.String()
}
