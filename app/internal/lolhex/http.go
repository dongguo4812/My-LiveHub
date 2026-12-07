package lolhex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (r *HexRuntime) routes() http.Handler {
	mux:=http.NewServeMux()
	mux.HandleFunc("/",r.managerPage)
	mux.HandleFunc("/display",r.displayPage)
	mux.HandleFunc("/bar",r.barPage)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(hexStaticAssets))))
	mux.HandleFunc("/api/health",r.apiHealth)
	mux.HandleFunc("/api/client-status",r.apiClientStatus)
	mux.HandleFunc("/api/runtime-status",r.apiRuntimeStatus)
	mux.HandleFunc("/api/state",r.apiState)
	mux.HandleFunc("/api/action",r.apiAction)
	mux.HandleFunc("/api/update-assets",r.apiUpdateAssets)
	mux.HandleFunc("/api/reset-update-assets",r.apiResetUpdateAssets)
	mux.HandleFunc("/api/update-status",r.apiUpdateStatus)
	mux.HandleFunc("/api/snapshot",r.apiSnapshot)
	mux.HandleFunc("/api/bar-config",r.apiBarConfig)
	mux.HandleFunc("/api/bar-action",r.apiBarAction)
	mux.HandleFunc("/api/lobby-events",r.apiLobbyEvents)
	mux.HandleFunc("/api/log", r.apiLog)
	mux.HandleFunc("/asset/hex/",r.assetHex)
	mux.HandleFunc("/asset/screenshot/",r.assetScreenshot)
	mux.HandleFunc("/asset/champion/",r.assetChampion)
	return mux
}


type frontendLogPayload struct {
	Level string `json:"level"`
	Message string `json:"message"`
	Polling bool `json:"polling"`
}

func (r *HexRuntime) apiLog(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload frontendLogPayload
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4096)).Decode(&payload); err != nil {
		http.Error(w, "invalid log payload", http.StatusBadRequest)
		return
	}
	message := strings.TrimSpace(payload.Message)
	if message == "" { w.WriteHeader(http.StatusNoContent); return }
	if len(message) > 2048 { message = message[:2048] + "…[truncated]" }
	logger := r.logger
	if logger == nil { return }
	if payload.Polling { logger = logger.Polling() }
	switch strings.ToUpper(strings.TrimSpace(payload.Level)) {
	case "DEBUG": logger.Debug(message, "source", "lolhex-bar")
	case "WARN", "WARNING": logger.Warn(message, "source", "lolhex-bar")
	case "ERROR": logger.Error(message, "source", "lolhex-bar")
	default: logger.Info(message, "source", "lolhex-bar")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (r *HexRuntime) managerPage(w http.ResponseWriter,req *http.Request) {
	if req.URL.Path!="/" { http.NotFound(w,req);return }
	serveHexPage(w, req, "manager.html")
}
func (r *HexRuntime) displayPage(w http.ResponseWriter,req *http.Request) {
	serveHexPage(w, req, "display.html")
}
func (r *HexRuntime) barPage(w http.ResponseWriter,req *http.Request) {
	serveHexPage(w, req, "bar.html")
}
func serveHexPage(w http.ResponseWriter, req *http.Request, name string) {
	data, err := fs.ReadFile(hexTemplateAssets, name)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (r *HexRuntime) apiHealth(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	w.Header().Set("Access-Control-Allow-Origin","*")
	w.Header().Set("Cache-Control","no-store")
	status:=r.Status()
	if !status.Running {
		writeJSON(w,http.StatusServiceUnavailable,map[string]any{"ready":false,"running":false,"error":status.Error})
		return
	}
	writeJSON(w,http.StatusOK,map[string]any{"ready":true,"running":true})
}

func (r *HexRuntime) apiClientStatus(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	snapshot:=r.lcu.Snapshot()
	writeJSON(w,http.StatusOK,map[string]any{
		"recognized":snapshot.Available,"available":snapshot.Available,"source":snapshot.Source,
		"account":snapshot.Account,"checked_at":snapshot.CheckedAt,"message":snapshot.Message,
	})
}

func (r *HexRuntime) apiRuntimeStatus(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	ready:=r.screenshot.IsRunning()
	message:=""
	if !ready { message="共享 F1 截图选择器未运行" }
	writeJSON(w,http.StatusOK,map[string]any{"is_admin":ready,"f1_registered":ready,"f1_error":message})
}

func (r *HexRuntime) apiState(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	state,err:=r.store.Snapshot()
	if err!=nil { writeError(w,http.StatusInternalServerError,err);return }
	writeJSON(w,http.StatusOK,map[string]any{
		"cards":state.Cards,"updated_at":state.UpdatedAt,"asset_count":len(r.assets.Snapshot()),
		"screenshot_dir":r.screenshotDir,
	})
}

func (r *HexRuntime) apiAction(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodPost){return}
	var body struct{ Action string `json:"action"`; Key string `json:"key"` }
	if err:=decodeHexRequest(w,req,&body);err!=nil { writeError(w,http.StatusBadRequest,err);return }
	var state HexCardState
	var err error
	deletedCount := 0
	switch body.Action {
	case "clear":
		state,err=r.pipeline.Clear()
	case "delete":
		before, snapshotErr := r.store.Snapshot()
		if snapshotErr != nil {
			writeError(w, http.StatusInternalServerError, snapshotErr)
			return
		}
		for _, card := range before.Cards {
			if card.Key != body.Key || card.Filename == "" || filepath.Base(card.Filename) != card.Filename {
				continue
			}
			if info, statErr := os.Lstat(filepath.Join(r.screenshotDir, card.Filename)); statErr == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
				deletedCount = 1
			}
			break
		}
		state,err=r.pipeline.Delete(body.Key)
	case "up":
		state,err=r.store.Move(body.Key,-1)
	case "down":
		state,err=r.store.Move(body.Key,1)
	case "shutdown":
		writeJSON(w, http.StatusConflict, map[string]any{
			"ok": false,
			"error": "请通过 My-LiveHub 模块管理器停止 LOL Hex，以确保共享 LCU、OCR 和截图服务同步释放",
		})
		return
	default:
		writeJSON(w,http.StatusBadRequest,map[string]any{"ok":false,"error":"未知操作"})
		return
	}
	if err != nil {
		if errors.Is(err, ErrHexCardNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w,http.StatusOK,map[string]any{"ok":true,"cards":state.Cards,"updated_at":state.UpdatedAt,"deleted_count":deletedCount,"delete_failures":[]string{}})
}

func (r *HexRuntime) apiUpdateAssets(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodPost){return}
	if !r.startAssetUpdate(false) {
		r.mu.Lock()
		stopping := r.ctx == nil || r.stopping
		r.mu.Unlock()
		if stopping {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "running": false, "message": "LOL Hex 正在停止或尚未启动，不能开始更新"})
			return
		}
		// The legacy API treats an already-running automatic/manual check as
		// accepted work; clients continue polling the existing update status.
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "running": true, "message": "自动或手动更新任务正在执行，请稍候"})
		return
	}
	writeJSON(w,http.StatusAccepted,map[string]any{"ok":true,"running":true,"message":"已开始检查海克斯数据源"})
}
func (r *HexRuntime) apiResetUpdateAssets(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodPost){return}
	if !r.startAssetUpdate(true) {
		r.mu.Lock()
		stopping := r.ctx == nil || r.stopping
		r.mu.Unlock()
		if stopping {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "running": false, "message": "LOL Hex 正在停止或尚未启动，不能重建索引"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "running": true, "message": "当前已有海克斯数据更新任务，请结束后再清空"})
		return
	}
	writeJSON(w,http.StatusAccepted,map[string]any{"ok":true,"running":true,"message":"已开始强制重建海克斯索引，成功后替换旧索引"})
}
func (r *HexRuntime) startAssetUpdate(reset bool) bool {
	r.mu.Lock()
	ctx:=r.ctx
	if ctx==nil||r.stopping||!r.assetTaskMu.TryLock(){r.mu.Unlock();return false}
	r.wg.Add(1)
	r.mu.Unlock()
	r.updateMu.Lock()
	message:="正在检查腾讯与 CommunityDragon 海克斯数据源…"
	if reset { message="正在强制重建海克斯索引…" }
	r.updateStatus=HexAssetUpdateStatus{Running:true,Message:message,UpdatedAt:float64(time.Now().UnixNano())/1e9}
	r.updateMu.Unlock()
	go func(){
		defer r.wg.Done()
		defer r.assetTaskMu.Unlock()
		if err:=r.executeAssetUpdate(ctx,reset);err!=nil&&!errors.Is(err,context.Canceled){r.logger.Info(fmt.Sprintf("[LOL Hex] 手动索引任务未完成：%v",err))}
	}()
	return true
}
func (r *HexRuntime) apiUpdateStatus(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	writeJSON(w,http.StatusOK,r.UpdateStatus())
}

func (r *HexRuntime) apiSnapshot(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	snapshot,err:=r.matchHistory.Snapshot()
	if err!=nil { writeError(w,http.StatusInternalServerError,err);return }
	ids:=make([]int64,0,len(snapshot.Games))
	for _,game:=range snapshot.Games { ids=append(ids,game.ChampionID) }
	r.champions.Schedule(ids)
	writeJSON(w,http.StatusOK,snapshot)
}

func (r *HexRuntime) apiBarConfig(w http.ResponseWriter,req *http.Request) {
	switch req.Method {
	case http.MethodGet:
		config,err:=r.matchHistory.Config()
		if err!=nil { writeError(w,http.StatusInternalServerError,err);return }
		writeJSON(w,http.StatusOK,config)
	case http.MethodPost:
		var body struct {
			MaxGames *int `json:"max_games"`
			ModeFilter *int `json:"mode_filter"`
			BatchGapMin *int `json:"batch_gap_min"`
			ShowLobbyMemberCount *bool `json:"show_lobby_member_count"`
		}
		if err:=decodeHexRequest(w,req,&body);err!=nil { writeError(w,http.StatusBadRequest,err);return }
		config:=DefaultBarConfig()
		if body.MaxGames!=nil { config.MaxGames=*body.MaxGames }
		if body.ModeFilter!=nil { config.ModeFilter=*body.ModeFilter }
		if body.BatchGapMin!=nil { config.BatchGapMin=*body.BatchGapMin }
		if body.ShowLobbyMemberCount!=nil { config.ShowLobbyMemberCount=*body.ShowLobbyMemberCount }
		saved,err:=r.matchHistory.SaveConfig(config)
		if err!=nil { writeError(w,http.StatusBadRequest,err);return }
		writeJSON(w,http.StatusOK,map[string]any{"ok":true,"config":saved})
	default:
		w.Header().Set("Allow","GET, POST")
		http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
	}
}

func (r *HexRuntime) apiBarAction(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodPost){return}
	var body struct{Action string `json:"action"`}
	if err:=decodeHexRequest(w,req,&body);err!=nil { writeError(w,http.StatusBadRequest,err);return }
	switch body.Action {
	case "refresh":
		refreshCtx,refreshCancel:=r.runtimeRequestContext(req)
		defer refreshCancel()
		ok,message,_:=r.matchHistory.Refresh(refreshCtx)
		status:=http.StatusOK;if !ok{status=http.StatusServiceUnavailable}
		writeJSON(w,status,map[string]any{"ok":ok,"message":message})
	case "new_batch":
		boundary,err:=r.matchHistory.NewBatch()
		if err!=nil { writeError(w,http.StatusConflict,err);return }
		writeJSON(w,http.StatusOK,map[string]any{"ok":true,"boundary_ms":boundary,"message":"已开启新批次，等待下一局结算"})
	default:
		writeJSON(w,http.StatusBadRequest,map[string]any{"ok":false,"error":"未知操作"})
	}
}

func (r *HexRuntime) runtimeRequestContext(req *http.Request) (context.Context,context.CancelFunc) {
	ctx,cancel:=context.WithCancel(req.Context())
	if r.ctx!=nil {
		stop:=context.AfterFunc(r.ctx,cancel)
		return ctx,func(){stop();cancel()}
	}
	return ctx,cancel
}

func (r *HexRuntime) apiLobbyEvents(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	flusher,ok:=w.(http.Flusher)
	if !ok { http.Error(w,"streaming unsupported",http.StatusInternalServerError);return }
	events,cancel:=r.matchHistory.SubscribeLobby(1);defer cancel()
	w.Header().Set("Content-Type","text/event-stream")
	w.Header().Set("Cache-Control","no-cache")
	w.Header().Set("X-Accel-Buffering","no")
	w.Header().Set("Connection","keep-alive")
	writeLobbyEvent:=func(count *int)error{
		payload,err:=json.Marshal(map[string]any{"lobby_member_count":count})
		if err!=nil{return err}
		_,err=fmt.Fprintf(w,"event: lobby-change\ndata: %s\n\n",payload)
		if err==nil{flusher.Flush()}
		return err
	}
	if err:=writeLobbyEvent(r.matchHistory.LobbyMemberCount());err!=nil{return}
	keepAlive:=time.NewTicker(15*time.Second);defer keepAlive.Stop()
	for {
		select {
		case <-req.Context().Done():
			_,_=fmt.Fprint(w,"event: shutdown\ndata: {}\n\n");flusher.Flush();return
		case <-r.ctx.Done():
			_,_=fmt.Fprint(w,"event: shutdown\ndata: {}\n\n");flusher.Flush();return
		case count,open:=<-events:
			if !open { return }
			if err:=writeLobbyEvent(count);err!=nil{return}
		case <-keepAlive.C:
			if _,err:=fmt.Fprint(w,": keep-alive\n\n");err!=nil{return};flusher.Flush()
		}
	}
}

func (r *HexRuntime) assetHex(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	name:=strings.TrimPrefix(req.URL.Path,"/asset/hex/")
	id:=strings.TrimSuffix(name,".png")
	if !strings.HasSuffix(name,".png")||!safeAssetID(id){http.NotFound(w,req);return}
	path:=filepath.Join(r.cacheDir,"hex_icons",id+".png")
	serveHexImage(w,req,path,"image/png")
}
func (r *HexRuntime) assetScreenshot(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	name:=strings.TrimPrefix(req.URL.Path,"/asset/screenshot/")
	if name==""||filepath.Base(name)!=name||strings.ContainsAny(name,"/\\"){http.NotFound(w,req);return}
	path:=filepath.Join(r.screenshotDir,name)
	serveHexImage(w,req,path,"image/png")
}
func (r *HexRuntime) assetChampion(w http.ResponseWriter,req *http.Request) {
	if !requireMethod(w,req,http.MethodGet){return}
	name:=strings.TrimPrefix(req.URL.Path,"/asset/champion/")
	if !strings.HasSuffix(name,".png"){http.NotFound(w,req);return}
	id,err:=strconv.Atoi(strings.TrimSuffix(name,".png"))
	if err!=nil||id<=0{http.NotFound(w,req);return}
	data,mimeType,ok:=r.champions.Read(id)
	if !ok { w.Header().Set("Cache-Control","no-store");w.Header().Set("Retry-After","2");http.NotFound(w,req);return }
	w.Header().Set("Content-Type",mimeType)
	w.Header().Set("Cache-Control","public, max-age=86400")
	_,_=w.Write(data)
}

func serveHexImage(w http.ResponseWriter,req *http.Request,path,mimeType string) {
	info,err:=os.Lstat(path)
	if err!=nil||!info.Mode().IsRegular()||info.Mode()&os.ModeSymlink!=0{http.NotFound(w,req);return}
	w.Header().Set("Content-Type",mimeType)
	w.Header().Set("Cache-Control","public, max-age=86400")
	http.ServeFile(w,req,path)
}

func requireMethod(w http.ResponseWriter,req *http.Request,method string) bool {
	if req.Method==method{return true}
	w.Header().Set("Allow",method)
	http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
	return false
}
func decodeHexRequest(w http.ResponseWriter,req *http.Request,target any) error {
	req.Body=http.MaxBytesReader(w,req.Body,1<<20)
	decoder:=json.NewDecoder(req.Body)
	decoder.DisallowUnknownFields()
	if err:=decoder.Decode(target);err!=nil{return err}
	return nil
}
func writeJSON(w http.ResponseWriter,status int,value any) {
	w.Header().Set("Content-Type","application/json; charset=utf-8")
	w.Header().Set("Cache-Control","no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter,status int,err error) {
	writeJSON(w,status,map[string]any{"ok":false,"error":err.Error()})
}
