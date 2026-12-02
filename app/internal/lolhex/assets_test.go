package lolhex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeTencentAssetsSupportsBothPayloadShapes(t *testing.T) {
	for _, payload := range []string{
		`{"data":[{"augmentID":"1","name_cn":"火焰飞弹","small_Icon":"//cdn.example/icon.png","level":"kGold"}]}`,
		`{"list":[{"id":"1","name":"火焰飞弹","icon":"https://cdn.example/icon.png"}]}`,
		`[{"id":"1","name":"火焰飞弹"}]`,
	} {
		assets, err := NormalizeTencentAssets([]byte(payload))
		if err != nil {
			t.Fatalf("NormalizeTencentAssets(%s): %v", payload, err)
		}
		asset, ok := assets["1"]
		if !ok || asset.Name != "火焰飞弹" || asset.Source != "tencent" {
			t.Fatalf("unexpected normalized Tencent asset: %#v", assets)
		}
	}
}

func TestNormalizeCommunityDragonFiltersNonARAMAndBuildsSafeURL(t *testing.T) {
	payload := []map[string]any{
		{"id":"1","nameTRA":"火焰飞弹","augmentNameId":"ARAM_FIRE","augmentSmallIconPath":"/lol-game-data/assets/ASSETS/Items/Icons2D/a.png","rarity":"kPrismatic"},
		{"id":"2","nameTRA":"普通强化","augmentNameId":"SR_NORMAL","augmentSmallIconPath":"/lol-game-data/assets/other.png","rarity":"kGold"},
		{"id":"3","nameTRA":"危险路径","augmentNameId":"ARAM_BAD","augmentSmallIconPath":"/lol-game-data/assets/../secret.png","rarity":"kGold"},
		{"id":"4","nameTRA":"Kiwi强化","augmentNameId":"SR_KIWI","augmentSmallIconPath":"/lol-game-data/assets/ASSETS/kiwi/augment.png","rarity":"kSilver"},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := NormalizeCommunityDragonAssets(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 3 {
		t.Fatalf("asset count = %d, want 3", len(assets))
	}
	if assets["1"].Level != "kPrismatic" || assets["1"].IconURL == "" {
		t.Fatalf("valid ARAM asset was not normalized: %+v", assets["1"])
	}
	if assets["4"].Name != "Kiwi强化" || assets["4"].IconURL == "" { t.Fatalf("kiwi icon path was not recognized as ARAM data: %+v", assets["4"]) }
	if assets["3"].IconURL != "" {
		t.Fatalf("unsafe asset path produced URL: %q", assets["3"].IconURL)
	}
}

func TestMergeAugmentAssetsKeepsTencentPriorityAndFillsRarity(t *testing.T) {
	tencent := map[string]HexAsset{
		"same": {ID:"same", Name:"腾讯名称", IconURL:"https://tencent/icon.png", Source:"tencent"},
		"fallback": {ID:"fallback", Name:"腾讯名称保留", Source:"tencent"},
	}
	cdragon := map[string]HexAsset{
		"same": {ID:"same", Name:"社区名称", IconURL:"https://community/icon.png", Level:"kGold", Source:"cdragon"},
		"extra": {ID:"extra", Name:"补充海克斯", Level:"kPrismatic", Source:"cdragon"},
		"fallback": {ID:"fallback", Name:"社区名称不覆盖", IconURL:"https://community/fallback.png", Level:"kSilver", Source:"cdragon"},
	}
	merged := MergeAugmentAssets(tencent, cdragon)
	if merged["same"].Name != "腾讯名称" || merged["same"].IconURL != "https://tencent/icon.png" || merged["same"].Level != "kGold" {
		t.Fatalf("Tencent record priority or rarity merge failed: %+v", merged["same"])
	}
	if merged["extra"].Name != "补充海克斯" || len(merged) != 3 {
		t.Fatalf("CommunityDragon supplement missing: %#v", merged)
	}
	if merged["fallback"].Name != "腾讯名称保留" || merged["fallback"].IconURL != "https://community/fallback.png" || merged["fallback"].Level != "kSilver" {
		t.Fatalf("CommunityDragon should fill only missing Tencent icon and rarity: %+v", merged["fallback"])
	}
}

func TestCommunityDragonAssetURLRejectsTraversalAndUnexpectedPrefix(t *testing.T) {
	if got := communityDragonAssetURL("/lol-game-data/assets/../private.png"); got != "" {
		t.Fatalf("path traversal accepted: %q", got)
	}
	if got := communityDragonAssetURL("/other/path.png"); got != "" {
		t.Fatalf("unexpected prefix accepted: %q", got)
	}
}


func TestNewAssetManagerRecoversCorruptIndexWithBackup(t *testing.T) {
	dataDir := t.TempDir()
	indexPath := filepath.Join(dataDir, "hex_assets.json")
	corrupt := []byte(`{"broken":`)
	if err := os.WriteFile(indexPath, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := NewAssetManager(dataDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(manager.Snapshot()) != 0 {
		t.Fatalf("corrupt index should recover as empty: %#v", manager.Snapshot())
	}
	backups, err := filepath.Glob(indexPath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("corrupt index backup count = %d, want 1", len(backups))
	}
	backup, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != string(corrupt) {
		t.Fatalf("corrupt index backup changed: %q", backup)
	}
}
