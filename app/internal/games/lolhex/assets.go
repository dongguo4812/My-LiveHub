package lolhex

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	tencentAugmentsURL = "https://game.gtimg.cn/images/lol/act/img/js/kiwi/kiwi_augments.json"
	cdragonAugmentsURL = "https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/zh_cn/v1/cherry-augments.json"
)

type HexAsset struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	IconURL string `json:"icon_url"`
	Level   string `json:"level,omitempty"`
	Source  string `json:"source"`
}

type AssetManager struct {
	mu          sync.RWMutex
	index       map[string]HexAsset
	indexPath   string
	iconDir     string
	sourcePath  string
	client      *http.Client
	logger      interface{ Printf(string, ...any) }
	cardStore   *HexCardStore
}

func NewAssetManager(dataDir string, logger interface{ Printf(string, ...any) }) (*AssetManager, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("LOL Hex asset data directory is required")
	}
	if logger == nil {
		logger = discardLogger{}
	}
	iconDir := filepath.Join(dataDir, "hex_icons")
	if err := os.MkdirAll(iconDir, 0755); err != nil {
		return nil, fmt.Errorf("create LOL Hex icon cache: %w", err)
	}
	manager := &AssetManager{
		index: make(map[string]HexAsset), indexPath: filepath.Join(dataDir, "hex_assets.json"),
		iconDir: iconDir, sourcePath: filepath.Join(dataDir, "hex_icon_sources.json"),
		client: &http.Client{Timeout: 30 * time.Second}, logger: logger,
	}
	if data, err := os.ReadFile(manager.indexPath); err == nil {
		if decodeErr := json.Unmarshal(data, &manager.index); decodeErr != nil {
			backupPath := fmt.Sprintf("%s.corrupt-%d", manager.indexPath, time.Now().UnixNano())
			if backupErr := os.Rename(manager.indexPath, backupPath); backupErr != nil {
				if backupErr = os.WriteFile(backupPath, data, 0600); backupErr != nil {
					return nil, fmt.Errorf("decode cached LOL Hex assets: %w (preserve corrupt backup: %v)", decodeErr, backupErr)
				}
				if removeErr := os.Remove(manager.indexPath); removeErr != nil {
					return nil, fmt.Errorf("decode cached LOL Hex assets: %w (remove corrupt source: %v)", decodeErr, removeErr)
				}
			}
			manager.logger.Printf("[LOL Hex] 缓存索引损坏，已备份并等待后台重建：%v", decodeErr)
			manager.index = make(map[string]HexAsset)
		}
		if manager.index == nil {
			manager.index = make(map[string]HexAsset)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read cached LOL Hex assets: %w", err)
	}
	return manager, nil
}

type discardLogger struct{}
func (discardLogger) Printf(string, ...any) {}

func NormalizeTencentAssets(payload []byte) (map[string]HexAsset, error) {
	var raw any
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, fmt.Errorf("decode Tencent augment data: %w", err)
	}
	var rows []any
	switch value := raw.(type) {
	case []any:
		rows = value
	case map[string]any:
		if data, ok := value["data"].([]any); ok {
			rows = data
		} else if list, ok := value["list"].([]any); ok {
			rows = list
		}
	}
	if rows == nil {
		return nil, errors.New("Tencent augment data does not contain a data/list array")
	}
	result := make(map[string]HexAsset)
	for _, value := range rows {
		row, ok := value.(map[string]any)
		if !ok {
			continue
		}
		id := firstString(row, "augmentID", "id")
		name := firstString(row, "name_cn", "name")
		if !safeAssetID(id) || name == "" {
			continue
		}
		icon := firstString(row, "small_Icon", "icon")
		if strings.HasPrefix(icon, "//") {
			icon = "https:" + icon
		}
		if icon != "" {
			parsed, err := url.Parse(icon)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				icon = ""
			}
		}
		result[id] = HexAsset{ID: id, Name: name, IconURL: icon, Level: firstString(row, "level"), Source: "tencent"}
	}
	if len(result) == 0 {
		return nil, errors.New("Tencent augment data contains no valid augment records")
	}
	return result, nil
}

func NormalizeCommunityDragonAssets(payload []byte) (map[string]HexAsset, error) {
	var rows []map[string]any
	if err := json.Unmarshal(payload, &rows); err != nil {
		return nil, fmt.Errorf("decode CommunityDragon augment data: %w", err)
	}
	result := make(map[string]HexAsset)
	for _, row := range rows {
		id := firstString(row, "id")
		name := firstString(row, "nameTRA")
		nameID := firstString(row, "augmentNameId")
		iconPath := firstString(row, "augmentSmallIconPath")
		if !safeAssetID(id) || name == "" || !(strings.HasPrefix(nameID, "ARAM_") || strings.Contains(strings.ToLower(iconPath), "kiwi")) {
			continue
		}
		level := firstString(row, "rarity")
		if level != "kSilver" && level != "kGold" && level != "kPrismatic" {
			level = ""
		}
		result[id] = HexAsset{ID: id, Name: name, IconURL: communityDragonAssetURL(iconPath), Level: level, Source: "cdragon"}
	}
	if len(result) == 0 {
		return nil, errors.New("CommunityDragon contains no valid ARAM augment records")
	}
	return result, nil
}

func MergeAugmentAssets(tencent, cdragon map[string]HexAsset) map[string]HexAsset {
	merged := make(map[string]HexAsset, len(tencent)+len(cdragon))
	for id, asset := range tencent {
		asset.Source = "tencent"
		merged[id] = asset
	}
	for id, supplement := range cdragon {
		current, exists := merged[id]
		if !exists {
			merged[id] = supplement
			continue
		}
		if current.IconURL == "" && supplement.IconURL != "" {
			// Tencent remains authoritative when it provides an icon; CommunityDragon
			// fills only the missing icon URL for an otherwise valid Tencent record.
			current.IconURL = supplement.IconURL
		}
		if current.Level != "kSilver" && current.Level != "kGold" && current.Level != "kPrismatic" &&
			(supplement.Level == "kSilver" || supplement.Level == "kGold" || supplement.Level == "kPrismatic") {
			current.Level = supplement.Level
		}
		merged[id] = current
	}
	return merged
}

func communityDragonAssetURL(assetPath string) string {
	const prefix = "/lol-game-data/assets/"
	path := strings.TrimSpace(assetPath)
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	relative := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	if relative == "" {
		return ""
	}
	for _, part := range strings.Split(relative, "/") {
		if part == "." || part == ".." {
			return ""
		}
	}
	parts := strings.Split(strings.ToLower(relative), "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return "https://raw.communitydragon.org/latest/plugins/rcp-be-lol-game-data/global/default/" + strings.Join(parts, "/")
}

func safeAssetID(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') &&
			!(char >= '0' && char <= '9') && char != '-' && char != '_' {
			return false
		}
	}
	return true
}

func firstString(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := row[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		if value, ok := row[key].(float64); ok {
			return fmt.Sprintf("%.0f", value)
		}
	}
	return ""
}

func (m *AssetManager) SetCardStore(store *HexCardStore) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cardStore = store
	m.mu.Unlock()
}

func (m *AssetManager) Snapshot() []AugmentCandidate {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]AugmentCandidate, 0, len(m.index))
	for _, asset := range m.index {
		result = append(result, AugmentCandidate{ID: asset.ID, Name: asset.Name, Level: asset.Level})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func (m *AssetManager) Asset(id string) (HexAsset, bool) {
	if m == nil {
		return HexAsset{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	asset, ok := m.index[id]
	return asset, ok
}

func (m *AssetManager) ResetIndex() error {
	if m == nil {
		return errors.New("LOL Hex asset manager unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.Remove(m.indexPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove cached LOL Hex asset index: %w", err)
	}
	m.index = make(map[string]HexAsset)
	return nil
}

func (m *AssetManager) Update(ctx context.Context, force bool) error {
	if m == nil || ctx == nil {
		return errors.New("LOL Hex asset update context is unavailable")
	}
	tencentPayload, tencentFetchErr := m.fetch(ctx, tencentAugmentsURL)
	var tencent map[string]HexAsset
	if tencentFetchErr == nil {
		tencent, tencentFetchErr = NormalizeTencentAssets(tencentPayload)
	}
	cdragonPayload, cdragonFetchErr := m.fetch(ctx, cdragonAugmentsURL)
	var cdragon map[string]HexAsset
	if cdragonFetchErr == nil {
		cdragon, cdragonFetchErr = NormalizeCommunityDragonAssets(cdragonPayload)
	}
	if tencentFetchErr != nil && cdragonFetchErr != nil {
		return fmt.Errorf("Tencent and CommunityDragon augment sources both failed: %w", errors.Join(tencentFetchErr, cdragonFetchErr))
	}
	var merged map[string]HexAsset
	switch {
	case tencentFetchErr == nil && cdragonFetchErr == nil:
		merged = MergeAugmentAssets(tencent, cdragon)
	case tencentFetchErr == nil:
		merged = tencent
		m.logger.Printf("[LOL Hex] CommunityDragon 补充源暂不可用，仅使用腾讯数据：%v", cdragonFetchErr)
	default:
		merged = cdragon
		m.logger.Printf("[LOL Hex] 腾讯数据源暂不可用，使用 CommunityDragon 有效数据：%v", tencentFetchErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeHexJSON(m.indexPath, merged); err != nil {
		return fmt.Errorf("persist LOL Hex asset index: %w", err)
	}
	m.mu.Lock()
	m.index = merged
	store := m.cardStore
	m.mu.Unlock()
	if store != nil {
		if _, err := store.UpdateLevels(merged); err != nil {
			return fmt.Errorf("synchronize saved card rarity levels: %w", err)
		}
	}
	if err := m.updateIcons(ctx, merged); err != nil {
		m.logger.Printf("[LOL Hex] 图标缓存更新未全部完成：%v", err)
	}
	return nil
}

func (m *AssetManager) fetch(ctx context.Context, target string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 My-LiveHub")
	response, err := m.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return io.ReadAll(io.LimitReader(response.Body, 32<<20))
}

func (m *AssetManager) updateIcons(ctx context.Context, assets map[string]HexAsset) error {
	sources := make(map[string]string)
	if data, err := os.ReadFile(m.sourcePath); err == nil {
		_ = json.Unmarshal(data, &sources)
	}
	var failures []error
	for id, asset := range assets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if asset.IconURL == "" {
			continue
		}
		destination := filepath.Join(m.iconDir, id+".png")
		if sources[id] == asset.IconURL {
			if cached, err := os.ReadFile(destination); err == nil {
				if _, _, decodeErr := image.Decode(bytes.NewReader(cached)); decodeErr == nil {
					continue
				}
				_ = os.Remove(destination)
			}
		}
		if err := m.downloadIcon(ctx, asset.IconURL, destination); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
			continue
		}
		sources[id] = asset.IconURL
	}
	if err := writeHexJSON(m.sourcePath, sources); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (m *AssetManager) downloadIcon(ctx context.Context, target, destination string) error {
	for attempt := 0; attempt < 3; attempt++ {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}
		request.Header.Set("User-Agent", "Mozilla/5.0 My-LiveHub")
		response, requestErr := m.client.Do(request)
		if requestErr != nil {
			if attempt < 2 && isTemporaryNetworkError(requestErr) {
				if err := waitContext(ctx, time.Duration(attempt+1)*time.Second); err != nil {
					return err
				}
				continue
			}
			return requestErr
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 16<<20))
		_ = response.Body.Close()
		if readErr != nil {
			if attempt < 2 && isTemporaryNetworkError(readErr) {
				if err := waitContext(ctx, time.Duration(attempt+1)*time.Second); err != nil {
					return err
				}
				continue
			}
			return readErr
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			statusErr := fmt.Errorf("HTTP %d", response.StatusCode)
			if attempt < 2 && (response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500) {
				if err := waitContext(ctx, time.Duration(attempt+1)*time.Second); err != nil {
					return err
				}
				continue
			}
			return statusErr
		}
		if err := writeHexIconPNG(destination, body); err != nil {
			return err
		}
		return nil
	}
	return errors.New("icon download retries exhausted")
}

func isTemporaryNetworkError(err error) bool {
	var networkErr net.Error
	return errors.As(err, &networkErr) || errors.Is(err, io.ErrUnexpectedEOF)
}

func waitContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func writeHexJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeHexBytesAtomic(path, data)
}

func writeHexIconPNG(path string, data []byte) error {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("inspect downloaded icon: %w", err)
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 || int64(config.Width)*int64(config.Height) > 16_000_000 {
		return fmt.Errorf("downloaded icon dimensions are unsafe: %dx%d", config.Width, config.Height)
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("decode downloaded icon: %w", err)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, decoded); err != nil {
		return fmt.Errorf("encode icon PNG: %w", err)
	}
	return writeHexBytesAtomic(path, encoded.Bytes())
}

func writeHexBytesAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".asset-*.tmp")
	if err != nil {
		return err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
