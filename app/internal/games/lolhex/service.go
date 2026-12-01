package lolhex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type LOLHexStatus struct {
	State    string `json:"state"`
	Running  bool   `json:"running"`
	Owned    bool   `json:"owned"`
	External bool   `json:"external"`
	Port     int    `json:"port"`
	BaseURL  string `json:"base_url"`
	PID      int    `json:"pid,omitempty"`
	Error    string `json:"error,omitempty"`
}

type BridgeConfigProvider interface {
	BridgeConfig() (string, string, error)
}

type LOLHexService struct {
	runtimeDir string
	configPath string
	host       string
	port       int
	client     *http.Client

	mu         sync.Mutex
	runtime    *HexRuntime
	lastErr    string
	lcu        MatchHistoryLCU
	ocr        SharedOCRRecognizer
	screenshot HexScreenshotSelector
}

func NewLOLHexService(runtimeDir, configPath string) (*LOLHexService, error) {
	return newLOLHexService(runtimeDir, configPath, nil, nil, nil)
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
		client: &http.Client{Timeout: 2 * time.Second},
		screenshot: selector,
	}
	service.lcu, _ = lcuProvider.(MatchHistoryLCU)
	service.ocr, _ = ocrProvider.(SharedOCRRecognizer)
	return service, nil
}

func (s *LOLHexService) baseURL() string {
	if s == nil { return "" }
	return "http://" + net.JoinHostPort(s.host, strconv.Itoa(s.port))
}

func (s *LOLHexService) health() bool {
	if s == nil { return false }
	request, err := http.NewRequest(http.MethodGet, s.baseURL()+"/api/health", nil)
	if err != nil { return false }
	response, err := s.client.Do(request)
	if err != nil { return false }
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK { return false }
	var payload struct { Ready bool `json:"ready"` }
	return json.NewDecoder(response.Body).Decode(&payload) == nil && payload.Ready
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
	}
	if s.health() {
		return LOLHexStatus{State:"running",Running:true,External:true,Port:s.port,BaseURL:s.baseURL(),Error:lastErr}
	}
	state:="stopped"
	if lastErr!="" { state="failed" }
	return LOLHexStatus{State:state,Port:s.port,BaseURL:s.baseURL(),Error:lastErr}
}

func (s *LOLHexService) Start() (LOLHexStatus,error) {
	return s.StartWithContext(context.Background())
}

func (s *LOLHexService) StartWithContext(ctx context.Context) (LOLHexStatus,error) {
	if s==nil||ctx==nil { return LOLHexStatus{},errors.New("LOL Hex 服务不可用") }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runtime!=nil {
		status:=s.runtime.Status()
		if status.Running { return s.GetStatusUnlocked(),nil }
		return s.GetStatusUnlocked(),errors.New("LOL Hex Go 服务仍处于停止清理状态，请稍后重试")
	}
	if s.health() {
		return LOLHexStatus{State:"running",Running:true,External:true,Port:s.port,BaseURL:s.baseURL()},nil
	}
	if s.lcu==nil||s.ocr==nil||s.screenshot==nil {
		return LOLHexStatus{},errors.New("LOL Hex 缺少主程序共享 LCU、OCR 或 F1 截图服务")
	}
	runtimeInstance,err:=NewHexRuntime(s.runtimeDir,s.configPath,s.lcu,s.ocr,s.screenshot,nil)
	if err!=nil { s.lastErr=err.Error();return LOLHexStatus{},err }
	if err:=runtimeInstance.Start(ctx);err!=nil { s.lastErr=err.Error();return LOLHexStatus{},fmt.Errorf("启动 LOL Hex Go 服务失败：%w",err) }
	s.runtime=runtimeInstance
	s.lastErr=""
	return s.GetStatusUnlocked(),nil
}

func (s *LOLHexService) GetStatusUnlocked() LOLHexStatus {
	if s==nil { return LOLHexStatus{State:"unavailable",Error:"LOL Hex 服务不可用"} }
	if s.runtime!=nil {
		status:=s.runtime.Status()
		if status.Running { return LOLHexStatus{State:"running",Running:true,Owned:true,Port:status.Port,BaseURL:status.BaseURL,Error:status.Error} }
	}
	if s.health() { return LOLHexStatus{State:"running",Running:true,External:true,Port:s.port,BaseURL:s.baseURL()} }
	state:="stopped";if s.lastErr!=""{state="failed"}
	return LOLHexStatus{State:state,Port:s.port,BaseURL:s.baseURL(),Error:s.lastErr}
}

func (s *LOLHexService) Stop() (LOLHexStatus,error) {
	ctx,cancel:=context.WithTimeout(context.Background(),lolHexStopCleanupTimeout)
	defer cancel()
	return s.StopWithContext(ctx)
}

func (s *LOLHexService) StopWithContext(ctx context.Context) (LOLHexStatus,error) {
	if s==nil{return LOLHexStatus{},nil}
	if ctx==nil{return LOLHexStatus{},errors.New("LOL Hex shutdown context unavailable")}
	s.mu.Lock()
	runtimeInstance:=s.runtime
	if runtimeInstance==nil {
		s.mu.Unlock()
		if s.health(){return s.GetStatus(),errors.New("当前 LOL Hex 由外部启动，My-LiveHub 不会关闭它")}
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
	return s.StopIfOwnedWithContext(ctx)
}

func (s *LOLHexService) StopIfOwnedWithContext(ctx context.Context) error {
	if s==nil{return nil}
	s.mu.Lock();owned:=s.runtime!=nil;s.mu.Unlock()
	if !owned{return nil}
	_,err:=s.StopWithContext(ctx)
	return err
}

func (s *LOLHexService) UpdateStatus() HexAssetUpdateStatus {
	if s==nil{return HexAssetUpdateStatus{Message:"LOL Hex 服务不可用"}}
	s.mu.Lock();runtimeInstance:=s.runtime;s.mu.Unlock()
	if runtimeInstance==nil{return HexAssetUpdateStatus{Message:"LOL Hex 尚未启动"}}
	return runtimeInstance.UpdateStatus()
}

func (s *LOLHexService) Runtime() *HexRuntime {
	if s==nil{return nil}
	s.mu.Lock();defer s.mu.Unlock()
	return s.runtime
}

var _ = os.ErrNotExist
