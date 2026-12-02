package lolhex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadHexConfigCreatesAllDefaultsImmediately(t *testing.T) {
	path:=filepath.Join(t.TempDir(),"lol_hex_display.json")
	config,err:=LoadHexConfig(path)
	if err!=nil { t.Fatal(err) }
	defaults:=DefaultHexConfig()
	if config!=defaults { t.Fatalf("config=%+v defaults=%+v",config,defaults) }
	data,err:=os.ReadFile(path)
	if err!=nil { t.Fatal(err) }
	var saved map[string]any
	if err:=json.Unmarshal(data,&saved);err!=nil { t.Fatal(err) }
	for _,key:=range []string{"screenshot_dir","host","port","scan_interval","asset_check_interval","version_check_interval","gameflow_check_interval","ocr_intra_op_num_threads","ocr_inter_op_num_threads","lol_client_path"} {
		if _,ok:=saved[key];!ok { t.Fatalf("default config field %q was not persisted",key) }
	}
}

func TestLoadHexConfigRepairsInvalidValues(t *testing.T) {
	path:=filepath.Join(t.TempDir(),"config.json")
	if err:=os.WriteFile(path,[]byte(`{"host":"0.0.0.0","port":99999,"scan_interval":0.01,"asset_check_interval":1,"version_check_interval":1,"gameflow_check_interval":100,"ocr_intra_op_num_threads":0,"ocr_inter_op_num_threads":100}`),0600);err!=nil { t.Fatal(err) }
	config,err:=LoadHexConfig(path)
	if err!=nil { t.Fatal(err) }
	defaults:=DefaultHexConfig()
	if config.Host!=defaults.Host || config.Port!=defaults.Port || config.ScanInterval!=defaults.ScanInterval ||
		config.AssetCheckInterval!=defaults.AssetCheckInterval || config.VersionCheckInterval!=defaults.VersionCheckInterval ||
		config.GameflowCheckInterval!=defaults.GameflowCheckInterval || config.OCRIntraOpNumThreads!=defaults.OCRIntraOpNumThreads ||
		config.OCRInterOpNumThreads!=defaults.OCRInterOpNumThreads {
		t.Fatalf("invalid config was not repaired: %+v",config)
	}
}

func TestResolveScreenshotDirectoryUsesRuntimeRoot(t *testing.T) {
	root:=t.TempDir()
	path,err:=ResolveScreenshotDirectory(root,filepath.Join("screenshots","inbox"))
	if err!=nil { t.Fatal(err) }
	if path!=filepath.Join(root,"screenshots","inbox") { t.Fatalf("screenshot path=%q",path) }
	if info,err:=os.Stat(path);err!=nil || !info.IsDir() { t.Fatalf("screenshot directory missing: %v",err) }
}

func TestResolveHexDataRootUsesPackagedPageResourceDirectory(t *testing.T) {
	root := t.TempDir()
	packagedRoot := filepath.Join(root, "dist", "lol_hex_display")
	if err := os.MkdirAll(packagedRoot, 0755); err != nil {
		t.Fatal(err)
	}
	templates := filepath.Join(packagedRoot, "templates")
	if err := os.MkdirAll(templates, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(templates, "manager.html"), []byte("page"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveHexDataRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != packagedRoot {
		t.Fatalf("data root=%q, want %q", resolved, packagedRoot)
	}
}
