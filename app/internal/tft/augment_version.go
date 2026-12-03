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
	"sort"
	"strconv"
	"strings"
	"time"
)

const tftMetaTFTLookupBaseURL = "https://data.metatft.com"
const tftMetaTFTIconBaseURL = "https://cdn.metatft.com"

type tftAugmentVersionRecord struct {
	ClientVersion string    `json:"client_version"`
	SetNumber     int       `json:"set_number"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type tftMetaTFTLookupPayload struct {
	Metadata struct {
		Set      string `json:"set"`
		SetName  string `json:"setName"`
		CoreHash string `json:"coreHash"`
	} `json:"_metadata"`
	Augments []struct {
		APIName     string          `json:"apiName"`
		Name        string          `json:"name"`
		Description string          `json:"desc"`
		Rarity      json.RawMessage `json:"rarity"`
		Type         string          `json:"type"`
		Icon         string          `json:"icon"`
		Rounds       []string        `json:"rounds"`
		RoundVariants []string      `json:"roundVariants"`
	} `json:"augments"`
}

func (s *TFTService) augmentClientVersionPath() string {
	return filepath.Join(s.augmentDataDir(), "client_version.json")
}

// UpdateAugmentIndex updates only the Set identified by the connected TFT client version.
func (s *TFTService) UpdateAugmentIndex() (TFTAugmentIndexResult, error) {
	if s == nil || s.lcuService == nil {
		return TFTAugmentIndexResult{}, errors.New("共享 LCU 服务不可用")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	version, err := s.currentTFTClientVersion(ctx)
	if err != nil {
		return TFTAugmentIndexResult{}, err
	}
	return s.updateAugmentIndexForVersion(ctx, version)
}

func (s *TFTService) currentTFTClientVersion(ctx context.Context) (string, error) {
	if s == nil || s.lcuService == nil {
		return "", errors.New("共享 LCU 服务不可用")
	}
	result, err := s.lcuService.Get(ctx, "/lol-patch/v1/teamfighttactics-game-version")
	if err != nil {
		return "", fmt.Errorf("读取 TFT 客户端版本失败: %w", err)
	}
	var raw string
	if err := json.Unmarshal(result.Body, &raw); err != nil {
		raw = strings.Trim(strings.TrimSpace(string(result.Body)), "\"")
	}
	version, err := normalizeTFTClientVersion(raw)
	if err != nil {
		return "", fmt.Errorf("TFT 客户端返回了无效版本: %w", err)
	}
	return version, nil
}

func normalizeTFTClientVersion(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("版本格式为空")
	}
	if strings.HasPrefix(raw, "rls-") {
		parts := strings.Split(raw, ".")
		if len(parts) < 5 {
			return "", fmt.Errorf("TFT 版本格式无效: %q", raw)
		}
		numericParts := []string{strings.TrimPrefix(parts[0], "rls-"), parts[1], parts[2], parts[3]}
		for _, part := range numericParts {
			number, err := strconv.Atoi(part)
			if err != nil || number < 0 {
				return "", fmt.Errorf("TFT 版本格式无效: %q", raw)
			}
		}
		setPart := strings.TrimPrefix(parts[4], "Set")
		setNumber, err := strconv.Atoi(setPart)
		if !strings.HasPrefix(parts[4], "Set") || err != nil || setNumber <= 0 {
			return "", fmt.Errorf("TFT 版本缺少有效 Set 编号: %q", raw)
		}
		// Keep the complete LCU value, including build, Set, region and channel.
		return raw, nil
	}

	// Retain compatibility with semantic versions used by direct/manual update callers.
	parts := strings.Split(raw, ".")
	if len(parts) < 3 {
		return "", fmt.Errorf("版本格式无效: %q", raw)
	}
	for i := 0; i < 3; i++ {
		number, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || number < 0 {
			return "", fmt.Errorf("版本格式无效: %q", raw)
		}
		parts[i] = strconv.Itoa(number)
	}
	return strings.Join(parts[:3], "."), nil
}

func (s *TFTService) readSuccessfulAugmentVersion() (tftAugmentVersionRecord, error) {
	var record tftAugmentVersionRecord
	raw, err := os.ReadFile(s.augmentClientVersionPath())
	if errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return record, fmt.Errorf("解析已记录的 TFT 客户端版本失败: %w", err)
	}
	return record, nil
}

func (s *TFTService) writeSuccessfulAugmentVersion(record tftAugmentVersionRecord) error {
	path := s.augmentClientVersionPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "client-version-*.tmp")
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

func (s *TFTService) watchTFTAugmentVersion(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	version, err := s.currentTFTClientVersion(ctx)
	if err != nil {
		s.logf("[TFT] 启动时检查海克斯版本失败：%v", err)
		return
	}
	record, err := s.readSuccessfulAugmentVersion()
	if err != nil {
		s.logf("[TFT] 读取海克斯版本记录失败：%v", err)
		return
	}
	if record.ClientVersion == version && record.SetNumber > 0 {
		if _, statErr := os.Stat(s.augmentSetIndexPath(record.SetNumber)); statErr == nil {
			s.logf("[TFT] 当前客户端版本海克斯索引已是最新：version=%s set=%d", version, record.SetNumber)
			return
		}
	}

	s.logf("[TFT] TFT 模块启动时检测到需要更新海克斯：previous=%s current=%s", record.ClientVersion, version)
	updateCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	result, updateErr := s.updateAugmentIndexForVersion(updateCtx, version)
	if updateErr != nil {
		s.logf("[TFT] 启动时自动更新海克斯失败：version=%s error=%v", version, updateErr)
		return
	}
	s.logf("[TFT] 启动时自动更新海克斯成功：client_version=%s set=%d augments=%d icons_downloaded=%d", version, result.SetNumber, result.AugmentCount, result.DownloadedIcons)
}

func (s *TFTService) updateAugmentIndexForVersion(ctx context.Context, rawVersion string) (TFTAugmentIndexResult, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return TFTAugmentIndexResult{}, errors.New("TFT 数据目录不可用")
	}
	if ctx == nil {
		return TFTAugmentIndexResult{}, errors.New("TFT 海克斯更新上下文不可用")
	}
	clientVersion, err := normalizeTFTClientVersion(rawVersion)
	if err != nil {
		return TFTAugmentIndexResult{}, err
	}
	client := newTFTAugmentHTTPClient()
	setNumber, err := tftSetNumberFromVersion(clientVersion)
	if err != nil {
		return TFTAugmentIndexResult{}, err
	}

	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()

	cacheRoot := filepath.Join(s.rootDir, "cache")
	cacheDir := filepath.Join(s.augmentCacheDir(), "sets", fmt.Sprintf("set%d", setNumber))
	index, downloaded, _, err := downloadTFTMetaTFTAugments(
		ctx, client, tftMetaTFTLookupBaseURL, tftMetaTFTIconBaseURL, clientVersion,
		setNumber, cacheRoot, cacheDir, s.augmentSetIndexPath(setNumber),
	)
	if err != nil {
		s.logf("[TFT] 当前赛季 Set %d 海克斯更新未完成：client_version=%s error=%v", setNumber, clientVersion, err)
		return TFTAugmentIndexResult{}, err
	}

	record := tftAugmentVersionRecord{ClientVersion: clientVersion, SetNumber: setNumber, UpdatedAt: time.Now().UTC()}
	if err := s.writeSuccessfulAugmentVersion(record); err != nil {
		return TFTAugmentIndexResult{}, fmt.Errorf("海克斯索引已更新，但保存客户端版本记录失败: %w", err)
	}
	return TFTAugmentIndexResult{
		SetNumber: setNumber, SetNames: index.SetNames, AugmentCount: index.AugmentCount,
		DownloadedIcons: downloaded, MissingIcons: 0, UpdatedAt: index.UpdatedAt,
	}, nil
}

// downloadTFTMetaTFTAugments consumes the localized MetaTFT Lookup schema.
// The Set number, rather than the TFT patch number, selects the Lookup file.
func downloadTFTMetaTFTAugments(
	ctx context.Context,
	client *http.Client,
	lookupBaseURL, iconBaseURL, clientVersion string,
	setNumber int,
	cacheRoot, cacheDir, indexPath string,
) (TFTAugmentIndex, int, int, error) {
	dataURL := fmt.Sprintf("%s/lookups/TFTSet%d_latest_zh_cn.json", strings.TrimRight(lookupBaseURL, "/"), setNumber)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, dataURL, nil)
	if err != nil {
		return TFTAugmentIndex{}, 0, 0, err
	}
	request.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
	response, err := client.Do(request)
	if err != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("请求 MetaTFT 中文 Lookup 失败: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	status := response.StatusCode
	_ = response.Body.Close()
	if readErr != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("读取 MetaTFT 中文 Lookup 失败: %w", readErr)
	}
	if status != http.StatusOK {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("MetaTFT Lookup 请求失败：URL=%s HTTP=%d", dataURL, status)
	}

	var payload tftMetaTFTLookupPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("解析 MetaTFT Lookup JSON 失败: %w", err)
	}
	wantSet := fmt.Sprintf("TFTSet%d", setNumber)
	if payload.Metadata.Set != wantSet {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("MetaTFT Set 不匹配：请求=%s 响应=%q", wantSet, payload.Metadata.Set)
	}
	if len(payload.Augments) == 0 {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("MetaTFT %s Lookup 中没有海克斯数据", wantSet)
	}
	setName := strings.TrimSpace(payload.Metadata.SetName)
	if setName == "" {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("MetaTFT %s Lookup 缺少 _metadata.setName", wantSet)
	}
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return TFTAugmentIndex{}, 0, 0, err
	}

	items := make(map[string]struct {
		apiName, name, description, level, sourceIcon, augmentType string
	}, len(payload.Augments))
	ids := make([]string, 0, len(payload.Augments))
	for _, augment := range payload.Augments {
		apiName := strings.TrimSpace(augment.APIName)
		name := strings.TrimSpace(augment.Name)
		icon := strings.TrimSpace(augment.Icon)
		augmentType := strings.TrimSpace(augment.Type)
		level := normalizeTFTAugmentLevel(augment.Rarity)
		if apiName == "" || name == "" || icon == "" || augmentType == "" || level == "" {
			return TFTAugmentIndex{}, 0, 0, fmt.Errorf("MetaTFT Lookup 存在字段不完整或未知 rarity 的海克斯条目：apiName=%q name=%q icon=%q type=%q rarity=%s", apiName, name, icon, augmentType, strings.TrimSpace(string(augment.Rarity)))
		}
		// The localized Chinese name is the OCR matching key. Keep the first
		// occurrence and skip later records with the same name; API names and
		// icon assets are allowed to repeat independently.
		if _, exists := items[name]; exists {
			continue
		}
		items[name] = struct {
			apiName, name, description, level, sourceIcon, augmentType string
		}{apiName, name, strings.TrimSpace(augment.Description), level, icon, augmentType}
		ids = append(ids, name)
	}
	sort.Strings(ids)

	index := TFTAugmentIndex{
		Version: 1, SetNumber: setNumber, SetNames: []string{setName},
		GameVersion: clientVersion, Source: dataURL, UpdatedAt: time.Now().UTC(),
		Augments: make([]TFTAugmentRecord, 0, len(ids)),
	}
	completed := make(map[string]TFTAugmentRecord, len(ids))
	// Reuse only icon files produced from this exact MetaTFT Lookup and client version.
	if existingRaw, readErr := os.ReadFile(indexPath); readErr == nil {
		var existing TFTAugmentIndex
		if json.Unmarshal(existingRaw, &existing) == nil &&
			existing.SetNumber == setNumber && existing.GameVersion == clientVersion && existing.Source == dataURL {
			for _, record := range existing.Augments {
				if _, exists := items[record.Name]; !exists || record.Icon == "" {
					continue
				}
				iconPath := filepath.Join(cacheRoot, filepath.FromSlash(record.Icon))
				if _, statErr := os.Stat(iconPath); statErr == nil {
					completed[record.Name] = record
				}
			}
		}
	}

	downloaded := 0
	for _, apiName := range ids {
		item := items[apiName]
		previous, reused := completed[apiName]
		record := TFTAugmentRecord{
			APIName: item.apiName, Name: item.name, Description: item.description,
			Aliases: uniqueTFTStrings([]string{item.name}), Level: item.level,
			SourceIcon: item.sourceIcon, Type: item.augmentType,
		}
		if reused {
			record.Icon = previous.Icon
		} else {
			iconURL := fmt.Sprintf("%s/file/metatft/augments/%s.png", strings.TrimRight(iconBaseURL, "/"), strings.ToLower(item.apiName))
			iconRequest, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
			if requestErr != nil {
				return index, downloaded, len(ids) - len(completed), requestErr
			}
			iconRequest.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
			iconResponse, fetchErr := client.Do(iconRequest)
			if fetchErr != nil {
				return index, downloaded, len(ids) - len(completed), fmt.Errorf("下载海克斯 %s 图标失败: %w", apiName, fetchErr)
			}
			iconData, iconReadErr := io.ReadAll(io.LimitReader(iconResponse.Body, 8<<20))
			iconStatus := iconResponse.StatusCode
			_ = iconResponse.Body.Close()
			if iconReadErr != nil || iconStatus != http.StatusOK ||
				len(iconData) < 8 || string(iconData[:8]) != string([]byte{137, 80, 78, 71, 13, 10, 26, 10}) {
				return index, downloaded, len(ids) - len(completed), fmt.Errorf("下载海克斯 %s 图标失败：HTTP %d，读取错误=%v", apiName, iconStatus, iconReadErr)
			}
			sum := sha256.Sum256([]byte(item.apiName))
			fileName := hex.EncodeToString(sum[:8]) + ".png"
			if err := os.WriteFile(filepath.Join(cacheDir, fileName), iconData, 0600); err != nil {
				return index, downloaded, len(ids) - len(completed), fmt.Errorf("缓存海克斯 %s 图标失败: %w", apiName, err)
			}
			record.Icon = filepath.ToSlash(filepath.Join("augments", "sets", fmt.Sprintf("set%d", setNumber), fileName))
			downloaded++
		}
		completed[apiName] = record

		index.Augments = index.Augments[:0]
		for _, id := range ids {
			if done, ok := completed[id]; ok {
				index.Augments = append(index.Augments, done)
			}
		}
		index.AugmentCount = len(index.Augments)
		index.MissingAssetCount = 0
		index.UpdatedAt = time.Now().UTC()
		if err := writeTFTAugmentIndex(indexPath, index); err != nil {
			return index, downloaded, len(ids) - len(completed), fmt.Errorf("写入已完成海克斯 %s 索引失败: %w", apiName, err)
		}
	}

	if len(completed) != len(ids) {
		return index, downloaded, len(ids) - len(completed), fmt.Errorf("当前 Set %d 海克斯尚未全部完成：%d/%d", setNumber, len(completed), len(ids))
	}
	index.AugmentCount = len(index.Augments)
	index.MissingAssetCount = 0
	index.UpdatedAt = time.Now().UTC()
	if err := writeTFTAugmentIndex(indexPath, index); err != nil {
		return index, downloaded, 0, fmt.Errorf("保存当前 Set %d 完整海克斯索引失败: %w", setNumber, err)
	}
	return index, downloaded, 0, nil
}
