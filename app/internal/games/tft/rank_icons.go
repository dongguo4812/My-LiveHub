package tft

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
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

// cropRankIconPNG removes fully transparent outer margins while keeping the
// visible artwork undistorted. The cropped artwork is centered on a square
// transparent canvas whose side is the larger cropped dimension.
func cropRankIconPNG(data []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("解析段位图标 PNG 失败：%w", err)
	}

	bounds := src.Bounds()
	if bounds.Empty() {
		return nil, errors.New("段位图标图片为空")
	}

	minX, minY := bounds.Max.X, bounds.Max.Y
	maxX, maxY := bounds.Min.X, bounds.Min.Y
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := src.At(x, y).RGBA()
			if alpha == 0 {
				continue
			}
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x+1 > maxX {
				maxX = x + 1
			}
			if y+1 > maxY {
				maxY = y + 1
			}
		}
	}
	if minX >= maxX || minY >= maxY {
		return nil, errors.New("段位图标没有可见像素")
	}

	cropRect := image.Rect(minX, minY, maxX, maxY)
	cropWidth, cropHeight := cropRect.Dx(), cropRect.Dy()
	side := cropWidth
	if cropHeight > side {
		side = cropHeight
	}

	square := image.NewRGBA(image.Rect(0, 0, side, side))
	dstX := (side - cropWidth) / 2
	dstY := (side - cropHeight) / 2
	dstRect := image.Rect(dstX, dstY, dstX+cropWidth, dstY+cropHeight)
	draw.Draw(square, dstRect, src, cropRect.Min, draw.Src)

	var output bytes.Buffer
	if err := png.Encode(&output, square); err != nil {
		return nil, fmt.Errorf("编码正方形段位图标失败：%w", err)
	}
	return output.Bytes(), nil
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

// UpdateRankIcons downloads, trims and square-pads the official TFT rank
// emblem assets in the TFT module's own cache directory.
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
			data, err = cropRankIconPNG(data)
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
