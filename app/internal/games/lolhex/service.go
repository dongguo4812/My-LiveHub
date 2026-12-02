package lolhex

import (
	"log"
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const lolHexStopCleanupTimeout = 36 * time.Second

type LOLHexStatus struct {
	State    string `json:"state"`
	Running  bool   `json:"running"`
	Owned    bool   `json:"owned"`
	Port     int    `json:"port"`
	BaseURL  string `json:"base_url"`
	Error    string `json:"error,omitempty"`
}

type BridgeConfigProvider interface {
	BridgeConfig() (string, string, error)
}

type LOLHexService struct {
	runtimeDir string
	configPath string
	persistentDir string
	cacheDir string
	importsDir string
	host       string
	port       int

	mu         sync.Mutex
	runtime    *HexRuntime
	lastErr    string
	lcu        MatchHistoryLCU
	ocr        SharedOCRRecognizer
	screenshot HexScreenshotSelector
	logger *log.Logger
}

func NewLOLHexService(runtimeDir, configPath string) (*LOLHexService, error) {
	return newLOLHexService(runtimeDir, configPath, nil, nil, nil)
}

func NewLOLHexServiceWithStoragePaths(runtimeDir, configPath, persistentDir, cacheDir, logDir, importsDir string, lcuProvider, ocrProvider BridgeConfigProvider, screenshotSources ...ScreenshotEventSource) (*LOLHexService, error) {
	var selector HexScreenshotSelector
	if len(screenshotSources) > 0 { selector, _ = screenshotSources[0].(HexScreenshotSelector) }
	service, err := newLOLHexService(runtimeDir, configPath, lcuProvider, ocrProvider, selector)
	if err != nil { return nil, err }
	service.persistentDir, service.cacheDir, service.importsDir = persistentDir, cacheDir, importsDir
	return service, nil
}

func NewLOLHexServiceWithSharedServices(runtimeDir, configPath string, lcuProvider, ocrProvider BridgeConfigProvider, screenshotSources ...ScreenshotEventSource) (*LOLHexService, error) {
	var selector HexScreenshotSelector
	if len(screenshotSources) > 0 {
		selector, _ = screenshotSources[0].(HexScreenshotSelector)
	}
	return newLOLHexService(runtimeDir, configPath, lcuProvider, ocrProvider, selector)
}

func newLOLHexService(runtimeDir, configPath string, lcuProvider, ocrProvider BridgeConfigProvider, selector HexScreenshotSelector) (*LOLHexService, error) {
	if strings.TrimSpace(runtimeDir) == "" || strings.TrimSpace(configPath) == "" {
		return nil, errors.New("LOL Hex 内置运行目录和配置文件路径不能为空")
	}
	if runtime.GOOS != "windows" {
		return nil, errors.New("LOL Hex 当前仅支持 Windows")
	}
	config, err := LoadHexConfig(configPath)
	if err != nil {
		return nil, err
	}
	service := &LOLHexService{
		runtimeDir: runtimeDir, configPath: configPath,
		host: config.Host, port: config.Port,
		screenshot: selector,
	}
	service.lcu, _ = lcuProvider.(MatchHistoryLCU)
	service.ocr, _ = ocrProvider.(SharedOCRRecognizer)
	return service, nil
}

func (s *LOLHexService) SetLogger(logger *log.Logger) {
	if s == nil || logger == nil { return }
	s.mu.Lock()
	s.logger = logger
	s.mu.Unlock()
}

func (s *LOLHexService) baseURL() string {
	if s == nil { return "" }
	return "http://" + net.JoinHostPort(s.host, strconv.Itoa(s.port))
}

func (s *LOLHexService) GetStatus() LOLHexStatus {
	if s == nil { return LOLHexStatus{State:"unavailable",Error:"LOL Hex 服务不可用"} }
	s.mu.Lock()
	runtimeInstance,lastErr:=s.runtime,s.lastErr
	s.mu.Unlock()
	if runtimeInstance!=nil {
		status:=runtimeInstance.Status()
		if status.Running {
			return LOLHexStatus{State:"running",Running:true,Owned:true,Port:status.Port,BaseURL:status.BaseURL}
		}
		if status.Error!="" { lastErr=status.Error }
		state:="stopped";if lastErr!=""{state="failed"}
		return LOLHexStatus{State:state,Port:s.port,BaseURL:status.BaseURL,Error:lastErr}
	}
	state:="stopped"
	if lastErr!="" { state="failed" }
	return LOLHexStatus{State:state,Port:s.port,BaseURL:s.baseURL(),Error:lastErr}
}

func (s *LOLHexService) Start() (LOLHexStatus,error) {
	return s.startWithContext(context.Background())
}

func (s *LOLHexService) startWithContext(ctx context.Context) (LOLHexStatus,error) {
	if s==nil||ctx==nil { return LOLHexStatus{},errors.New("LOL Hex 服务不可用") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtime!=nil {
		status:=s.runtime.Status()
		if status.Running { return s.getStatusUnlocked(),nil }
		return s.getStatusUnlocked(),errors.New("LOL Hex Go 服务仍处于停止清理状态，请稍后重试")
	}
	if s.lcu==nil||s.ocr==nil||s.screenshot==nil {
		return LOLHexStatus{},errors.New("LOL Hex 缺少主程序共享 LCU、OCR 或 F1 截图服务")
	}
	var runtimeInstance *HexRuntime
	var err error
	if s.persistentDir != "" && s.cacheDir != "" && s.importsDir != "" {
		runtimeInstance, err = NewHexRuntimeWithStoragePaths(s.runtimeDir, s.configPath, filepath.Join(filepath.Dir(s.configPath), "lol_hex_bar.json"), s.persistentDir, s.cacheDir, "", s.importsDir, s.lcu, s.ocr, s.screenshot, s.logger)
	} else {
		runtimeInstance, err = NewHexRuntime(s.runtimeDir,s.configPath,s.lcu,s.ocr,s.screenshot,s.logger)
	}
	if err!=nil { s.lastErr=err.Error();return LOLHexStatus{},err }
	if err := runtimeInstance.Start(ctx); err != nil {
		closeErr := runtimeInstance.CloseUnstarted()
		s.lastErr = errors.Join(err, closeErr).Error()
		return LOLHexStatus{}, fmt.Errorf("启动 LOL Hex Go 服务失败：%w", errors.Join(err, closeErr))
	}
	s.runtime=runtimeInstance
	s.lastErr=""
	return s.getStatusUnlocked(),nil
}

func (s *LOLHexService) getStatusUnlocked() LOLHexStatus {
	if s==nil { return LOLHexStatus{State:"unavailable",Error:"LOL Hex 服务不可用"} }
	if s.runtime!=nil {
		status:=s.runtime.Status()
		if status.Running { return LOLHexStatus{State:"running",Running:true,Owned:true,Port:status.Port,BaseURL:status.BaseURL,Error:status.Error} }
		state:="stopped";if status.Error!=""{state="failed"}
		return LOLHexStatus{State:state,Port:status.Port,BaseURL:status.BaseURL,Error:status.Error}
	}
	state:="stopped";if s.lastErr!=""{state="failed"}
	return LOLHexStatus{State:state,Port:s.port,BaseURL:s.baseURL(),Error:s.lastErr}
}

func (s *LOLHexService) Stop() (LOLHexStatus,error) {
	ctx,cancel:=context.WithTimeout(context.Background(),lolHexStopCleanupTimeout)
	defer cancel()
	return s.stopWithContext(ctx)
}

func (s *LOLHexService) stopWithContext(ctx context.Context) (LOLHexStatus,error) {
	if s==nil{return LOLHexStatus{},nil}
	if ctx==nil{return LOLHexStatus{},errors.New("LOL Hex shutdown context unavailable")}
	s.mu.Lock()
	runtimeInstance:=s.runtime
	if runtimeInstance==nil {
		s.mu.Unlock()
		return s.GetStatus(),nil
	}
	s.mu.Unlock()
	if err:=runtimeInstance.Stop(ctx);err!=nil {
		s.mu.Lock();s.lastErr=err.Error();s.mu.Unlock()
		return s.GetStatus(),err
	}
	s.mu.Lock()
	if s.runtime==runtimeInstance { s.runtime=nil }
	s.lastErr=""
	s.mu.Unlock()
	return s.GetStatus(),nil
}

func (s *LOLHexService) StopIfOwned() error {
	ctx,cancel:=context.WithTimeout(context.Background(),lolHexStopCleanupTimeout)
	defer cancel()
	return s.stopIfOwnedWithContext(ctx)
}

func (s *LOLHexService) stopIfOwnedWithContext(ctx context.Context) error {
	if s==nil{return nil}
	s.mu.Lock();owned:=s.runtime!=nil;s.mu.Unlock()
	if !owned{return nil}
	_,err:=s.stopWithContext(ctx)
	return err
}

