package lolhex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type HexScreenshotSelector interface {
	ScreenshotEventSource
	IsRunning() bool
}

type HexRuntimeStatus struct {
	Running bool   `json:"running"`
	Port    int    `json:"port"`
	BaseURL string `json:"base_url"`
	Error   string `json:"error,omitempty"`
}

type HexAssetUpdateStatus struct {
	Running   bool    `json:"running"`
	Message   string  `json:"message"`
	UpdatedAt float64 `json:"updated_at"`
	OK        *bool   `json:"ok"`
}

type HexRuntime struct {
	cacheDir      string
	config        HexConfig
	screenshotDir string
	lcu           MatchHistoryLCU
	screenshot    HexScreenshotSelector
	logger        *log.Logger

	store       *HexCardStore
	assets      *AssetManager
	pipeline    *RecognitionPipeline
	matchHistory *MatchHistoryService
	champions   *ChampionIconManager

	mu         sync.Mutex
	stopMu     sync.Mutex
	ctx        context.Context
	cancel     context.CancelFunc
	stopping   bool
	listener   net.Listener
	server     *http.Server
	status     HexRuntimeStatus
	wg         sync.WaitGroup

	assetTaskMu  sync.Mutex
	updateMu     sync.Mutex
	updateStatus HexAssetUpdateStatus
}

func NewHexRuntime(runtimeDir, configPath string, client MatchHistoryLCU, recognizer SharedOCRRecognizer, screenshot HexScreenshotSelector, logger *log.Logger) (*HexRuntime, error) {
	if strings.TrimSpace(runtimeDir) == "" {
		return nil, errors.New("LOL Hex data root is required")
	}
	return NewHexRuntimeWithStoragePaths(runtimeDir, configPath, "", filepath.Join(runtimeDir, "data"), filepath.Join(runtimeDir, "data"), filepath.Join(runtimeDir, "logs"), runtimeDir, client, recognizer, screenshot, logger)
}

// NewHexRuntimeWithStoragePaths uses centralized paths for persistent state,
// cache, logs, and user-owned screenshots. Immutable web assets are embedded.
func NewHexRuntimeWithStoragePaths(_ string, configPath, barConfigPath, persistentDir, cacheDir, logDir, importsDir string, client MatchHistoryLCU, recognizer SharedOCRRecognizer, screenshot HexScreenshotSelector, logger *log.Logger) (*HexRuntime, error) {
	if client == nil || recognizer == nil || screenshot == nil {
		return nil, errors.New("LOL Hex requires shared LCU, shared OCR and shared screenshot selector services")
	}
	config,err:=LoadHexConfig(configPath)
	if err!=nil{return nil,err}
	screenshotDir,err:=ResolveScreenshotDirectory(importsDir,config.ScreenshotDir)
	if err!=nil{return nil,err}
	if strings.TrimSpace(persistentDir)=="" || strings.TrimSpace(cacheDir)=="" || strings.TrimSpace(importsDir)=="" { return nil, errors.New("LOL Hex storage paths are incomplete") }
	dataDir:=persistentDir
	if logger == nil { logger = log.Default() }
	store,err:=NewHexCardStore(filepath.Join(dataDir,"state.json"),screenshotDir)
	if err!=nil{return nil,err}
	if _,err:=store.Load();err!=nil{return nil,err}
	assets,err:=NewAssetManager(cacheDir,logger)
	if err!=nil{return nil,err}
	assets.SetCardStore(store)
	pipeline,err:=NewRecognitionPipeline(store,recognizer,screenshotDir,assets.Snapshot,logger)
	if err!=nil{return nil,err}
	pipeline.SetScanInterval(time.Duration(config.ScanInterval*float64(time.Second)))
	var historyStore *MatchHistoryStore
	if strings.TrimSpace(barConfigPath) != "" {
		historyStore, err = NewMatchHistoryStoreWithConfigPath(dataDir, barConfigPath)
	} else {
		historyStore, err = NewMatchHistoryStore(dataDir)
	}
	if err != nil { return nil, err }
	history,err:=NewMatchHistoryService(historyStore,client,logger)
	if err!=nil{return nil,err}
	champions,err:=NewChampionIconManager(cacheDir,client)
	if err!=nil{return nil,err}
	runtime:=&HexRuntime{
		cacheDir:cacheDir,config:config,screenshotDir:screenshotDir,
		lcu:client,screenshot:screenshot,logger:logger,store:store,assets:assets,
		pipeline:pipeline,matchHistory:history,champions:champions,
		updateStatus:HexAssetUpdateStatus{Message:"等待海克斯索引检查"},
	}
	return runtime,nil
}

func (r *HexRuntime) Start(parent context.Context) error {
	if r==nil||parent==nil{return errors.New("LOL Hex runtime startup context unavailable")}
	if err:=parent.Err();err!=nil{return err}
	r.mu.Lock()
	if r.cancel!=nil { stopping:=r.stopping;r.mu.Unlock();if stopping{return errors.New("LOL Hex runtime is still stopping")};return nil }
	if !r.screenshot.IsRunning() { r.mu.Unlock();return errors.New("共享 F1 截图选择器尚未就绪，拒绝启动不完整的 LOL Hex 模块") }
	host:=r.config.Host
	if ip:=net.ParseIP(host);ip==nil||!ip.IsLoopback(){host="127.0.0.1"}
	address:=net.JoinHostPort(host,strconv.Itoa(r.config.Port))
	listener,err:=net.Listen("tcp",address)
	if err!=nil { r.mu.Unlock();return fmt.Errorf("启动 LOL Hex Go HTTP 服务失败 %s：%w",address,err) }
	ctx,cancel:=context.WithCancel(context.WithoutCancel(parent))
	server:=&http.Server{Handler:r.routes(),ReadHeaderTimeout:5*time.Second,IdleTimeout:60*time.Second}
	r.ctx,r.cancel,r.listener,r.server=ctx,cancel,listener,server
	r.stopping=false
	baseURL:="http://"+listener.Addr().String()
	r.status=HexRuntimeStatus{Running:true,Port:r.config.Port,BaseURL:baseURL}
	r.mu.Unlock()

	if err:=r.matchHistory.Start(ctx);err!=nil { cancel();_ = listener.Close();r.resetStartState();return err }
	if err := r.champions.Start(ctx); err != nil {
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
		stopErr := r.matchHistory.Stop(stopCtx)
		stopCancel()
		cancel()
		_ = listener.Close()
		r.resetStartState()
		return errors.Join(err, stopErr)
	}
	r.wg.Add(5)
	go func(){defer r.wg.Done();if err:=r.pipeline.Run(ctx,r.screenshot);err!=nil&&!errors.Is(err,context.Canceled){r.logger.Printf("[LOL Hex] 截图识别流水线退出：%v",err)}}()
	go func(){defer r.wg.Done();r.assetWorker(ctx)}()
	go func(){defer r.wg.Done();r.gameflowWorker(ctx)}()
	go func(){defer r.wg.Done();r.watchScreenshotSelector(ctx)}()
	go func(){defer r.wg.Done();if err:=server.Serve(listener);err!=nil&&!errors.Is(err,http.ErrServerClosed){r.setRuntimeError(err)}}()
	r.logger.Printf("[LOL Hex] Go 服务已启动：%s；截图目录：%s",baseURL,r.screenshotDir)
	return nil
}

func (r *HexRuntime) Stop(ctx context.Context) error {
	if r==nil{return nil};if ctx==nil{return errors.New("LOL Hex shutdown context required")}
	r.stopMu.Lock();defer r.stopMu.Unlock()
	r.mu.Lock()
	cancel,server:=r.cancel,r.server
	if cancel==nil { r.mu.Unlock();return nil }
	r.stopping=true
	cancel()
	r.mu.Unlock()
	var stopErr error
	if server!=nil { if err:=server.Shutdown(ctx);err!=nil { stopErr=errors.Join(stopErr,err);_ = server.Close() } }
	if err:=r.matchHistory.Stop(ctx);err!=nil { stopErr=errors.Join(stopErr,err) }
	if err:=r.champions.Stop(ctx);err!=nil { stopErr=errors.Join(stopErr,err) }
	done:=make(chan struct{});go func(){r.wg.Wait();close(done)}()
	select { case <-done: case <-ctx.Done():stopErr=errors.Join(stopErr,ctx.Err()) }
	if stopErr==nil {
		r.mu.Lock()
		r.ctx,r.cancel,r.listener,r.server=nil,nil,nil,nil
		r.stopping=false
		r.status=HexRuntimeStatus{Port:r.config.Port}
		r.mu.Unlock()
		r.logger.Printf("[LOL Hex] Go 服务已停止")
	}
	return stopErr
}

func (r *HexRuntime) Status() HexRuntimeStatus {
	if r==nil{return HexRuntimeStatus{Error:"LOL Hex runtime unavailable"}}
	r.mu.Lock();defer r.mu.Unlock();return r.status
}

// CloseUnstarted releases resources allocated during construction when startup
// fails before the runtime owns any goroutines or listeners.
func (r *HexRuntime) CloseUnstarted() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.cancel != nil || r.listener != nil || r.server != nil {
		r.mu.Unlock()
		return errors.New("cannot close a running LOL Hex runtime as unstarted")
	}
	r.mu.Unlock()
	return nil
}

func (r *HexRuntime) UpdateStatus() HexAssetUpdateStatus {
	if r==nil{return HexAssetUpdateStatus{Message:"LOL Hex runtime unavailable"}}
	r.updateMu.Lock();defer r.updateMu.Unlock();return r.updateStatus
}

func (r *HexRuntime) resetStartState() {
	r.mu.Lock();r.ctx,r.cancel,r.listener,r.server=nil,nil,nil,nil;r.stopping=false;r.status=HexRuntimeStatus{Port:r.config.Port};r.mu.Unlock()

}

func (r *HexRuntime) setRuntimeError(err error) {
	if r == nil || err == nil {
		return
	}
	r.mu.Lock()
	r.status.Error = err.Error()
	r.status.Running = false
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type hexClientVersionRecord struct {
	Version   string    `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (r *HexRuntime) clientVersionPath() string {
	return filepath.Join(r.cacheDir, "client_version.json")
}

func (r *HexRuntime) readSuccessfulClientVersion() (string, error) {
	data, err := os.ReadFile(r.clientVersionPath())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var record hexClientVersionRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return "", fmt.Errorf("解析已记录的 LOL 客户端版本失败: %w", err)
	}
	return strings.TrimSpace(record.Version), nil
}

func (r *HexRuntime) writeSuccessfulClientVersion(version string) error {
	path := r.clientVersionPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(hexClientVersionRecord{Version: version, UpdatedAt: time.Now()}, "", "  ")
	if err != nil {
		return err
	}
	return writeHexBytesAtomic(path, data)
}

func (r *HexRuntime) assetWorker(ctx context.Context) {
	lastVersion, versionErr := r.readSuccessfulClientVersion()
	if versionErr != nil {
		r.logger.Printf("[LOL Hex] 读取上次成功更新的客户端版本失败，将重新检查海克斯数据：%v", versionErr)
		lastVersion = ""
	}
	nextAsset:=time.Now().Add(time.Duration(r.config.AssetCheckInterval)*time.Second)
	nextVersion:=time.Now()
	pendingVersion:=""
	retry:=time.Minute
	for {
		now:=time.Now()
		if !now.Before(nextVersion) {
			if r.lcu.Snapshot().Available {
				result,err:=r.lcu.Get(ctx,"/lol-patch/v1/game-version")
				if err==nil {
					version:=strings.Trim(strings.TrimSpace(string(result.Body)),"\"")
					if version!="" {
						if version!=lastVersion {
							if lastVersion!="" {
								r.logger.Printf("[LOL Hex] 检测到游戏版本变化：%s -> %s，更新海克斯索引",lastVersion,version)
							} else {
								r.logger.Printf("[LOL Hex] 尚无该客户端版本的成功更新记录：%s，启动海克斯索引更新",version)
							}
							pendingVersion=version
							nextAsset=time.Now()
						}
						nextVersion=time.Now().Add(time.Duration(r.config.VersionCheckInterval)*time.Second)
					} else { nextVersion=time.Now().Add(time.Minute) }
				} else { nextVersion=time.Now().Add(time.Minute) }
			} else { nextVersion=time.Now().Add(time.Minute) }
		}
		if !now.Before(nextAsset) {
			if err:=r.runAssetUpdate(ctx,false);err!=nil {
				nextAsset=time.Now().Add(retry)
				if retry<15*time.Minute { retry*=2 }
			} else {
				retry=time.Minute
				if pendingVersion!="" {
					if err:=r.writeSuccessfulClientVersion(pendingVersion);err!=nil {
						r.logger.Printf("[LOL Hex] 保存已更新的客户端版本失败：%v",err)
						nextAsset=time.Now().Add(time.Minute)
					} else {
						lastVersion=pendingVersion
						pendingVersion=""
						nextAsset=time.Now().Add(time.Duration(r.config.AssetCheckInterval)*time.Second)
					}
				} else {
					nextAsset=time.Now().Add(time.Duration(r.config.AssetCheckInterval)*time.Second)
				}
			}
		}
		wait:=time.Until(nextAsset)
		if versionWait:=time.Until(nextVersion);versionWait<wait{wait=versionWait}
		if wait<time.Second{wait=time.Second}
		timer:=time.NewTimer(wait)
		select { case <-ctx.Done():if !timer.Stop(){select{case<-timer.C:default:}};return;case<-timer.C: }
	}
}

func (r *HexRuntime) runAssetUpdate(ctx context.Context, reset bool) error {
	if !r.assetTaskMu.TryLock() { return errors.New("海克斯索引更新任务正在执行") }
	defer r.assetTaskMu.Unlock()
	return r.executeAssetUpdate(ctx,reset)
}

func (r *HexRuntime) executeAssetUpdate(ctx context.Context, reset bool) error {
	r.updateMu.Lock()
	r.updateStatus=HexAssetUpdateStatus{Running:true,Message:"正在检查腾讯与 CommunityDragon 海克斯数据源…",UpdatedAt:float64(time.Now().UnixNano())/1e9}
	r.updateMu.Unlock()
	err:=r.assets.Update(ctx,reset)
	if err!=nil {
		r.finishAssetUpdate(false,"海克斯索引更新未完成，详情："+err.Error())
		return err
	}
	count:=len(r.assets.Snapshot())
	message:=fmt.Sprintf("海克斯索引检查完成，共 %d 条",count)
	r.finishAssetUpdate(true,message)
	return nil
}

func (r *HexRuntime) finishAssetUpdate(ok bool,message string) {
	r.updateMu.Lock()
	value:=ok
	r.updateStatus=HexAssetUpdateStatus{Running:false,Message:message,UpdatedAt:float64(time.Now().UnixNano())/1e9,OK:&value}
	r.updateMu.Unlock()
	r.logger.Printf("[LOL Hex] %s",message)
}


func (r *HexRuntime) watchScreenshotSelector(ctx context.Context) {
	ticker:=time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if !r.screenshot.IsRunning() {
			r.setRuntimeError(errors.New("共享 F1 截图选择器意外退出，LOL Hex 已停止接收新截图"))
			return
		}
		select {
		case <-ctx.Done(): return
		case <-ticker.C:
		}
	}
}

func (r *HexRuntime) gameflowWorker(ctx context.Context) {
	events, cancel := r.lcu.SubscribeGameflow(8)
	defer cancel()
	ticker := time.NewTicker(time.Duration(r.config.GameflowCheckInterval) * time.Second)
	defer ticker.Stop()
	tracker := &hexGameflowTracker{}
	handle := func() {
		snapshot := r.lcu.Snapshot()
		if !snapshot.Available {
			tracker.ShouldClear(false, 0, "", "")
			return
		}
		// Read the latest published phase rather than trusting a queued event,
		// which may belong to the previous LCU session after an account switch.
		phase := r.lcu.GameflowPhase()
		if !tracker.ShouldClear(true, snapshot.SessionGeneration, snapshot.Account, phase) {
			return
		}
		if _, err := r.pipeline.Clear(); err != nil {
			tracker.RetryCleanup()
			r.logger.Printf("[LOL Hex] 对局阶段清理卡片失败，将继续重试：%v", err)
			return
		}
		r.logger.Printf("[LOL Hex] 进入对局准备阶段，已清理上一局海克斯卡片与截图")
	}
	handle()
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			handle()
		case <-ticker.C:
			handle()
		}
	}
}

