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

const tftDataDragonCDN = "https://ddragon.leagueoflegends.com/cdn"
const tftDataDragonVersionsURL = "https://ddragon.leagueoflegends.com/api/versions.json"

type tftAugmentVersionRecord struct {
	ClientVersion string    `json:"client_version"`
	SetNumber     int       `json:"set_number"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type tftDataDragonAugmentPayload struct {
	Version string `json:"version"`
	Data    map[string]struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Image       struct {
			Full  string `json:"full"`
			Group string `json:"group"`
		} `json:"image"`
	} `json:"data"`
}

func resolveLatestTFTDataDragonVersion(ctx context.Context, client *http.Client, versionsURL string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, versionsURL, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("读取 Data Dragon 可用版本失败: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("读取 Data Dragon 可用版本失败: HTTP %d", response.StatusCode)
	}
	var versions []string
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&versions); err != nil {
		return "", fmt.Errorf("解析 Data Dragon 可用版本失败: %w", err)
	}
	if len(versions) == 0 || strings.TrimSpace(versions[0]) == "" {
		return "", errors.New("Data Dragon 可用版本列表为空")
	}
	version := strings.TrimSpace(versions[0])
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("Data Dragon 版本格式无效: %q", version)
	}
	for _, part := range parts {
		if number, err := strconv.Atoi(part); err != nil || number < 0 {
			return "", fmt.Errorf("Data Dragon 版本格式无效: %q", version)
		}
	}
	return version, nil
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

func tftDataDragonVersionFromClientVersion(clientVersion string) (string, error) {
	if strings.HasPrefix(clientVersion, "rls-") {
		parts := strings.Split(clientVersion, ".")
		if len(parts) < 5 {
			return "", fmt.Errorf("TFT 客户端版本格式无效: %q", clientVersion)
		}
		return strings.TrimPrefix(parts[0], "rls-") + "." + parts[1] + "." + parts[2], nil
	}
	return normalizeTFTClientVersion(clientVersion)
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
	dataDragonVersion, err := resolveLatestTFTDataDragonVersion(ctx, client, tftDataDragonVersionsURL)
	if err != nil {
		return TFTAugmentIndexResult{}, err
	}
	setNumber, err := tftSetNumberFromVersion(clientVersion)
	if err != nil {
		return TFTAugmentIndexResult{}, err
	}

	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()

	baseURL := tftDataDragonCDN + "/" + dataDragonVersion
	cacheRoot := filepath.Join(s.rootDir, "cache")
	cacheDir := filepath.Join(s.augmentCacheDir(), "sets", fmt.Sprintf("set%d", setNumber))
	index, downloaded, _, err := downloadTFTDataDragonAugments(
		ctx, client, baseURL, dataDragonVersion, setNumber, cacheRoot, cacheDir, s.augmentSetIndexPath(setNumber),
	)
	if err != nil {
		s.logf("[TFT] 当前赛季 Set %d 海克斯更新未完成：client_version=%s data_version=%s error=%v", setNumber, clientVersion, dataDragonVersion, err)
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

// downloadTFTDataDragonAugments consumes the Set 19+ TFT Unreal Data Dragon schema.
// Each augment is committed to the local index immediately after its Chinese metadata
// and icon are available. An interrupted update therefore keeps completed entries,
// while the client-version record remains unchanged and triggers a retry.
func downloadTFTDataDragonAugments(
	ctx context.Context,
	client *http.Client,
	baseURL, version string,
	setNumber int,
	cacheRoot, cacheDir, indexPath string,
) (TFTAugmentIndex, int, int, error) {
	dataURL := baseURL + "/data/zh_CN/tft-augments.json"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, dataURL, nil)
	if err != nil {
		return TFTAugmentIndex{}, 0, 0, err
	}
	request.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
	response, err := client.Do(request)
	if err != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("请求中文海克斯数据失败: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	status := response.StatusCode
	_ = response.Body.Close()
	if readErr != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("读取中文海克斯数据失败: %w", readErr)
	}
	if status != http.StatusOK {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("Data Dragon 海克斯数据请求失败：URL=%s HTTP=%d", dataURL, status)
	}

	var payload tftDataDragonAugmentPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("解析 TFT Unreal 海克斯数据失败: %w", err)
	}
	if payload.Version != "" && payload.Version != "0.0.0" && payload.Version != version {
		return TFTAugmentIndex{}, 0, 0, fmt.Errorf("Data Dragon 数据版本不匹配：请求=%s 响应=%s", version, payload.Version)
	}
	if len(payload.Data) == 0 {
		return TFTAugmentIndex{}, 0, 0, errors.New("Data Dragon 当前赛季海克斯数据为空")
	}
	if err := os.MkdirAll(cacheDir, 0700); err != nil {
		return TFTAugmentIndex{}, 0, 0, err
	}

	ids := make([]string, 0, len(payload.Data))
	for key := range payload.Data {
		ids = append(ids, key)
	}
	sort.Strings(ids)

	index := TFTAugmentIndex{
		Version: 1, SetNumber: setNumber, SetNames: []string{fmt.Sprintf("Set %d", setNumber)},
		GameVersion: version, Source: dataURL, UpdatedAt: time.Now().UTC(),
		Augments: make([]TFTAugmentRecord, 0, len(ids)),
	}
	completed := make(map[string]TFTAugmentRecord, len(ids))
	// Reuse only successful entries from an interrupted update of this exact patch.
	if existingRaw, readErr := os.ReadFile(indexPath); readErr == nil {
		var existing TFTAugmentIndex
		if json.Unmarshal(existingRaw, &existing) == nil && existing.SetNumber == setNumber && existing.GameVersion == version {
			for _, record := range existing.Augments {
				if _, exists := payload.Data[record.APIName]; !exists || record.Icon == "" {
					continue
				}
				iconPath := filepath.Join(cacheRoot, filepath.FromSlash(record.Icon))
				if _, statErr := os.Stat(iconPath); statErr == nil {
					completed[record.APIName] = record
				}
			}
		}
	}

	downloaded, missing := 0, 0
	for _, key := range ids {
		item := payload.Data[key]
		apiName := strings.TrimSpace(item.ID)
		if apiName == "" {
			apiName = key
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return index, downloaded, missing + 1, fmt.Errorf("海克斯 %s 缺少 zh_CN 中文名称；已成功条目已写入索引", apiName)
		}

		record := TFTAugmentRecord{
			APIName: apiName, Name: name, Description: strings.TrimSpace(item.Description),
			Aliases: uniqueTFTStrings([]string{name}),
			Level: inferTFTAugmentLevel(apiName, name, item.Image.Full),
		}
		if previous, ok := completed[apiName]; ok {
			record.Icon = previous.Icon
		} else {
			imageName := strings.TrimSpace(item.Image.Full)
			group := strings.TrimSpace(item.Image.Group)
			if imageName == "" || group == "" {
				return index, downloaded, missing + 1, fmt.Errorf("海克斯 %s 缺少图标引用；已成功条目已写入索引", apiName)
			}
			imageName = filepath.Base(imageName)
			if imageName == "." || imageName == string(filepath.Separator) ||
				strings.Contains(group, "/") || strings.Contains(group, "\\") || group == "." || group == ".." {
				return index, downloaded, missing + 1, fmt.Errorf("海克斯 %s 的图标路径无效；已成功条目已写入索引", apiName)
			}
			iconURL := baseURL + "/img/" + group + "/" + imageName
			iconRequest, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, iconURL, nil)
			if requestErr != nil {
				return index, downloaded, missing + 1, requestErr
			}
			iconRequest.Header.Set("User-Agent", "My-LiveHub-TFT-AssetBuilder/1.0")
			iconResponse, fetchErr := client.Do(iconRequest)
			if fetchErr != nil {
				return index, downloaded, missing + 1, fmt.Errorf("下载海克斯 %s 图标失败：%w", apiName, fetchErr)
			}
			iconData, iconReadErr := io.ReadAll(io.LimitReader(iconResponse.Body, 8<<20))
			iconStatus := iconResponse.StatusCode
			_ = iconResponse.Body.Close()
			if iconReadErr != nil || iconStatus != http.StatusOK ||
				len(iconData) < 8 || string(iconData[:8]) != string([]byte{137, 80, 78, 71, 13, 10, 26, 10}) {
				return index, downloaded, missing + 1, fmt.Errorf("下载海克斯 %s 图标失败：HTTP %d，读取错误=%v", apiName, iconStatus, iconReadErr)
			}
			sum := sha256.Sum256([]byte(apiName))
			fileName := hex.EncodeToString(sum[:8]) + ".png"
			if err := os.WriteFile(filepath.Join(cacheDir, fileName), iconData, 0600); err != nil {
				return index, downloaded, missing + 1, fmt.Errorf("缓存海克斯 %s 图标失败: %w", apiName, err)
			}
			record.Icon = filepath.ToSlash(filepath.Join("augments", "sets", fmt.Sprintf("set%d", setNumber), fileName))
			downloaded++
		}

		completed[apiName] = record
		index.Augments = index.Augments[:0]
		for _, id := range ids {
			candidate := strings.TrimSpace(payload.Data[id].ID)
			if candidate == "" {
				candidate = id
			}
			if done, ok := completed[candidate]; ok {
				index.Augments = append(index.Augments, done)
			}
		}
		index.AugmentCount = len(index.Augments)
		index.MissingAssetCount = 0
		index.UpdatedAt = time.Now().UTC()
		if err := writeTFTAugmentIndex(indexPath, index); err != nil {
			return index, downloaded, missing, fmt.Errorf("写入已完成海克斯 %s 索引失败: %w", apiName, err)
		}
	}

	if len(completed) != len(ids) {
		return index, downloaded, missing + len(ids) - len(completed), fmt.Errorf("当前 Set %d 海克斯尚未全部完成：%d/%d", setNumber, len(completed), len(ids))
	}
	index.AugmentCount = len(index.Augments)
	index.MissingAssetCount = 0
	index.UpdatedAt = time.Now().UTC()
	if err := writeTFTAugmentIndex(indexPath, index); err != nil {
		return index, downloaded, missing, fmt.Errorf("保存当前 Set %d 完整海克斯索引失败: %w", setNumber, err)
	}
	return index, downloaded, missing, nil
}
