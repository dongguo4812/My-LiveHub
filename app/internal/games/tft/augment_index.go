package tft

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const tftAugmentVersionURL = "https://explore.communitydragon.org/tft/latest/cdragon/export.json"
const tftAugmentSourceTemplate = "https://raw.communitydragon.org/%s/cdragon/tft/zh_cn.json"

type TFTAugmentRecord struct {
	APIName     string   `json:"api_name"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Level       string   `json:"level,omitempty"`
}

type TFTAugmentIndex struct {
	Version           int                 `json:"version"`
	SetNumber         int                 `json:"set_number"`
	SetNames          []string            `json:"set_names,omitempty"`
	GameVersion       string              `json:"game_version,omitempty"`
	Source            string              `json:"source"`
	UpdatedAt         time.Time           `json:"updated_at"`
	AugmentCount      int                 `json:"augment_count"`
	MissingAssetCount int                 `json:"missing_asset_count"`
	Augments          []TFTAugmentRecord  `json:"augments"`
}

type TFTAugmentIndexResult struct {
	SetNumber      int       `json:"set_number"`
	SetNames       []string  `json:"set_names,omitempty"`
	AugmentCount   int       `json:"augment_count"`
	DownloadedIcons int      `json:"downloaded_icons"`
	MissingIcons   int       `json:"missing_icons"`
	UpdatedAt      time.Time `json:"updated_at"`
}

var tftAugmentUpdateMu sync.Mutex

// newTFTAugmentHTTPClient prefers IPv4 for CommunityDragon. Some Windows networks
// advertise IPv6 routes that reset long-lived Cloudflare connections; retries are
// handled by UpdateAugmentIndex without changing the source or index format.
type tftAugmentExportMetadata struct { Meta struct { Pin string `json:"pin"` } `json:"meta"` }

func resolveTFTAugmentSource(ctx context.Context, client *http.Client) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tftAugmentVersionURL, nil)
	if err != nil { return "", "", err }
	req.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
	resp, err := client.Do(req)
	if err != nil { return "", "", fmt.Errorf("读取 CommunityDragon TFT live 版本失败: %w", err) }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK { return "", "", fmt.Errorf("读取 CommunityDragon TFT live 版本失败: HTTP %d", resp.StatusCode) }
	var metadata tftAugmentExportMetadata
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&metadata); err != nil { return "", "", fmt.Errorf("解析 CommunityDragon TFT live 版本失败: %w", err) }
	pin := strings.TrimSpace(metadata.Meta.Pin)
	index := strings.Index(pin, "-rls-")
	if index < 0 { return "", "", fmt.Errorf("CommunityDragon TFT live pin 格式无法识别: %q", pin) }
	version := pin[index+len("-rls-"):]
	if end := strings.IndexByte(version, '-'); end >= 0 { version = version[:end] }
	parts := strings.Split(version, ".")
	if len(parts) < 2 { return "", "", fmt.Errorf("CommunityDragon TFT live 版本无效: %q", version) }
	patch := parts[0] + "." + parts[1]
	return fmt.Sprintf(tftAugmentSourceTemplate, patch), version, nil
}

func tftSetNumberFromVersion(version string) (int, error) {
	parts := strings.Split(strings.TrimSpace(version), ".")
	if len(parts) < 2 { return 0, fmt.Errorf("TFT 游戏版本格式无效: %q", version) }
	setNumber, err := strconv.Atoi(parts[0])
	if err != nil || setNumber <= 0 { return 0, fmt.Errorf("无法从 TFT 游戏版本识别 Set 编号: %q", version) }
	return setNumber, nil
}

func newTFTAugmentHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		return dialer.DialContext(ctx, "tcp4", address)
	}
	return &http.Client{Transport: transport, Timeout: 35 * time.Second}
}



// normalizeTFTAugmentLevel converts explicit tier metadata to the quality identifiers
// used by LOL Hex. Unknown values stay unstyled rather than guessing.
func normalizeTFTAugmentLevel(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		text = strings.TrimSpace(string(raw))
	}
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "ksilver", "silver", "common", "1":
		return "kSilver"
	case "kgold", "gold", "rare", "2":
		return "kGold"
	case "kprismatic", "prismatic", "prism", "3":
		return "kPrismatic"
	default:
		return ""
	}
}

// inferTFTAugmentLevel uses the tier marker embedded in the localized augment
// name or CommunityDragon icon asset when the JSON has no explicit tier field.
// TFT's I/II/III augment variants correspond to Silver/Gold/Prismatic.
func inferTFTAugmentLevel(apiName, name, icon string) string {
	values := []string{apiName, name, filepath.Base(strings.TrimSpace(icon))}
	for _, value := range values {
		lower := strings.ToLower(strings.TrimSpace(value))
		switch {
		case strings.Contains(lower, "prismatic"):
			return "kPrismatic"
		case strings.Contains(lower, "silver"):
			return "kSilver"
		case strings.Contains(lower, "gold"):
			return "kGold"
		}
		for _, suffix := range []struct {
			marker string
			level  string
		}{
			{"iii", "kPrismatic"}, {"_3", "kPrismatic"}, {"-3", "kPrismatic"},
			{"ii", "kGold"}, {"_2", "kGold"}, {"-2", "kGold"},
			{"_i", "kSilver"}, {"-i", "kSilver"}, {"_1", "kSilver"}, {"-1", "kSilver"},
		} {
			if strings.HasSuffix(strings.TrimSuffix(lower, filepath.Ext(lower)), suffix.marker) {
				return suffix.level
			}
		}
	}
	return ""
}

func (s *TFTService) augmentDataDir() string {
	return filepath.Join(s.rootDir, "data", "augments")
}

func (s *TFTService) augmentCacheDir() string {
	return filepath.Join(s.rootDir, "cache", "augments")
}

func (s *TFTService) augmentSetIndexPath(setNumber int) string {
	return filepath.Join(s.augmentDataDir(), "sets", fmt.Sprintf("set%d", setNumber), "index.json")
}

// GetAugmentIndex returns the newest available Set index for the management summary.
// All Set indexes remain independently stored under data/augments/sets/setN/.
func (s *TFTService) GetAugmentIndex() (TFTAugmentIndex, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return TFTAugmentIndex{}, errors.New("TFT 数据目录不可用")
	}
	setsDir := filepath.Join(s.augmentDataDir(), "sets")
	entries, err := os.ReadDir(setsDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return TFTAugmentIndex{}, err
	}
	var newest TFTAugmentIndex
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "set") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(setsDir, entry.Name(), "index.json"))
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return TFTAugmentIndex{}, readErr
		}
		var index TFTAugmentIndex
		if err := json.Unmarshal(raw, &index); err != nil {
			return TFTAugmentIndex{}, fmt.Errorf("解析 Set 索引 %s 失败: %w", entry.Name(), err)
		}
		if index.SetNumber > newest.SetNumber {
			newest = index
		}
	}
	if newest.SetNumber > 0 {
		return newest, nil
	}

	// Read the previous single-index location for compatibility until the next successful update.
	raw, err := os.ReadFile(filepath.Join(s.augmentDataDir(), "index.json"))
	if errors.Is(err, os.ErrNotExist) {
		return TFTAugmentIndex{Augments: []TFTAugmentRecord{}}, nil
	}
	if err != nil {
		return TFTAugmentIndex{}, err
	}
	var legacy TFTAugmentIndex
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return TFTAugmentIndex{}, fmt.Errorf("解析旧版海克斯索引失败: %w", err)
	}
	return legacy, nil
}

// UpdateAugmentIndex refreshes every Set present in the CommunityDragon snapshot.
// A patch update replaces only the matching Set index; Sets absent from this snapshot are retained.
func (s *TFTService) UpdateAugmentIndex() (TFTAugmentIndexResult, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return TFTAugmentIndexResult{}, errors.New("TFT 数据目录不可用")
	}
	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	client := newTFTAugmentHTTPClient()
	log.Printf("[TFT] 海克斯索引更新开始：解析 CommunityDragon TFT live 版本")
	sourceURL, liveVersion, resolveErr := resolveTFTAugmentSource(ctx, client)
	if resolveErr != nil { log.Printf("[TFT] 海克斯索引版本解析失败：%v", resolveErr); return TFTAugmentIndexResult{}, resolveErr }
	targetSet, setErr := tftSetNumberFromVersion(liveVersion)
	if setErr != nil { log.Printf("[TFT] TFT Set 识别失败：%v", setErr); return TFTAugmentIndexResult{}, setErr }
	log.Printf("[TFT] TFT live 版本=%s，目标 Set=%d，数据源=%s", liveVersion, targetSet, sourceURL)
	var raw []byte
	var fetchErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return TFTAugmentIndexResult{}, fmt.Errorf("获取 CommunityDragon 海克斯数据超时: %w", ctx.Err())
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
		if requestErr != nil {
			return TFTAugmentIndexResult{}, requestErr
		}
		req.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
		resp, requestErr := client.Do(req)
		if requestErr != nil {
			fetchErr = requestErr
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		_ = resp.Body.Close()
		if readErr == nil && resp.StatusCode == http.StatusOK {
			raw = body
			fetchErr = nil
			break
		}
		if readErr != nil {
			fetchErr = readErr
		} else {
			fetchErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			break
		}
	}
	if fetchErr != nil {
		log.Printf("[TFT] 获取海克斯数据失败：source=%s error=%v", sourceURL, fetchErr)
		return TFTAugmentIndexResult{}, fmt.Errorf("获取 CommunityDragon TFT 海克斯数据失败（已尝试 IPv4 连接并重试 3 次）: %w", fetchErr)
	}
	log.Printf("[TFT] 海克斯数据下载完成：bytes=%d source=%s", len(raw), sourceURL)

	var payload struct {
		Version string `json:"version"`
		SetData []struct {
			Number   int      `json:"number"`
			Name     string   `json:"name"`
			Augments []string `json:"augments"`
		} `json:"setData"`
		Items []struct {
			APIName     string          `json:"apiName"`
			Name        string          `json:"name"`
			Description string          `json:"desc"`
			Icon        string          `json:"icon"`
			Aliases     []string        `json:"aliases"`
			Rarity      json.RawMessage `json:"rarity"`
			Tier        json.RawMessage `json:"tier"`
			Level       json.RawMessage `json:"level"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return TFTAugmentIndexResult{}, fmt.Errorf("解析 CommunityDragon 数据失败: %w", err)
	}
	if len(payload.SetData) == 0 || len(payload.Items) == 0 {
		err := errors.New("CommunityDragon TFT 数据缺少赛季或物品索引，未覆盖现有数据")
		log.Printf("[TFT] %v", err)
		return TFTAugmentIndexResult{}, err
	}
	payloadSet, versionErr := tftSetNumberFromVersion(payload.Version)
	if versionErr != nil || payloadSet != targetSet {
		err := fmt.Errorf("TFT 数据版本与 live 客户端不匹配：live=%s payload=%s，拒绝使用旧索引", liveVersion, payload.Version)
		log.Printf("[TFT] %v", err)
		return TFTAugmentIndexResult{}, err
	}

	type setInfo struct {
		ids   map[string]bool
		names map[string]bool
	}
	sets := make(map[int]*setInfo)
	maxSet := 0
	for _, set := range payload.SetData {
		if set.Number <= 0 {
			continue
		}
		if set.Number > maxSet {
			maxSet = set.Number
		}
		info := sets[set.Number]
		if info == nil {
			info = &setInfo{ids: make(map[string]bool), names: make(map[string]bool)}
			sets[set.Number] = info
		}
		for _, id := range set.Augments {
			if id = strings.TrimSpace(id); id != "" {
				info.ids[id] = true
			}
		}
		if name := strings.TrimSpace(set.Name); name != "" {
			info.names[name] = true
		}
	}
	if maxSet == 0 {
		err := errors.New("CommunityDragon TFT 数据没有有效 Set 编号，未覆盖现有数据")
		log.Printf("[TFT] %v", err)
		return TFTAugmentIndexResult{}, err
	}
	if sets[targetSet] == nil || len(sets[targetSet].ids) == 0 {
		err := fmt.Errorf("CommunityDragon TFT %s 数据中找不到当前 Set %d（返回 %d 个 Set），拒绝回退到旧 Set", liveVersion, targetSet, len(sets))
		log.Printf("[TFT] %v", err)
		return TFTAugmentIndexResult{}, err
	}
	log.Printf("[TFT] 数据版本=%s，Set 总数=%d，物品总数=%d，当前 Set=%d 条目=%d", payload.Version, len(sets), len(payload.Items), targetSet, len(sets[targetSet].ids))

	type itemInfo struct {
		name, description, icon, level string
		aliases                        []string
	}
	items := make(map[string]itemInfo, len(payload.Items))
	for _, item := range payload.Items {
		if item.APIName == "" {
			continue
		}
		level := normalizeTFTAugmentLevel(item.Tier)
		if level == "" {
			level = normalizeTFTAugmentLevel(item.Level)
		}
		if level == "" {
			level = normalizeTFTAugmentLevel(item.Rarity)
		}
		if level == "" {
			level = inferTFTAugmentLevel(item.APIName, item.Name, item.Icon)
		}
		items[item.APIName] = itemInfo{item.Name, item.Description, item.Icon, level, item.Aliases}
	}

	setNumbers := make([]int, 0, len(sets))
	for number := range sets {
		setNumbers = append(setNumbers, number)
	}
	sort.Ints(setNumbers)

	var latestResult TFTAugmentIndexResult
	for _, setNumber := range setNumbers {
		info := sets[setNumber]
		if len(info.ids) == 0 {
			continue
		}
		ids := make([]string, 0, len(info.ids))
		for id := range info.ids {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		index := TFTAugmentIndex{
			Version: 1, SetNumber: setNumber, GameVersion: payload.Version,
			Source: sourceURL, UpdatedAt: time.Now().UTC(),
			Augments: make([]TFTAugmentRecord, 0, len(ids)),
		}
		for name := range info.names {
			index.SetNames = append(index.SetNames, name)
		}
		sort.Strings(index.SetNames)

		cacheDir := filepath.Join(s.augmentCacheDir(), "sets", fmt.Sprintf("set%d", setNumber))
		if err := os.MkdirAll(cacheDir, 0700); err != nil {
			return TFTAugmentIndexResult{}, err
		}
		downloaded, missing := 0, 0
		valid := true
		for _, id := range ids {
			item, ok := items[id]
			if !ok || strings.TrimSpace(item.name) == "" {
				valid = false
				break
			}
			record := TFTAugmentRecord{
				APIName: id, Name: strings.TrimSpace(item.name),
				Description: strings.TrimSpace(item.description),
				Aliases: uniqueTFTStrings(append(append([]string(nil), item.aliases...), item.name)),
				Level: item.level,
			}
			if strings.TrimSpace(item.icon) != "" {
				for _, iconURL := range tftAugmentIconURLs(item.icon, strings.Join(strings.Split(liveVersion, ".")[:2], ".")) {
					iconReq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
					if reqErr != nil {
						continue
					}
					iconReq.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
					iconResp, fetchErr := client.Do(iconReq)
					if fetchErr != nil {
						continue
					}
					data, readErr := io.ReadAll(io.LimitReader(iconResp.Body, 8<<20))
					_ = iconResp.Body.Close()
					if readErr != nil || iconResp.StatusCode != http.StatusOK || len(data) < 8 || string(data[:8]) != string([]byte{137, 80, 78, 71, 13, 10, 26, 10}) {
						continue
					}
					sum := sha256.Sum256([]byte(id))
					fileName := hex.EncodeToString(sum[:8]) + ".png"
					if writeErr := os.WriteFile(filepath.Join(cacheDir, fileName), data, 0600); writeErr != nil {
						continue
					}
					record.Icon = filepath.ToSlash(filepath.Join("augments", "sets", fmt.Sprintf("set%d", setNumber), fileName))
					downloaded++
					break
				}
			}
			if record.Icon == "" {
				missing++
			}
			index.Augments = append(index.Augments, record)
		}
		if !valid || len(index.Augments) != len(ids) {
			// A partial historical Set in the upstream snapshot must never replace a good local index.
			if setNumber == targetSet {
				err := fmt.Errorf("当前 Set %d 的海克斯数据不完整，未覆盖已有索引", setNumber)
				log.Printf("[TFT] %v", err)
				return TFTAugmentIndexResult{}, err
			}
			continue
		}
		index.AugmentCount = len(index.Augments)
		index.MissingAssetCount = missing
		if index.AugmentCount == 0 {
			continue
		}
		if setNumber == targetSet && downloaded == 0 && missing > 0 {
			err := fmt.Errorf("当前 Set %d 的海克斯图标全部下载失败（%d 条），拒绝覆盖索引", setNumber, missing)
			log.Printf("[TFT] %v", err)
			return TFTAugmentIndexResult{}, err
		}
		if err := writeTFTAugmentIndex(s.augmentSetIndexPath(setNumber), index); err != nil {
			return TFTAugmentIndexResult{}, fmt.Errorf("保存 Set %d 海克斯索引失败: %w", setNumber, err)
		}
		if setNumber == targetSet {
			latestResult = TFTAugmentIndexResult{
				SetNumber: setNumber, SetNames: index.SetNames, AugmentCount: index.AugmentCount,
				DownloadedIcons: downloaded, MissingIcons: missing, UpdatedAt: index.UpdatedAt,
			}
		}
	}
	if latestResult.SetNumber == 0 {
		err := fmt.Errorf("当前 TFT Set %d 没有完整的海克斯索引，未覆盖现有数据", targetSet)
		log.Printf("[TFT] %v", err)
		return TFTAugmentIndexResult{}, err
	}
	log.Printf("[TFT] 海克斯索引更新完成：Set=%d version=%s augments=%d icons_ok=%d icons_missing=%d", latestResult.SetNumber, liveVersion, latestResult.AugmentCount, latestResult.DownloadedIcons, latestResult.MissingIcons)
	return latestResult, nil
}

func writeTFTAugmentIndex(path string, index TFTAugmentIndex) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err = tmp.Write(encoded); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, path)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ResetAugmentIndex clears all TFT Set indexes, cards, screenshots and augment icon caches.
func (s *TFTService) ResetAugmentIndex() error {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return errors.New("TFT 数据目录不可用")
	}
	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()
	for _, path := range []string{
		filepath.Join(s.augmentDataDir(), "index.json"),
		filepath.Join(s.augmentDataDir(), "sets"),
		filepath.Join(s.augmentDataDir(), "cards"),
		filepath.Join(s.augmentDataDir(), "screenshots"),
		s.augmentCacheDir(),
	} {
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("清理海克斯资源 %q 失败: %w", path, err)
		}
	}
	return nil
}

func uniqueTFTStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func tftAugmentIconURLs(icon, version string) []string {
	path := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(icon), "\\", "/"))
	const marker = "/lol-game-data/assets/"
	if index := strings.Index(path, marker); index >= 0 {
		relative := strings.TrimPrefix(path[index+len(marker):], "/")
		relative = strings.TrimSuffix(relative, ".tex")
		return []string{"https://raw.communitydragon.org/" + version + "/plugins/rcp-be-lol-game-data/global/default/" + relative + ".png"}
	}
	path = strings.TrimLeft(path, "/")
	path = strings.TrimPrefix(path, "game/")
	if !strings.HasPrefix(path, "assets/") {
		path = "assets/" + path
	}
	path = strings.TrimSuffix(path, ".tex")
	return []string{"https://raw.communitydragon.org/" + version + "/game/" + path + ".png"}
}