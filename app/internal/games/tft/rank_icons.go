package tft

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const tftRankIconBaseURL = "https://raw.communitydragon.org/latest/game/assets/ux/tftmobile/particles/"

var tftRankIconTiers = []string{
	"iron", "bronze", "silver", "gold", "platinum",
	"emerald", "diamond", "master", "grandmaster", "challenger",
}

func tftRankIconURL(tier string) (string, bool) {
	tier = strings.ToLower(strings.TrimSpace(tier))
	for _, allowed := range tftRankIconTiers {
		if tier == allowed {
			return tftRankIconBaseURL + "tft_regalia_" + tier + ".png", true
		}
	}
	return "", false
}

// GetRankIcons returns the locally cached TFT rank emblems as data URLs.
func (s *TFTService) GetRankIcons() map[string]string {
	result := make(map[string]string, len(tftRankIconTiers))
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return result
	}
	for _, tier := range tftRankIconTiers {
		data, err := os.ReadFile(filepath.Join(s.rootDir, "cache", "rank-icons", tier+".png"))
		if err != nil || len(data) == 0 {
			continue
		}
		result[tier] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return result
}

// GetRankIcon returns one cached emblem. Tier validation is shared with the
// updater so request parameters can never escape the TFT icon cache directory.
func (s *TFTService) GetRankIcon(tier string) ([]byte, bool) {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if _, ok := tftRankIconURL(tier); !ok || s == nil || strings.TrimSpace(s.rootDir) == "" {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(s.rootDir, "cache", "rank-icons", tier+".png"))
	if err != nil || len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, false
	}
	return data, true
}

// cropTransparentPNG removes fully transparent pixels around a PNG emblem.
// Partially transparent anti-aliased edge pixels are retained.
func cropTransparentPNG(data []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解码段位图标失败：%w", err)
	}
	bounds := img.Bounds()
	visible := image.Rectangle{}
	found := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := img.At(x, y).RGBA()
			if alpha == 0 { continue }
			if !found {
				visible = image.Rect(x, y, x+1, y+1)
				found = true
			} else {
				if x < visible.Min.X { visible.Min.X = x }
				if y < visible.Min.Y { visible.Min.Y = y }
				if x+1 > visible.Max.X { visible.Max.X = x+1 }
				if y+1 > visible.Max.Y { visible.Max.Y = y+1 }
			}
		}
	}
	if !found { return nil, errors.New("段位图标完全透明") }
	if visible == bounds { return data, nil }
	cropped := image.NewRGBA(image.Rect(0, 0, visible.Dx(), visible.Dy()))
	draw.Draw(cropped, cropped.Bounds(), img, visible.Min, draw.Src)
	var out bytes.Buffer
	if err := png.Encode(&out, cropped); err != nil {
		return nil, fmt.Errorf("编码裁剪后的段位图标失败：%w", err)
	}
	return out.Bytes(), nil
}

// UpdateRankIcons downloads the official TFT rank emblem assets and stores
// them in the TFT module's own cache directory.
func (s *TFTService) UpdateRankIcons() (map[string]string, error) {
	if s == nil || strings.TrimSpace(s.rootDir) == "" {
		return nil, errors.New("TFT 段位图标缓存目录不可用")
	}
	cacheDir := filepath.Join(s.rootDir, "cache", "rank-icons")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建段位图标缓存目录失败：%w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Hostname(), "raw.communitydragon.org") {
				return errors.New("段位图标下载地址发生非预期跳转")
			}
			if len(via) >= 3 {
				return errors.New("段位图标下载重定向次数过多")
			}
			return nil
		},
	}

	type downloadResult struct {
		tier string
		err  error
	}
	results := make(chan downloadResult, len(tftRankIconTiers))
	sem := make(chan struct{}, 3)
	var workers sync.WaitGroup
	for _, tier := range tftRankIconTiers {
		tier := tier
		workers.Add(1)
		go func() {
			defer workers.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			url, _ := tftRankIconURL(tier)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				results <- downloadResult{tier: tier, err: err}
				return
			}
			req.Header.Set("User-Agent", "My-LiveHub/1.0")
			resp, err := client.Do(req)
			if err != nil {
				results <- downloadResult{tier: tier, err: err}
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				results <- downloadResult{tier: tier, err: fmt.Errorf("HTTP %d", resp.StatusCode)}
				return
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
			if err != nil {
				results <- downloadResult{tier: tier, err: err}
				return
			}
			if len(data) < 8 || len(data) > 2<<20 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
				results <- downloadResult{tier: tier, err: errors.New("下载内容不是有效 PNG 图片")}
				return
			}
			data, err = cropTransparentPNG(data)
			if err != nil {
				results <- downloadResult{tier: tier, err: err}
				return
			}
			tmp, err := os.CreateTemp(cacheDir, tier+"-*.tmp")
			if err != nil {
				results <- downloadResult{tier: tier, err: err}
				return
			}
			tmpName := tmp.Name()
			if _, err = tmp.Write(data); err == nil {
				err = tmp.Sync()
			}
			closeErr := tmp.Close()
			if err == nil {
				err = closeErr
			}
			if err == nil {
				target := filepath.Join(cacheDir, tier+".png")
				_ = os.Remove(target)
				err = os.Rename(tmpName, target)
			}
			_ = os.Remove(tmpName)
			results <- downloadResult{tier: tier, err: err}
		}()
	}
	workers.Wait()
	close(results)
	var failures []string
	for item := range results {
		if item.err != nil {
			failures = append(failures, item.tier+": "+item.err.Error())
		}
	}
	icons := s.GetRankIcons()
	if len(failures) > 0 {
		return icons, fmt.Errorf("部分段位图标下载失败：%s", strings.Join(failures, "；"))
	}
	if len(icons) != len(tftRankIconTiers) {
		return icons, fmt.Errorf("段位图标下载不完整：已缓存 %d/%d 个", len(icons), len(tftRankIconTiers))
	}
	return icons, nil
}
