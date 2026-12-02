package tft

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/ocr"
)

type TFTAugmentRecognition struct {
	ImagePath string `json:"image_path"`
	Status string `json:"status"`
	SetNumber int `json:"set_number"`
	RecognizedAt string `json:"recognized_at"`
	Items []TFTAugmentRecognitionItem `json:"items"`
	OCRText string `json:"ocr_text"`
	ThumbnailDataURL string `json:"thumbnail_data_url,omitempty"`
	Error string `json:"error,omitempty"`
}
type TFTAugmentRecognitionItem struct {
	Name string `json:"name,omitempty"`
	APIName string `json:"api_name,omitempty"`
	Icon string `json:"icon,omitempty"`
	IconDataURL string `json:"icon_data_url,omitempty"`
	Level string `json:"level,omitempty"`
	Box []ocr.Point `json:"box,omitempty"`
	Text string `json:"text"`
	OCRConfidence float64 `json:"ocr_confidence"`
	MatchConfidence float64 `json:"match_confidence"`
	Recognized bool `json:"recognized"`
	Reason string `json:"reason,omitempty"`
}

// normalizeTFTRecognitionText mirrors LOL Hex norm_name(): retain Unicode
// letters and numbers, and remove whitespace, punctuation, symbols and underscores.
func normalizeTFTRecognitionText(value string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

// matchTFTAugment mirrors LOL Hex match_asset(): raw exact match first,
// normalized exact match second, then safe bidirectional containment. TFT
// applies the same matching sequence to the concatenated OCR text; only canonical names are matched.
func matchTFTAugment(index TFTAugmentIndex, text string) (*TFTAugmentRecord, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, "OCR 未识别到名称"
	}
	// Match LOL Hex exactly: raw exact name, normalized exact name (first
	// index entry wins), then bidirectional containment (only one unique ID).
	for i := range index.Augments {
		if strings.TrimSpace(index.Augments[i].Name) == text {
			return &index.Augments[i], ""
		}
	}
	normalized := normalizeTFTRecognitionText(text)
	if normalized == "" {
		return nil, "OCR 预处理后名称为空"
	}
	normalizedNames := make([]string, len(index.Augments))
	for i := range index.Augments {
		normalizedNames[i] = normalizeTFTRecognitionText(index.Augments[i].Name)
	}
	for i, name := range normalizedNames {
		if name == normalized {
			return &index.Augments[i], ""
		}
	}
	matches := make(map[string]*TFTAugmentRecord)
	for i, name := range normalizedNames {
		if len([]rune(name)) >= 3 && (strings.Contains(normalized, name) || strings.Contains(name, normalized)) {
			matches[index.Augments[i].APIName] = &index.Augments[i]
		}
	}
	if len(matches) == 1 {
		for _, record := range matches {
			return record, ""
		}
	}
	if len(matches) > 1 {
		return nil, "名称匹配存在歧义，未自动猜测"
	}
	return nil, "OCR 文本未匹配到海克斯名称"
}

func matchTFTAugments(index TFTAugmentIndex, result ocr.Result) []TFTAugmentRecognitionItem {
	// LOL Hex recognizes one concatenated OCR string per screenshot. The
	// shared worker returns the same string; this fallback preserves that
	// contract for older worker responses that contain lines only.
	text := strings.TrimSpace(result.Text)
	if text == "" && len(result.Lines) > 0 {
		var combined strings.Builder
		for _, line := range result.Lines {
			combined.WriteString(strings.TrimSpace(line.Text))
		}
		text = combined.String()
	}
	if text == "" && result.Error == "" {
		return nil
	}
	item := TFTAugmentRecognitionItem{Text: text}
	count := 0
	for _, line := range result.Lines {
		if strings.TrimSpace(line.Text) == "" {
			continue
		}
		item.OCRConfidence += line.Confidence
		count++
	}
	if count > 0 {
		item.OCRConfidence /= float64(count)
	}
	match, reason := matchTFTAugment(index, text)
	if match != nil {
		item.Name, item.APIName, item.Icon, item.Level = match.Name, match.APIName, match.Icon, match.Level
		item.MatchConfidence, item.Recognized = 1, true
	} else {
		item.Reason = reason
	}
	return []TFTAugmentRecognitionItem{item}
}

func (s *TFTService) RecognizeAugmentScreenshot(ctx context.Context, imagePath string) (TFTAugmentRecognition, error) {
	if s == nil || s.ocrService == nil { return TFTAugmentRecognition{}, errors.New("共享 OCR 服务不可用") }
	if ctx == nil { return TFTAugmentRecognition{}, errors.New("识别上下文不可用") }
	if info, err := os.Stat(imagePath); err != nil || info.IsDir() { return TFTAugmentRecognition{}, errors.New("截图文件不存在或无效") }
	index, err := s.GetAugmentIndex()
	if err != nil { return TFTAugmentRecognition{}, err }
	if index.SetNumber <= 0 || len(index.Augments) == 0 { return TFTAugmentRecognition{}, errors.New("请先更新当前 Set 的海克斯索引") }
	s.logf("[TFT] OCR 开始：Set=%d image=%s index_entries=%d", index.SetNumber, filepath.Base(imagePath), len(index.Augments))
	ocrResult, err := s.recognizeImage(ctx, imagePath)
	if err != nil { s.logf("[TFT] 共享 OCR 调用失败：%v", err); return TFTAugmentRecognition{}, err }
	if ocrResult.Error != "" && len(ocrResult.Lines) == 0 { return TFTAugmentRecognition{}, errors.New(ocrResult.Error) }
	items := matchTFTAugments(index, ocrResult)
	for i := range items {
		if items[i].Recognized { items[i].IconDataURL = s.augmentIconDataURL(items[i].Icon) }
	}
	status := "unrecognized"
	for _, item := range items { if item.Recognized { status = "recognized"; break } }
	s.logf("[TFT] OCR 处理完成：Set=%d status=%s ocr_lines=%d matched=%d", index.SetNumber, status, len(ocrResult.Lines), countRecognizedTFTItems(items))
	return TFTAugmentRecognition{ImagePath:imagePath, Status:status, SetNumber:index.SetNumber, RecognizedAt:time.Now().UTC().Format(time.RFC3339Nano), Items:items, OCRText:ocrResult.Text}, nil
}

func (s *TFTService) augmentIconDataURL(icon string) string {
	if s == nil || strings.TrimSpace(icon) == "" { return "" }
	relative := filepath.Clean(filepath.FromSlash(icon))
	if relative == "." || filepath.IsAbs(relative) || relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) { return "" }
	fullPath := filepath.Join(s.rootDir, "cache", relative)
	data, err := os.ReadFile(fullPath)
	if err != nil || len(data) == 0 { return "" }
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}