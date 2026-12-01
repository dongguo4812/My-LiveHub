package tft

import (
	"context"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"time"
)

type TFTCaptureRegion struct { X int `json:"x"`; Y int `json:"y"`; Width int `json:"width"`; Height int `json:"height"` }
type TFTRecognitionHistory struct { Items []TFTAugmentRecognition `json:"items"` }
func (s *TFTService) captureRegionPath() string { return filepath.Join(s.rootDir,"data","capture","region.json") }
func (s *TFTService) recognitionHistoryPath() string { return filepath.Join(s.rootDir,"data","augments","recognition-history.json") }
func (s *TFTService) GetCaptureRegion() (TFTCaptureRegion,error) {
	if s==nil || s.rootDir=="" { return TFTCaptureRegion{},errors.New("TFT 数据目录不可用") }
	raw,err:=os.ReadFile(s.captureRegionPath()); if errors.Is(err,os.ErrNotExist) { return TFTCaptureRegion{},nil }; if err!=nil{return TFTCaptureRegion{},err}
	var region TFTCaptureRegion; if err=json.Unmarshal(raw,&region);err!=nil{return TFTCaptureRegion{},err}; return region,nil
}
func (s *TFTService) UpdateCaptureRegion(region TFTCaptureRegion) (TFTCaptureRegion,error) {
	if s==nil || s.rootDir=="" { return TFTCaptureRegion{},errors.New("TFT 数据目录不可用") }
	if region.X<0 || region.Y<0 || region.Width<80 || region.Height<80 || region.Width>4096 || region.Height>4096 { return TFTCaptureRegion{},errors.New("截图选区无效：坐标不能为负，宽高必须在 80 到 4096 像素之间") }
	path:=s.captureRegionPath(); if err:=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return TFTCaptureRegion{},err}
	raw,err:=json.MarshalIndent(region,"","  ");if err!=nil{return TFTCaptureRegion{},err}
	tmp,err:=os.CreateTemp(filepath.Dir(path),"region-*.tmp");if err!=nil{return TFTCaptureRegion{},err};name:=tmp.Name()
	if _,err=tmp.Write(raw);err==nil{err=tmp.Sync()};if closeErr:=tmp.Close();err==nil{err=closeErr};if err==nil{err=os.Rename(name,path)}
	if err!=nil{_ = os.Remove(name);return TFTCaptureRegion{},err};return region,nil
}
func (s *TFTService) GetRecognitionHistory() ([]TFTAugmentRecognition,error) {
	if s==nil || s.rootDir=="" { return nil,errors.New("TFT 数据目录不可用") }
	raw,err:=os.ReadFile(s.recognitionHistoryPath());if errors.Is(err,os.ErrNotExist){return []TFTAugmentRecognition{},nil};if err!=nil{return nil,err}
	var history TFTRecognitionHistory;if err=json.Unmarshal(raw,&history);err!=nil{return nil,err};if history.Items==nil{history.Items=[]TFTAugmentRecognition{}};return history.Items,nil
}
func (s *TFTService) saveRecognitionHistory(item TFTAugmentRecognition) error {
	items,err:=s.GetRecognitionHistory();if err!=nil{return err};items=append([]TFTAugmentRecognition{item},items...);if len(items)>50{items=items[:50]}
	path:=s.recognitionHistoryPath();if err=os.MkdirAll(filepath.Dir(path),0700);err!=nil{return err};raw,err:=json.MarshalIndent(TFTRecognitionHistory{Items:items},"","  ");if err!=nil{return err};return os.WriteFile(path,raw,0600)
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
	defer os.Remove(sourcePath)
	data,err:=os.ReadFile(sourcePath)
	if err!=nil{return TFTAugmentRecognition{},fmt.Errorf("读取共享截图失败：%w",err)}
	config,_,decodeErr:=image.DecodeConfig(bytes.NewReader(data))
	if decodeErr!=nil{return TFTAugmentRecognition{},fmt.Errorf("共享截图不是有效图片：%w",decodeErr)}
	if config.Width<5||config.Height<5{return TFTAugmentRecognition{},errors.New("截图选区太小，已取消识别")}
	dir:=filepath.Join(s.rootDir,"data","augments","screenshots")
	if err=os.MkdirAll(dir,0700);err!=nil{return TFTAugmentRecognition{},err}
	path:=filepath.Join(dir,fmt.Sprintf("tft-%s.png",time.Now().Format("20060102-150405.000")))
	if err=os.WriteFile(path,data,0600);err!=nil{return TFTAugmentRecognition{},err}
	result,err:=s.RecognizeAugmentScreenshot(ctx,path)
	if err!=nil{return TFTAugmentRecognition{},err}
	if err=s.saveRecognitionHistory(result);err!=nil{return TFTAugmentRecognition{},err}
	s.logf("[TFT] 共享截图识别已保存：%s；Set=%d status=%s matched=%d lines=%d",path,result.SetNumber,result.Status,countRecognizedTFTItems(result.Items),len(result.Items))
	return result,nil
}

func countRecognizedTFTItems(items []TFTAugmentRecognitionItem) int { count := 0; for _, item := range items { if item.Recognized { count++ } }; return count }

func captureTFTScreenSelection(ctx context.Context) (TFTCaptureRegion,string,error) { return captureTFTScreenSelectionWindows(ctx) }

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