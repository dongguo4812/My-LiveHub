package lolhex

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type assetRoundTripper func(*http.Request) (*http.Response,error)
func (fn assetRoundTripper) RoundTrip(req *http.Request)(*http.Response,error){return fn(req)}

func assetResponse(req *http.Request,status int,body []byte)*http.Response{
	return &http.Response{StatusCode:status,Body:io.NopCloser(bytes.NewReader(body)),Header:make(http.Header),Request:req}
}

func TestAssetManagerUsesCommunityDragonWhenTencentFails(t *testing.T){
	manager,err:=NewAssetManager(t.TempDir(),nil);if err!=nil{t.Fatal(err)}
	manager.client=&http.Client{Transport:assetRoundTripper(func(req *http.Request)(*http.Response,error){
		if strings.Contains(req.URL.Host,"game.gtimg.cn"){return assetResponse(req,http.StatusServiceUnavailable,nil),nil}
		if strings.Contains(req.URL.Host,"communitydragon.org"){
			return assetResponse(req,http.StatusOK,[]byte(`[{"id":"7","nameTRA":"社区补充","augmentNameId":"ARAM_EXTRA","rarity":"kGold"}]`)),nil
		}
		return nil,errors.New("unexpected asset URL: "+req.URL.String())
	})}
	if err:=manager.Update(t.Context(),false);err!=nil{t.Fatal(err)}
	asset,ok:=manager.Asset("7")
	if !ok||asset.Name!="社区补充"||asset.Source!="cdragon"||asset.Level!="kGold"{
		t.Fatalf("CommunityDragon fallback asset missing: %+v",asset)
	}
}

func TestAssetManagerPreservesPreviousIndexWhenBothSourcesFail(t *testing.T){
	dataDir:=t.TempDir()
	if err:=writeHexJSON(dataDir+"/hex_assets.json",map[string]HexAsset{
		"old":{ID:"old",Name:"旧索引",Source:"tencent"},
	});err!=nil{t.Fatal(err)}
	manager,err:=NewAssetManager(dataDir,nil);if err!=nil{t.Fatal(err)}
	manager.client=&http.Client{Transport:assetRoundTripper(func(req *http.Request)(*http.Response,error){
		return assetResponse(req,http.StatusServiceUnavailable,nil),nil
	})}
	if err:=manager.Update(t.Context(),false);err==nil{t.Fatal("expected both source failures")}
	asset,ok:=manager.Asset("old")
	if !ok||asset.Name!="旧索引"{t.Fatalf("previous index was lost: %+v",manager.Snapshot())}
}

func TestAssetManagerResetIndexKeepsIconCacheAndSourceMap(t *testing.T) {
	dataDir:=t.TempDir()
	if err:=writeHexJSON(dataDir+"/hex_assets.json",map[string]HexAsset{"1":{ID:"1",Name:"保留前的索引"}});err!=nil{t.Fatal(err)}
	iconPath:=dataDir+"/hex_icons/1.png"
	if err:=os.MkdirAll(filepath.Dir(iconPath),0755);err!=nil{t.Fatal(err)}
	if err:=os.WriteFile(iconPath,[]byte("cached icon"),0600);err!=nil{t.Fatal(err)}
	sourcePath:=dataDir+"/hex_icon_sources.json"
	if err:=writeHexJSON(sourcePath,map[string]string{"1":"https://cdn.example/1.png"});err!=nil{t.Fatal(err)}
	manager,err:=NewAssetManager(dataDir,nil);if err!=nil{t.Fatal(err)}
	if err:=manager.ResetIndex();err!=nil{t.Fatal(err)}
	if len(manager.Snapshot())!=0{t.Fatalf("asset index was not cleared: %+v",manager.Snapshot())}
	if _,err:=os.Stat(dataDir+"/hex_assets.json");!os.IsNotExist(err){t.Fatalf("index file remains: %v",err)}
	if _,err:=os.Stat(iconPath);err!=nil{t.Fatalf("icon cache was deleted: %v",err)}
	if _,err:=os.Stat(sourcePath);err!=nil{t.Fatalf("icon source map was deleted: %v",err)}
}

func TestAssetManagerReportsSavedCardRaritySyncFailure(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "screenshots"), 0755); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dataDir, "state.json")
	if err := os.WriteFile(statePath, []byte(`{"cards":[`), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewHexCardStore(statePath, filepath.Join(dataDir, "screenshots"))
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewAssetManager(dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	manager.SetCardStore(store)
	manager.client = &http.Client{Transport: assetRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "game.gtimg.cn") {
			return assetResponse(req, http.StatusOK, []byte(`{"data":[{"augmentID":"7","name_cn":"测试海克斯","level":"kGold"}]}`)), nil
		}
		if strings.Contains(req.URL.Host, "communitydragon.org") {
			return assetResponse(req, http.StatusOK, []byte(`[{"id":"7","nameTRA":"社区名称","augmentNameId":"ARAM_TEST"}]`)), nil
		}
		return nil, errors.New("unexpected asset URL: " + req.URL.String())
	})}

	if err := manager.Update(t.Context(), false); err == nil || !strings.Contains(err.Error(), "synchronize saved card rarity levels") {
		t.Fatalf("Update error = %v, want saved-card rarity synchronization failure", err)
	}
	if asset, ok := manager.Asset("7"); !ok || asset.Level != "kGold" {
		t.Fatalf("valid downloaded index should remain available after card sync failure: %+v", asset)
	}
}
