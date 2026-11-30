package tft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const tftAugmentSource = "https://raw.communitydragon.org/latest/cdragon/tft/zh_cn.json"

type TFTAugmentRecord struct {
	APIName string `json:"api_name"`
	Name string `json:"name"`
	Description string `json:"description,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
	Icon string `json:"icon,omitempty"`
}

type TFTAugmentIndex struct {
	Version int `json:"version"`
	SetNumber int `json:"set_number"`
	SetNames []string `json:"set_names,omitempty"`
	Source string `json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
	AugmentCount int `json:"augment_count"`
	MissingAssetCount int `json:"missing_asset_count"`
	Augments []TFTAugmentRecord `json:"augments"`
}

type TFTAugmentIndexResult struct {
	SetNumber int `json:"set_number"`
	SetNames []string `json:"set_names,omitempty"`
	AugmentCount int `json:"augment_count"`
	DownloadedIcons int `json:"downloaded_icons"`
	MissingIcons int `json:"missing_icons"`
	UpdatedAt time.Time `json:"updated_at"`
}

var tftAugmentUpdateMu sync.Mutex
var tftAugmentSlugPattern = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (s *TFTService) augmentDataDir() string { return filepath.Join(s.rootDir, "data", "augments") }
func (s *TFTService) augmentCacheDir() string { return filepath.Join(s.rootDir, "cache", "augments") }

// GetAugmentIndex returns the last successfully generated local index.
func (s *TFTService) GetAugmentIndex() (TFTAugmentIndex, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" { return TFTAugmentIndex{}, errors.New("TFT 数据目录不可用") }
	path := filepath.Join(s.augmentDataDir(), "index.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) { return TFTAugmentIndex{Augments: []TFTAugmentRecord{}}, nil }
	if err != nil { return TFTAugmentIndex{}, err }
	var index TFTAugmentIndex
	if err := json.Unmarshal(raw, &index); err != nil { return TFTAugmentIndex{}, fmt.Errorf("解析本地海克斯索引失败: %w", err) }
	return index, nil
}

// UpdateAugmentIndex fetches the current TFT set catalogue, then atomically
// replaces the index only after the new metadata has been validated.
func (s *TFTService) UpdateAugmentIndex() (TFTAugmentIndexResult, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" { return TFTAugmentIndexResult{}, errors.New("TFT 数据目录不可用") }
	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tftAugmentSource, nil)
	if err != nil { return TFTAugmentIndexResult{}, err }
	req.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
	resp, err := (&http.Client{Timeout: 90*time.Second}).Do(req)
	if err != nil { return TFTAugmentIndexResult{}, fmt.Errorf("获取 CommunityDragon 海克斯数据失败: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return TFTAugmentIndexResult{}, fmt.Errorf("获取海克斯数据失败，HTTP %d", resp.StatusCode) }
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil { return TFTAugmentIndexResult{}, err }
	var payload struct {
		SetData []struct {
			Number int `json:"number"`
			Name string `json:"name"`
			Augments []string `json:"augments"`
		} `json:"setData"`
		Items []struct {
			APIName string `json:"apiName"`
			Name string `json:"name"`
			Description string `json:"desc"`
			Icon string `json:"icon"`
			Aliases []string `json:"aliases"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil { return TFTAugmentIndexResult{}, fmt.Errorf("解析 CommunityDragon 数据失败: %w", err) }
	if len(payload.SetData) == 0 || len(payload.Items) == 0 { return TFTAugmentIndexResult{}, errors.New("CommunityDragon 数据缺少赛季或物品索引，未覆盖现有数据") }
	setNumber := 0
	for _, set := range payload.SetData { if set.Number > setNumber { setNumber = set.Number } }
	if setNumber <= 0 { return TFTAugmentIndexResult{}, errors.New("无法识别当前 TFT Set，未覆盖现有数据") }
	setIDs, setNames := map[string]bool{}, map[string]bool{}
	for _, set := range payload.SetData {
		if set.Number != setNumber { continue }
		for _, id := range set.Augments { if strings.TrimSpace(id) != "" { setIDs[id] = true } }
		if strings.TrimSpace(set.Name) != "" { setNames[set.Name] = true }
	}
	if len(setIDs) == 0 { return TFTAugmentIndexResult{}, errors.New("当前 Set 未提供海克斯 ID，未覆盖现有数据") }
	items := make(map[string]struct{ name, description, icon string; aliases []string }, len(payload.Items))
	for _, item := range payload.Items {
		if item.APIName == "" { continue }
		items[item.APIName] = struct{ name, description, icon string; aliases []string }{item.Name, item.Description, item.Icon, item.Aliases}
	}
	ids := make([]string, 0, len(setIDs))
	for id := range setIDs { ids = append(ids, id) }
	sort.Strings(ids)
	index := TFTAugmentIndex{Version: 1, SetNumber: setNumber, Source: tftAugmentSource, UpdatedAt: time.Now().UTC(), Augments: make([]TFTAugmentRecord, 0, len(ids))}
	for name := range setNames { index.SetNames = append(index.SetNames, name) }
	sort.Strings(index.SetNames)

	cacheDir := filepath.Join(s.augmentCacheDir(), fmt.Sprintf("set%d", setNumber))
	if err := os.MkdirAll(cacheDir, 0700); err != nil { return TFTAugmentIndexResult{}, err }
	client := &http.Client{Timeout: 20*time.Second}
	downloaded, missing := 0, 0
	for _, id := range ids {
		item, ok := items[id]
		if !ok || strings.TrimSpace(item.name) == "" { return TFTAugmentIndexResult{}, fmt.Errorf("当前 Set 的海克斯 %s 缺少名称，拒绝生成不完整索引", id) }
		record := TFTAugmentRecord{APIName:id, Name:strings.TrimSpace(item.name), Description:strings.TrimSpace(item.description), Aliases:append([]string(nil), item.aliases...)}
		if record.Aliases == nil { record.Aliases = []string{record.Name} } else { record.Aliases = append(record.Aliases, record.Name) }
		record.Aliases = uniqueTFTStrings(record.Aliases)
		if strings.TrimSpace(item.icon) != "" {
			urls := tftAugmentIconURLs(item.icon)
			for _, iconURL := range urls {
				iconReq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
				if reqErr != nil { continue }
				iconReq.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
				iconResp, fetchErr := client.Do(iconReq)
				if fetchErr != nil { continue }
				data, readErr := io.ReadAll(io.LimitReader(iconResp.Body, 8<<20))
				_ = iconResp.Body.Close()
				if readErr != nil || iconResp.StatusCode != http.StatusOK || len(data) < 8 || string(data[:8]) != string([]byte{137,80,78,71,13,10,26,10}) { continue }
				sum := sha256.Sum256([]byte(id))
				fileName := hex.EncodeToString(sum[:8]) + ".png"
				target := filepath.Join(cacheDir, fileName)
				if writeErr := os.WriteFile(target, data, 0600); writeErr != nil { continue }
				record.Icon = filepath.ToSlash(filepath.Join("augments", fmt.Sprintf("set%d", setNumber), fileName))
				downloaded++
				break
			}
		}
		if record.Icon == "" { missing++ }
		index.Augments = append(index.Augments, record)
	}
	index.AugmentCount, index.MissingAssetCount = len(index.Augments), missing
	if index.AugmentCount == 0 { return TFTAugmentIndexResult{}, errors.New("当前 Set 没有可用海克斯记录，未覆盖现有数据") }
	if err := os.MkdirAll(s.augmentDataDir(), 0700); err != nil { return TFTAugmentIndexResult{}, err }
	encoded, err := json.MarshalIndent(index, "", "  ")
	if err != nil { return TFTAugmentIndexResult{}, err }
	target := filepath.Join(s.augmentDataDir(), "index.json")
	tmp, err := os.CreateTemp(s.augmentDataDir(), "index-*.tmp")
	if err != nil { return TFTAugmentIndexResult{}, err }
	tmpName := tmp.Name()
	if _, err = tmp.Write(encoded); err == nil { err = tmp.Sync() }
	if closeErr := tmp.Close(); err == nil { err = closeErr }
	if err == nil { err = os.Rename(tmpName, target) }
	if err != nil { _ = os.Remove(tmpName); return TFTAugmentIndexResult{}, fmt.Errorf("保存海克斯索引失败: %w", err) }
	return TFTAugmentIndexResult{SetNumber:setNumber, SetNames:index.SetNames, AugmentCount:index.AugmentCount, DownloadedIcons:downloaded, MissingIcons:missing, UpdatedAt:index.UpdatedAt}, nil
}

// ResetAugmentIndex clears only TFT augment index data, OCR cards and screenshots.
// It deliberately leaves match history, rank icons, settings and unrelated caches intact.
func (s *TFTService) ResetAugmentIndex() error {
	if s == nil || strings.TrimSpace(s.rootDir) == "" { return errors.New("TFT 数据目录不可用") }
	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()
	for _, path := range []string{
		filepath.Join(s.augmentDataDir(), "index.json"),
		filepath.Join(s.augmentDataDir(), "cards"),
		filepath.Join(s.augmentDataDir(), "screenshots"),
		s.augmentCacheDir(),
	} {
		if err := os.RemoveAll(path); err != nil { return fmt.Errorf("清理海克斯资源 %q 失败: %w", path, err) }
	}
	return nil
}

func uniqueTFTStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values { value = strings.TrimSpace(value); if value != "" && !seen[value] { seen[value] = true; out = append(out, value) } }
	return out
}

func tftAugmentIconURLs(icon string) []string {
	path := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(icon), "\\", "/"))
	const marker = "/lol-game-data/assets/"
	if index := strings.Index(path, marker); index >= 0 {
		relative := strings.TrimPrefix(path[index+len(marker):], "/")
		relative = strings.TrimSuffix(relative, ".tex")
		return []string{"https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/default/" + relative + ".png"}
	}
	path = strings.TrimLeft(path, "/")
	path = strings.TrimPrefix(path, "game/")
	if !strings.HasPrefix(path, "assets/") { path = "assets/" + path }
	path = strings.TrimSuffix(path, ".tex")
	return []string{"https://raw.communitydragon.org/latest/game/" + path + ".png"}
}

