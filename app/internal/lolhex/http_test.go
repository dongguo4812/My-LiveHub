package lolhex

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dongguo4812/My-LiveHub/app/internal/shared/lcu"
)

type fakeHexScreenshot struct {
	events chan string
	running bool
}
func (f fakeHexScreenshot) Events() <-chan string { return f.events }
func (f fakeHexScreenshot) IsRunning() bool { return f.running }

func newHTTPTestRuntime(t *testing.T) *HexRuntime {
	t.Helper()
	root:=t.TempDir()
	for _,dir:=range []string{"templates","static","data","screenshots"} {
		if err:=os.MkdirAll(filepath.Join(root,dir),0755);err!=nil{t.Fatal(err)}
	}
	for name,body:=range map[string]string{
		"manager.html":"manager page","display.html":"display page","bar.html":"bar page",
	} {
		if err:=os.WriteFile(filepath.Join(root,"templates",name),[]byte(body),0600);err!=nil{t.Fatal(err)}
	}
	if err:=os.WriteFile(filepath.Join(root,"static","style.css"),[]byte("body{}"),0600);err!=nil{t.Fatal(err)}
	screenshotDir:=filepath.Join(root,"screenshots")
	store,err:=NewHexCardStore(filepath.Join(root,"data","state.json"),screenshotDir)
	if err!=nil{t.Fatal(err)}
	if _,err:=store.Load();err!=nil{t.Fatal(err)}
	assets,err:=NewAssetManager(filepath.Join(root,"data"),nil)
	if err!=nil{t.Fatal(err)}
	assets.SetCardStore(store)
	pipeline,err:=NewRecognitionPipeline(store,&fakeSharedOCR{},screenshotDir,assets.Snapshot,nil)
	if err!=nil{t.Fatal(err)}
	historyStore,err:=NewMatchHistoryStore(filepath.Join(root,"data"))
	if err!=nil{t.Fatal(err)}
	client:=&fakeMatchHistoryLCU{snapshot:lcu.Snapshot{Available:false,Message:"not connected"},phase:"None"}
	history,err:=NewMatchHistoryService(historyStore,client,nil)
	if err!=nil{t.Fatal(err)}
	champions,err:=NewChampionIconManager(filepath.Join(root,"data"),client)
	if err!=nil{t.Fatal(err)}
	ctx,cancel:=context.WithCancel(context.Background())
	return &HexRuntime{
		runtimeDir:root,dataRoot:root,config:DefaultHexConfig(),screenshotDir:screenshotDir,
		lcu:client,screenshot:fakeHexScreenshot{events:make(chan string,1),running:true},
		logger:log.New(io.Discard,"",0),store:store,assets:assets,pipeline:pipeline,
		matchHistory:history,champions:champions,ctx:ctx,cancel:cancel,status:HexRuntimeStatus{Running:true},
	}
}

func TestHexHTTPRoutesPreserveExistingPageAndAPIPaths(t *testing.T) {
	runtime:=newHTTPTestRuntime(t)
	defer runtime.cancel()
	for path,want:=range map[string]string{"/":"manager page","/display":"display page","/bar":"bar page","/static/style.css":"body{}"} {
		response:=httptest.NewRecorder()
		runtime.routes().ServeHTTP(response,httptest.NewRequest(http.MethodGet,path,nil))
		if response.Code!=http.StatusOK||response.Body.String()!=want {
			t.Fatalf("GET %s: status=%d body=%q",path,response.Code,response.Body.String())
		}
	}
	health:=httptest.NewRecorder()
	runtime.routes().ServeHTTP(health,httptest.NewRequest(http.MethodGet,"/api/health",nil))
	if health.Code!=http.StatusOK||health.Header().Get("Access-Control-Allow-Origin")!="*" {
		t.Fatalf("health endpoint status=%d headers=%v",health.Code,health.Header())
	}
}

func TestHexHTTPStateAndActionClearRemainCompatible(t *testing.T) {
	runtime:=newHTTPTestRuntime(t)
	defer runtime.cancel()
	path:=filepath.Join(runtime.screenshotDir,"GameShot_test.png")
	if err:=os.WriteFile(path,[]byte("png"),0600);err!=nil{t.Fatal(err)}
	if _,err:=runtime.store.Append(HexCard{Key:"card-1",Filename:"GameShot_test.png"});err!=nil{t.Fatal(err)}
	stateResponse:=httptest.NewRecorder()
	runtime.routes().ServeHTTP(stateResponse,httptest.NewRequest(http.MethodGet,"/api/state",nil))
	var state map[string]any
	if err:=json.Unmarshal(stateResponse.Body.Bytes(),&state);err!=nil{t.Fatal(err)}
	cards,ok:=state["cards"].([]any)
	if !ok||len(cards)!=1||state["screenshot_dir"]!=runtime.screenshotDir {
		t.Fatalf("unexpected state API payload: %#v",state)
	}
	body,_:=json.Marshal(map[string]string{"action":"clear"})
	response:=httptest.NewRecorder()
	request:=httptest.NewRequest(http.MethodPost,"/api/action",bytes.NewReader(body))
	request.Header.Set("Content-Type","application/json")
	runtime.routes().ServeHTTP(response,request)
	if response.Code!=http.StatusOK { t.Fatalf("clear status=%d body=%s",response.Code,response.Body.String()) }
	after,err:=runtime.store.Snapshot()
	if err!=nil{t.Fatal(err)}
	if len(after.Cards)!=0 { t.Fatalf("cards after clear: %#v",after.Cards) }
	if _,err:=os.Stat(path);!os.IsNotExist(err){t.Fatalf("screenshot still exists: %v",err)}
}

func TestHexHTTPBarConfigAndSnapshot(t *testing.T) {
	runtime:=newHTTPTestRuntime(t)
	defer runtime.cancel()
	configBody:=[]byte(`{"max_games":200,"mode_filter":1,"batch_gap_min":0,"show_lobby_member_count":false}`)
	configResponse:=httptest.NewRecorder()
	configRequest:=httptest.NewRequest(http.MethodPost,"/api/bar-config",bytes.NewReader(configBody))
	configRequest.Header.Set("Content-Type","application/json")
	runtime.routes().ServeHTTP(configResponse,configRequest)
	if configResponse.Code!=http.StatusOK { t.Fatalf("save config status=%d body=%s",configResponse.Code,configResponse.Body.String()) }
	config,err:=runtime.matchHistory.Config()
	if err!=nil{t.Fatal(err)}
	if config.MaxGames!=100||config.ModeFilter!=1||config.BatchGapMin!=1||config.ShowLobbyMemberCount {
		t.Fatalf("saved config not normalized: %+v",config)
	}
	snapshotResponse:=httptest.NewRecorder()
	runtime.routes().ServeHTTP(snapshotResponse,httptest.NewRequest(http.MethodGet,"/api/snapshot",nil))
	if snapshotResponse.Code!=http.StatusOK { t.Fatalf("snapshot status=%d body=%s",snapshotResponse.Code,snapshotResponse.Body.String()) }
}


func TestHexHTTPShutdownMustUseModuleManager(t *testing.T) {
	runtime := newHTTPTestRuntime(t)
	defer runtime.cancel()
	body := []byte(`{"action":"shutdown"}`)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/action", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	runtime.routes().ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("shutdown status = %d, want %d", response.Code, http.StatusConflict)
	}
	if !runtime.Status().Running {
		t.Fatal("direct HTTP shutdown bypassed the module lifecycle")
	}
}

func TestHexHTTPDeleteMissingCardReturnsNotFound(t *testing.T) {
	runtime := newHTTPTestRuntime(t)
	defer runtime.cancel()
	body := []byte(`{"action":"delete","key":"missing"}`)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/action", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	runtime.routes().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("delete missing card status = %d, want %d; body=%s", response.Code, http.StatusNotFound, response.Body.String())
	}
}

func TestHexHTTPAssetUpdateBusyResponsesRemainCompatible(t *testing.T) {
	runtime := newHTTPTestRuntime(t)
	defer runtime.cancel()
	runtime.assetTaskMu.Lock()
	defer runtime.assetTaskMu.Unlock()

	normal := httptest.NewRecorder()
	runtime.routes().ServeHTTP(normal, httptest.NewRequest(http.MethodPost, "/api/update-assets", nil))
	if normal.Code != http.StatusAccepted {
		t.Fatalf("normal update while busy status = %d, want %d", normal.Code, http.StatusAccepted)
	}
	var normalPayload map[string]any
	if err := json.Unmarshal(normal.Body.Bytes(), &normalPayload); err != nil {
		t.Fatal(err)
	}
	if normalPayload["ok"] != true || normalPayload["running"] != true {
		t.Fatalf("normal update busy response = %#v", normalPayload)
	}

	reset := httptest.NewRecorder()
	runtime.routes().ServeHTTP(reset, httptest.NewRequest(http.MethodPost, "/api/reset-update-assets", nil))
	if reset.Code != http.StatusConflict {
		t.Fatalf("reset update while busy status = %d, want %d", reset.Code, http.StatusConflict)
	}
	var resetPayload map[string]any
	if err := json.Unmarshal(reset.Body.Bytes(), &resetPayload); err != nil {
		t.Fatal(err)
	}
	if resetPayload["ok"] != false || resetPayload["running"] != true {
		t.Fatalf("reset update busy response = %#v", resetPayload)
	}
}

func TestHexHTTPAssetUpdateRejectsStoppingRuntime(t *testing.T) {
	runtime := newHTTPTestRuntime(t)
	defer runtime.cancel()
	runtime.mu.Lock()
	runtime.stopping = true
	runtime.mu.Unlock()

	response := httptest.NewRecorder()
	runtime.routes().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/update-assets", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("asset update while stopping status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestHexHTTPDeleteReportsRemovedScreenshotCount(t *testing.T) {
	runtime := newHTTPTestRuntime(t)
	defer runtime.cancel()
	path := filepath.Join(runtime.screenshotDir, "GameShot_delete.png")
	if err := os.WriteFile(path, []byte("png"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.store.Append(HexCard{Key: "delete-me", Filename: filepath.Base(path)}); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"action":"delete","key":"delete-me"}`)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/action", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	runtime.routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["deleted_count"] != float64(1) {
		t.Fatalf("deleted_count = %#v, want 1", payload["deleted_count"])
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("deleted screenshot still exists: %v", err)
	}
}
