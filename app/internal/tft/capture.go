package tft

import (
	"context"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type TFTCaptureRegion struct { X int `json:"x"`; Y int `json:"y"`; Width int `json:"width"`; Height int `json:"height"` }
type TFTRecognitionHistory struct { Items []TFTAugmentRecognition `json:"items"` }
func (s *TFTService) captureRegionPath() string { return filepath.Join(s.cacheDir,"capture","region.json") }
func (s *TFTService) recognitionHistoryPath() string { return filepath.Join(s.augmentDataDir(),"recognition-history.json") }
func (s *TFTService) GetCaptureRegion() (TFTCaptureRegion,error) {
	if s==nil || s.cacheDir=="" { return TFTCaptureRegion{},errors.New("TFT 数据目录不可用") }
	raw,err:=os.ReadFile(s.captureRegionPath()); if errors.Is(err,os.ErrNotExist) { return TFTCaptureRegion{},nil }; if err!=nil{return TFTCaptureRegion{},err}
	var region TFTCaptureRegion; if err=json.Unmarshal(raw,&region);err!=nil{return TFTCaptureRegion{},err}; return region,nil
}
func (s *TFTService) UpdateCaptureRegion(region TFTCaptureRegion) (TFTCaptureRegion,error) {
	if s==nil || s.cacheDir=="" { return TFTCaptureRegion{},errors.New("TFT 数据目录不可用") }
	if region.X<0 || region.Y<0 || region.Width<80 || region.Height<80 || region.Width>4096 || region.Height>4096 { return TFTCaptureRegion{},errors.New("截图选区无效：坐标不能为负，宽高必须在 80 到 4096 像素之间") }
	path:=s.captureRegionPath(); if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return TFTCaptureRegion{},err}
	raw,err:=json.MarshalIndent(region,"","  ");if err!=nil{return TFTCaptureRegion{},err}
	tmp,err:=os.CreateTemp(filepath.Dir(path),"region-*.tmp");if err!=nil{return TFTCaptureRegion{},err};name:=tmp.Name()
	if _,err=tmp.Write(raw);err==nil{err=tmp.Sync()};if closeErr:=tmp.Close();err==nil{err=closeErr};if err==nil{err=os.Rename(name,path)}
	if err!=nil{_ = os.Remove(name);return TFTCaptureRegion{},err};return region,nil
}
func (s *TFTService) readRecognitionHistory() ([]TFTAugmentRecognition, error) {
	if s == nil || s.cacheDir == "" { return nil, errors.New("TFT 数据目录不可用") }
	raw, err := os.ReadFile(s.recognitionHistoryPath())
	if errors.Is(err, os.ErrNotExist) { return []TFTAugmentRecognition{}, nil }
	if err != nil { return nil, err }
	var history TFTRecognitionHistory
	if err := json.Unmarshal(raw, &history); err != nil { return nil, err }
	if history.Items == nil { history.Items = []TFTAugmentRecognition{} }
	return history.Items, nil
}

func (s *TFTService) writeRecognitionHistory(items []TFTAugmentRecognition) error {
	path := s.recognitionHistoryPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil { return err }
	raw, err := json.MarshalIndent(TFTRecognitionHistory{Items: items}, "", "  ")
	if err != nil { return err }
	tmp, err := os.CreateTemp(filepath.Dir(path), "recognition-history-*.tmp")
	if err != nil { return err }
	tmpName := tmp.Name()
	if _, err = tmp.Write(raw); err == nil { err = tmp.Sync() }
	if closeErr := tmp.Close(); err == nil { err = closeErr }
	if err == nil { err = os.Rename(tmpName, path) }
	if err != nil { _ = os.Remove(tmpName); return err }
	return nil
}

// GetRecognitionHistory returns a consistent snapshot while capture or cleanup is running.
func (s *TFTService) GetRecognitionHistory() ([]TFTAugmentRecognition, error) {
	if s == nil { return nil, errors.New("TFT 数据目录不可用") }
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	items, err := s.readRecognitionHistory()
	if err != nil { return nil, err }
	updated := false
	for i := range items {
		if items[i].ThumbnailDataURL != "" { continue }
		candidate, pathErr := s.recognitionScreenshotPath(items[i].ImagePath)
		if pathErr != nil { continue }
		data, readErr := os.ReadFile(candidate)
		if readErr != nil { continue }
		if thumbnail := tftScreenshotThumbnailDataURL(data); thumbnail != "" {
			items[i].ThumbnailDataURL = thumbnail
			updated = true
		}
	}
	if updated {
		if err := s.writeRecognitionHistory(items); err != nil {
			return nil, fmt.Errorf("保存截图缩略图缓存失败：%w", err)
		}
	}
	return items, nil
}

// saveRecognitionHistory is called while captureMu is held by the recognition pipeline.
func (s *TFTService) saveRecognitionHistory(item TFTAugmentRecognition) error {
	items, err := s.readRecognitionHistory()
	if err != nil { return err }
	items = append([]TFTAugmentRecognition{item}, items...)
	if len(items) > 50 { items = items[:50] }
	return s.writeRecognitionHistory(items)
}

// recognitionScreenshotPath accepts only a direct screenshot filename in TFT's
// own screenshots directory; arbitrary paths supplied by the UI are rejected.
func (s *TFTService) recognitionScreenshotPath(imagePath string) (string, error) {
	dir := filepath.Clean(filepath.Join(s.augmentDataDir(), "screenshots"))
	candidate := filepath.Clean(strings.TrimSpace(imagePath))
	if candidate == "" || filepath.Base(candidate) == "." || filepath.Dir(candidate) != dir ||
		!strings.HasPrefix(filepath.Base(candidate), "tft-") || strings.ToLower(filepath.Ext(candidate)) != ".png" {
		return "", errors.New("截图路径无效")
	}
	return candidate, nil
}

// DeleteRecognition removes one recognition record first, then its corresponding screenshot.
func (s *TFTService) DeleteRecognition(imagePath string) error {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" { return errors.New("TFT 数据目录不可用") }
	candidate, err := s.recognitionScreenshotPath(imagePath)
	if err != nil { return err }
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	items, err := s.readRecognitionHistory()
	if err != nil { return err }
	filtered := make([]TFTAugmentRecognition, 0, len(items))
	for _, item := range items {
		if filepath.Clean(item.ImagePath) != candidate { filtered = append(filtered, item) }
	}
	if len(filtered) == len(items) { return errors.New("未找到对应的识别记录") }
	if err := s.writeRecognitionHistory(filtered); err != nil { return fmt.Errorf("保存删除后的识别记录失败：%w", err) }
	if err := os.Remove(candidate); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("识别记录已删除，但截图文件删除失败：%w", err)
	}
	s.captureGeneration++
	return nil
}


func (s *TFTService) MoveRecognition(imagePath, direction string) error {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" { return errors.New("TFT 数据目录不可用") }
	candidate, err := s.recognitionScreenshotPath(imagePath)
	if err != nil { return err }
	if direction != "up" && direction != "down" { return errors.New("截图排序方向无效") }
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	items, err := s.readRecognitionHistory()
	if err != nil { return err }
	index := -1
	for i := range items {
		if filepath.Clean(items[i].ImagePath) == candidate { index = i; break }
	}
	if index < 0 { return errors.New("未找到对应的识别记录") }
	target := index - 1
	if direction == "down" { target = index + 1 }
	if target < 0 || target >= len(items) { return nil }
	items[index], items[target] = items[target], items[index]
	return s.writeRecognitionHistory(items)
}

// ClearRecognitionHistoryAndScreenshots clears only TFT recognition history and
// captured screenshots. It deliberately preserves Set indexes and icon caches.
func (s *TFTService) ClearRecognitionHistoryAndScreenshots() error {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" { return errors.New("TFT 数据目录不可用") }
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	if err := s.writeRecognitionHistory([]TFTAugmentRecognition{}); err != nil {
		return fmt.Errorf("清空识别记录失败：%w", err)
	}
	s.emitEvent("tft:recognition-cleared", []TFTAugmentRecognition{})
	s.captureGeneration++
	dir := filepath.Join(s.augmentDataDir(), "screenshots")
	if err := os.MkdirAll(dir, 0700); err != nil { return err }
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) { return nil }
	if err != nil { return err }
	var failures []error
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if removeErr := os.RemoveAll(path); removeErr != nil { failures = append(failures, fmt.Errorf("删除 %s 失败：%w", entry.Name(), removeErr)) }
	}
	return errors.Join(failures...)
}
type tftCaptureResult struct {
	result TFTAugmentRecognition
	err error
}

func (s *TFTService) CaptureAndRecognize(ctx context.Context) (TFTAugmentRecognition,error) {
	if s==nil || ctx==nil { return TFTAugmentRecognition{},errors.New("TFT 截图服务不可用") }
	s.mu.RLock()
	selector:=s.screenshotSelector
	s.mu.RUnlock()
	if selector==nil { return TFTAugmentRecognition{},errors.New("共享截图选择器尚未配置") }
	for { select { case <-s.captureResults: default: goto drained } }
	drained:
	if err:=selector.Trigger();err!=nil{return TFTAugmentRecognition{},err}
	select {
	case <-ctx.Done(): return TFTAugmentRecognition{},ctx.Err()
	case result:=<-s.captureResults: return result.result,result.err
	}
}

func (s *TFTService) watchSharedScreenshots(ctx context.Context) {
	s.mu.RLock()
	selector:=s.screenshotSelector
	s.mu.RUnlock()
	if selector==nil { s.logf("[TFT] 共享截图选择器未配置，F1识别不可用"); return }
	for {
		select {
		case <-ctx.Done(): return
		case path,ok:=<-selector.Events():
			if !ok { return }
			result,err:=s.recognizeSelectedScreenshot(ctx,path)
			if err!=nil {
				s.logf("[TFT] 共享截图 OCR 识别失败：%v",err)
				s.mu.Lock(); s.health.Error="F1 海克斯截图识别失败："+err.Error(); s.mu.Unlock()
			} else {
				s.logf("[TFT] F1 截图识别完成：Set=%d status=%s items=%d",result.SetNumber,result.Status,len(result.Items))
			}
			select { case s.captureResults<-tftCaptureResult{result:result,err:err}: default: }
		}
	}
}

func (s *TFTService) recognizeSelectedScreenshot(ctx context.Context, sourcePath string) (TFTAugmentRecognition,error) {
	s.captureMu.Lock()
	defer s.captureMu.Unlock()
	generationAtStart := s.captureGeneration
	defer os.Remove(sourcePath)
	s.mu.RLock()
	matchEnded := s.matchEnded
	s.mu.RUnlock()
	if matchEnded { return TFTAugmentRecognition{}, errors.New("TFT 对局已结束，忽略延迟到达的截图") }
	data,err:=os.ReadFile(sourcePath)
	if err!=nil{return TFTAugmentRecognition{},fmt.Errorf("读取共享截图失败：%w",err)}
	config,_,decodeErr:=image.DecodeConfig(bytes.NewReader(data))
	if decodeErr!=nil{return TFTAugmentRecognition{},fmt.Errorf("共享截图不是有效图片：%w",decodeErr)}
	if config.Width<5||config.Height<5{return TFTAugmentRecognition{},errors.New("截图选区太小，已取消识别")}
	dir:=filepath.Join(s.augmentDataDir(),"screenshots")
	if err=os.MkdirAll(dir,0700);err!=nil{return TFTAugmentRecognition{},err}
	path:=filepath.Join(dir,fmt.Sprintf("tft-%s.png",time.Now().Format("20060102-150405.000")))
	if err=os.WriteFile(path,data,0600);err!=nil{return TFTAugmentRecognition{},err}
	result,err:=s.RecognizeAugmentScreenshot(ctx,path)
	if err!=nil{return TFTAugmentRecognition{},err}
	result.ThumbnailDataURL = tftScreenshotThumbnailDataURL(data)
	if generationAtStart != s.captureGeneration { _ = os.Remove(path); return TFTAugmentRecognition{}, errors.New("截图识别已因清理操作失效") }
	if _, statErr := os.Stat(path); statErr != nil { return TFTAugmentRecognition{}, errors.New("截图已被清理，取消保存识别结果") }
	if err=s.saveRecognitionHistory(result);err!=nil{return TFTAugmentRecognition{},err}
	s.emitEvent("tft:recognition-added", result)
	s.logf("[TFT] 共享截图识别已保存：%s；Set=%d status=%s matched=%d lines=%d",path,result.SetNumber,result.Status,countRecognizedTFTItems(result.Items),len(result.Items))
	return result,nil
}

func countRecognizedTFTItems(items []TFTAugmentRecognitionItem) int { count := 0; for _, item := range items { if item.Recognized { count++ } }; return count }



func tftScreenshotThumbnailDataURL(data []byte) string {
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil { return "" }
	bounds := source.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 { return "" }
	const maxWidth = 480
	width := bounds.Dx()
	if width > maxWidth { width = maxWidth }
	height := bounds.Dy() * width / bounds.Dx()
	if height < 1 { height = 1 }
	thumbnail := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sourceY := bounds.Min.Y + y*bounds.Dy()/height
		for x := 0; x < width; x++ {
			sourceX := bounds.Min.X + x*bounds.Dx()/width
			thumbnail.Set(x, y, source.At(sourceX, sourceY))
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, thumbnail, &jpeg.Options{Quality: 72}); err != nil { return "" }
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
}

type TFTScreenPreview struct {
	DataURL string `json:"data_url"`
	Width int `json:"width"`
	Height int `json:"height"`
}

// CaptureScreenPreview captures the primary display for the interactive region picker.
// The temporary full-screen image is returned to the UI and is not retained on disk.
func (s *TFTService) CaptureScreenPreview() (TFTScreenPreview, error) {
	if s == nil { return TFTScreenPreview{}, errors.New("TFT 截图服务不可用") }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	imageBytes, width, height, err := captureTFTScreenPreview(ctx)
	if err != nil { return TFTScreenPreview{}, err }
	return TFTScreenPreview{DataURL:"data:image/png;base64,"+base64.StdEncoding.EncodeToString(imageBytes), Width:width, Height:height}, nil
}