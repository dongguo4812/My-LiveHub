package tft

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"errors"
	"log"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/dongguo4812/My-LiveHub/app/internal/games/ocr"
)

type TFTAugmentRecognition struct {
	ImagePath string `json:"image_path"`
	Status string `json:"status"`
	SetNumber int `json:"set_number"`
	RecognizedAt string `json:"recognized_at"`
	Items []TFTAugmentRecognitionItem `json:"items"`
	OCRText string `json:"ocr_text"`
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
}

func normalizeTFTRecognitionText(value string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) { continue }
		out.WriteRune(r)
	}
	return out.String()
}

// Exact normalized aliases only: incomplete or ambiguous OCR is never guessed.
func matchTFTAugments(index TFTAugmentIndex, result ocr.Result) []TFTAugmentRecognitionItem {
	items := make([]TFTAugmentRecognitionItem, 0, len(result.Lines))
	for _, line := range result.Lines {
		text := strings.TrimSpace(line.Text)
		normalized := normalizeTFTRecognitionText(text)
		if normalized == "" { continue }
		var match *TFTAugmentRecord
		bestLength := 0
		ambiguous := false
		for i := range index.Augments {
			record := &index.Augments[i]
			for _, alias := range uniqueTFTStrings(append([]string{record.Name, record.APIName}, record.Aliases...)) {
				candidate := normalizeTFTRecognitionText(alias)
				if len(candidate) < 2 || !strings.Contains(normalized, candidate) { continue }
				if len(candidate) > bestLength {
					match, bestLength, ambiguous = record, len(candidate), false
				} else if len(candidate) == bestLength && match != nil && match.APIName != record.APIName {
					ambiguous = true
				}
			}
		}
		item := TFTAugmentRecognitionItem{Text: text, OCRConfidence: line.Confidence, Box: line.Box}
		if match != nil && !ambiguous && line.Confidence >= 0.75 {
			item.Name, item.APIName, item.Icon, item.Level = match.Name, match.APIName, match.Icon, match.Level
			item.MatchConfidence, item.Recognized = 1, true
		}
		items = append(items, item)
	}
	return items
}

func (s *TFTService) RecognizeAugmentScreenshot(ctx context.Context, imagePath string) (TFTAugmentRecognition, error) {
	if s == nil || s.ocrService == nil { return TFTAugmentRecognition{}, errors.New("共享 OCR 服务不可用") }
	if ctx == nil { return TFTAugmentRecognition{}, errors.New("识别上下文不可用") }
	if info, err := os.Stat(imagePath); err != nil || info.IsDir() { return TFTAugmentRecognition{}, errors.New("截图文件不存在或无效") }
	index, err := s.GetAugmentIndex()
	if err != nil { return TFTAugmentRecognition{}, err }
	if index.SetNumber <= 0 || len(index.Augments) == 0 { return TFTAugmentRecognition{}, errors.New("请先更新当前 Set 的海克斯索引") }
	log.Printf("[TFT] OCR 开始：Set=%d image=%s index_entries=%d", index.SetNumber, filepath.Base(imagePath), len(index.Augments))
	ocrResult, err := s.recognizeImage(ctx, imagePath)
	if err != nil { log.Printf("[TFT] 共享 OCR 调用失败：%v", err); return TFTAugmentRecognition{}, err }
	if ocrResult.Error != "" && len(ocrResult.Lines) == 0 { return TFTAugmentRecognition{}, errors.New(ocrResult.Error) }
	items := matchTFTAugments(index, ocrResult)
	for i := range items {
		if items[i].Recognized { items[i].IconDataURL = s.augmentIconDataURL(items[i].Icon) }
	}
	status := "unrecognized"
	for _, item := range items { if item.Recognized { status = "recognized"; break } }
	log.Printf("[TFT] OCR 处理完成：Set=%d status=%s ocr_lines=%d matched=%d", index.SetNumber, status, len(ocrResult.Lines), countRecognizedTFTItems(items))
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