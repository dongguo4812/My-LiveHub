package lolhex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type HexConfig struct {
	ScreenshotDir          string `json:"screenshot_dir"`
	Host                   string `json:"host"`
	Port                   int    `json:"port"`
	ScanInterval           float64 `json:"scan_interval"`
	AssetCheckInterval     int    `json:"asset_check_interval"`
	VersionCheckInterval   int    `json:"version_check_interval"`
	GameflowCheckInterval  int    `json:"gameflow_check_interval"`
	OCRIntraOpNumThreads   int    `json:"ocr_intra_op_num_threads"`
	OCRInterOpNumThreads   int    `json:"ocr_inter_op_num_threads"`
	LOLClientPath          string `json:"lol_client_path"`
}

func DefaultHexConfig() HexConfig {
	return HexConfig{
		ScreenshotDir:"screenshots/inbox", Host:"127.0.0.1", Port:8767,
		ScanInterval:1, AssetCheckInterval:3600, VersionCheckInterval:3600,
		GameflowCheckInterval:10, OCRIntraOpNumThreads:2, OCRInterOpNumThreads:1,
		LOLClientPath:`D:\WeGameApps\英雄联盟（含经典模式）`,
	}
}

func LoadHexConfig(path string) (HexConfig,error) {
	if strings.TrimSpace(path)=="" { return HexConfig{},errors.New("LOL Hex config path is required") }
	config:=DefaultHexConfig()
	changed:=false
	raw:=make(map[string]json.RawMessage)
	data,err:=os.ReadFile(path)
	if err!=nil && !errors.Is(err,os.ErrNotExist) { return HexConfig{},fmt.Errorf("read LOL Hex config: %w",err) }
	if err==nil {
		if err:=json.Unmarshal(data,&raw);err!=nil { return HexConfig{},fmt.Errorf("decode LOL Hex config: %w",err) }
	}
	decode:=func(key string,target any) {
		value,ok:=raw[key]
		if !ok { changed=true;return }
		if json.Unmarshal(value,target)!=nil { changed=true }
	}
	decode("screenshot_dir",&config.ScreenshotDir)
	decode("host",&config.Host)
	decode("port",&config.Port)
	decode("scan_interval",&config.ScanInterval)
	decode("asset_check_interval",&config.AssetCheckInterval)
	decode("version_check_interval",&config.VersionCheckInterval)
	decode("gameflow_check_interval",&config.GameflowCheckInterval)
	decode("ocr_intra_op_num_threads",&config.OCRIntraOpNumThreads)
	decode("ocr_inter_op_num_threads",&config.OCRInterOpNumThreads)
	decode("lol_client_path",&config.LOLClientPath)
	defaults:=DefaultHexConfig()
	if strings.TrimSpace(config.ScreenshotDir)=="" { config.ScreenshotDir=defaults.ScreenshotDir;changed=true }
	if config.Host!="127.0.0.1" && config.Host!="localhost" && config.Host!="::1" { config.Host=defaults.Host;changed=true }
	if config.Port<1 || config.Port>65535 { config.Port=defaults.Port;changed=true }
	if config.ScanInterval<0.2 || config.ScanInterval>60 { config.ScanInterval=defaults.ScanInterval;changed=true }
	if config.AssetCheckInterval<60 { config.AssetCheckInterval=defaults.AssetCheckInterval;changed=true }
	if config.VersionCheckInterval<10 { config.VersionCheckInterval=defaults.VersionCheckInterval;changed=true }
	if config.GameflowCheckInterval<1 || config.GameflowCheckInterval>60 { config.GameflowCheckInterval=defaults.GameflowCheckInterval;changed=true }
	if config.OCRIntraOpNumThreads<1 || config.OCRIntraOpNumThreads>64 { config.OCRIntraOpNumThreads=defaults.OCRIntraOpNumThreads;changed=true }
	if config.OCRInterOpNumThreads<1 || config.OCRInterOpNumThreads>64 { config.OCRInterOpNumThreads=defaults.OCRInterOpNumThreads;changed=true }
	if strings.TrimSpace(config.LOLClientPath)=="" { config.LOLClientPath=defaults.LOLClientPath;changed=true }
	if changed || err!=nil {
		encoded,marshalErr:=json.MarshalIndent(config,"","  ")
		if marshalErr!=nil { return HexConfig{},marshalErr }
		if writeErr:=writeHexBytesAtomic(path,encoded);writeErr!=nil { return HexConfig{},fmt.Errorf("persist LOL Hex config defaults: %w",writeErr) }
	}
	return config,nil
}

func ResolveHexDataRoot(runtimeDir string) (string,error) {
	if strings.TrimSpace(runtimeDir)=="" { return "",errors.New("LOL Hex runtime directory is required") }
	packaged:=filepath.Join(runtimeDir,"dist","lol_hex_display","lol_hex_display.exe")
	if _,err:=os.Stat(packaged);err==nil {
		return filepath.Join(runtimeDir,"dist","lol_hex_display"),nil
	} else if !errors.Is(err,os.ErrNotExist) { return "",err }
	return runtimeDir,nil
}

func ResolveScreenshotDirectory(dataRoot,configured string) (string,error) {
	if strings.TrimSpace(dataRoot)=="" { return "",errors.New("LOL Hex data root is required") }
	if strings.TrimSpace(configured)=="" { configured="screenshots/inbox" }
	value:=os.ExpandEnv(strings.TrimSpace(configured))
	if strings.HasPrefix(value,"~/") || strings.HasPrefix(value,"~"+string(filepath.Separator)) {
		home,err:=os.UserHomeDir();if err!=nil{return "",err};value=filepath.Join(home,value[2:])
	}
	if !filepath.IsAbs(value) { value=filepath.Join(dataRoot,value) }
	absolute,err:=filepath.Abs(value);if err!=nil{return "",err}
	if err:=os.MkdirAll(absolute,0755);err!=nil{return "",fmt.Errorf("create LOL Hex screenshot directory: %w",err)}
	return filepath.Clean(absolute),nil
}
