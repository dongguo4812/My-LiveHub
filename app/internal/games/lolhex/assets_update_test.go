package lolhex

import (
	"bytes"
	"errors"
	"io"
	"net/http"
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
