package tft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type TFTAugmentRecord struct {
	APIName     string   `json:"api_name"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	Level       string   `json:"level,omitempty"`
	SourceIcon  string   `json:"source_icon,omitempty"`
	Type        string   `json:"type,omitempty"`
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
func tftSetNumberFromVersion(version string) (int, error) {
	version = strings.TrimSpace(version)
	if marker := strings.Index(version, ".Set"); marker >= 0 {
		setPart := version[marker+len(".Set"):]
		if end := strings.IndexByte(setPart, '.'); end >= 0 {
			setPart = setPart[:end]
		}
		setNumber, err := strconv.Atoi(setPart)
		if err != nil || setNumber <= 0 {
			return 0, fmt.Errorf("无法从 TFT 客户端版本识别 Set 编号: %q", version)
		}
		return setNumber, nil
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0, fmt.Errorf("TFT 游戏版本格式无效: %q", version)
	}
	setNumber, err := strconv.Atoi(strings.TrimPrefix(parts[0], "rls-"))
	if err != nil || setNumber <= 0 {
		return 0, fmt.Errorf("无法从 TFT 游戏版本识别 Set 编号: %q", version)
	}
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

func (s *TFTService) augmentDataDir() string {
	return filepath.Join(s.cacheDir, "augments")
}

func (s *TFTService) augmentCacheDir() string {
	return filepath.Join(s.augmentDataDir(), "icons")
}

func (s *TFTService) augmentSetIndexPath(setNumber int) string {
	return filepath.Join(s.augmentDataDir(), "sets", fmt.Sprintf("set%d", setNumber), "index.json")
}

// GetAugmentIndex returns the newest available Set index for the management summary.
// All Set indexes remain independently stored under cache/tft/augments/sets/setN/.
func (s *TFTService) GetAugmentIndex() (TFTAugmentIndex, error) {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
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

	return TFTAugmentIndex{Augments: []TFTAugmentRecord{}}, nil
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
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
		return errors.New("TFT 数据目录不可用")
	}
	tftAugmentUpdateMu.Lock()
	defer tftAugmentUpdateMu.Unlock()
	for _, path := range []string{
		s.augmentClientVersionPath(),
		filepath.Join(s.augmentDataDir(), "sets"),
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

