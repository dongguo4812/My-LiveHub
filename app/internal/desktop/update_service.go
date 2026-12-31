package desktop

import (
	"archive/zip"
	"crypto/sha256"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const updateRepository = "dongguo4812/My-LiveHub"

var defaultUpdateMirrors = []string{
	"https://gh-proxy.com/",
	"https://ghproxy.io/",
}

type UpdateInfo struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	ReleaseURL     string `json:"release_url"`
	ReleaseNotes   string `json:"release_notes"`
	PackageType    string `json:"package_type"`
	AssetName      string `json:"asset_name"`
	AssetSize      int64  `json:"asset_size"`
	Available      bool   `json:"available"`
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Body    string `json:"body"`
	Assets  []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

type UpdateProgress struct {
	Stage      string  `json:"stage"`
	Percentage float64 `json:"percentage"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
}

type UpdateService struct {
	currentVersion string
	executablePath string
	applicationDir string
	tempRoot string
	packageType    string
	httpClient     *http.Client
	latest         *githubRelease
	asset          *struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	}
	mirrorBases []string
	quit func()
	logger logging.Logger
	progressDownloaded atomic.Int64
	progressTotal      atomic.Int64
	progressStage      atomic.Value
}

func NewUpdateService(version, executablePath string, quit func()) *UpdateService {
	return NewUpdateServiceWithTempRoot(version, executablePath, "", quit)
}

// NewUpdateServiceWithTempRoot allows development builds to keep update staging
// files under the workspace temp directory without changing production behavior.
func NewUpdateServiceWithTempRoot(version, executablePath, tempRoot string, quit func()) *UpdateService {
	absolute, _ := filepath.Abs(executablePath)
	root := filepath.Dir(absolute)
	service := &UpdateService{
		currentVersion: strings.TrimPrefix(strings.TrimSpace(version), "v"),
		executablePath: absolute,
		applicationDir: root,
		tempRoot: strings.TrimSpace(tempRoot),
		packageType:    detectUpdatePackageType(root),
		quit:           quit,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
	}
	service.progressStage.Store("idle")
	return service
}

// GetUpdateProgress returns the current download/verification progress for the UI.
func (s *UpdateService) setLogger(logger logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logging.WithModule(logger, "updater")
}

func ConfigureUpdateServiceLogger(s *UpdateService, logger logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *UpdateService) log() logging.Logger {
	if s == nil { return nil }
	return s.logger
}

func (s *UpdateService) GetUpdateProgress() UpdateProgress {
	if s == nil {
		return UpdateProgress{Stage: "idle"}
	}
	stage, _ := s.progressStage.Load().(string)
	downloaded := s.progressDownloaded.Load()
	total := s.progressTotal.Load()
	percentage := float64(0)
	if total > 0 {
		percentage = float64(downloaded) * 100 / float64(total)
		if percentage > 100 {
			percentage = 100
		}
	}
	return UpdateProgress{Stage: stage, Percentage: percentage, Downloaded: downloaded, Total: total}
}

type updateProgressWriter struct {
	service *UpdateService
}

func (w updateProgressWriter) Write(data []byte) (int, error) {
	if w.service != nil {
		w.service.progressDownloaded.Add(int64(len(data)))
	}
	return len(data), nil
}

func detectUpdatePackageType(root string) string {
	if _, err := os.Stat(filepath.Join(root, ".my-livehub-portable")); err == nil {
		return "portable"
	}
	if _, err := os.Stat(filepath.Join(root, ".my-livehub-installed")); err == nil {
		return "installer"
	}
	matches, _ := filepath.Glob(filepath.Join(root, "unins*.dat"))
	if len(matches) > 0 {
		return "installer"
	}
	return "portable"
}

func (s *UpdateService) CheckForUpdates() (info UpdateInfo, resultErr error) {
	if logger := s.log(); logger != nil {
		currentVersion := ""
		if s != nil { currentVersion = s.currentVersion }
		logger.Info("update check started", "current_version", currentVersion)
		defer func() { if resultErr != nil { logger.Error("update check failed", "error", resultErr) } }()
	}
	if s == nil || runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return UpdateInfo{}, errors.New("当前更新器仅支持 Windows x64")
	}
	request, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+updateRepository+"/releases/latest", nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	response, err := s.httpClient.Do(request)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("获取 GitHub 最新版本失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("获取 GitHub 最新版本失败：HTTP %d", response.StatusCode)
	}
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&release); err != nil {
		return UpdateInfo{}, fmt.Errorf("解析 GitHub Release 信息失败：%w", err)
	}
	assetName := "My-LiveHub-Portable.zip"
	if s.packageType == "installer" {
		assetName = "My-LiveHub-Setup.exe"
	}
	var selected *struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"`
	}
	for i := range release.Assets {
		if release.Assets[i].Name == assetName {
			selected = &release.Assets[i]
			break
		}
	}
	if selected == nil {
		return UpdateInfo{}, fmt.Errorf("最新版本缺少更新文件 %s", assetName)
	}
	s.latest = &release
	s.asset = selected
	latestVersion := strings.TrimPrefix(release.TagName, "v")
	available := compareVersions(latestVersion, s.currentVersion) > 0
	if logger := s.log(); logger != nil { logger.Info("update check completed", "latest_version", latestVersion, "available", available, "package_type", s.packageType) }
	return UpdateInfo{
		CurrentVersion: s.currentVersion,
		LatestVersion:  latestVersion,
		ReleaseURL:     release.HTMLURL,
		ReleaseNotes:   release.Body,
		PackageType:    s.packageType,
		AssetName:      selected.Name,
		AssetSize:      selected.Size,
		Available:      available,
	}, nil
}

func compareVersions(left, right string) int {
	parse := func(value string) []int {
		value = strings.TrimSpace(value)
		value = strings.TrimPrefix(strings.TrimPrefix(value, "v"), "V")
		value = strings.SplitN(value, "-", 2)[0]
		parts := strings.Split(value, ".")
		result := make([]int, len(parts))
		for i, part := range parts {
			result[i], _ = strconv.Atoi(part)
		}
		return result
	}
	a, b := parse(left), parse(right)
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x > y {
			return 1
		}
		if x < y {
			return -1
		}
	}
	return 0
}

func createUpdateWorkspace(applicationDir string) (string, error) {
	return os.MkdirTemp(applicationDir, ".my-livehub-update-*")
}

func (s *UpdateService) InstallUpdate() (resultErr error) {
	if logger := s.log(); logger != nil {
		logger.Info("update installation requested")
		defer func() { if resultErr != nil { logger.Error("update installation failed", "error", resultErr) } }()
	}
	if s == nil || s.latest == nil || s.asset == nil {
		return errors.New("请先检查更新")
	}
	s.progressDownloaded.Store(0)
	s.progressTotal.Store(0)
	s.progressStage.Store("preparing")
	if compareVersions(strings.TrimPrefix(s.latest.TagName, "v"), s.currentVersion) <= 0 {
		return errors.New("当前已经是最新版本")
	}
	// Keep the update workspace beside the running application instead of
	// relying on os.TempDir(). On Windows, TEMP/TMP may point inside the
	// portable application directory (or to an unexpected custom location),
	// which can create confusing directories such as "veHub" and make the
	// helper operate on an unintended path. The application directory is
	// already required to be writable for portable updates.
	workspaceRoot := s.applicationDir
	if s.tempRoot != "" {
		if err := os.MkdirAll(s.tempRoot, 0o700); err != nil { return fmt.Errorf("创建更新临时目录根目录失败：%w", err) }
		workspaceRoot = s.tempRoot
	}
	tempDir, err := createUpdateWorkspace(workspaceRoot)
	if err != nil {
		return fmt.Errorf("创建更新临时目录失败：%w", err)
	}
	packagePath := filepath.Join(tempDir, s.asset.Name)
	if err := s.downloadAndVerify(packagePath); err != nil {
		_ = os.RemoveAll(tempDir)
		return err
	}
	task := map[string]any{
		"pid": os.Getpid(),
		"root": s.applicationDir,
		"exe": s.executablePath,
		"package": packagePath,
		"package_type": s.packageType,
		"target_version": strings.TrimPrefix(s.latest.TagName, "v"),
		"temp_dir": tempDir,
	}
	taskBytes, err := json.Marshal(task)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("生成更新任务失败：%w", err)
	}
	taskPath := filepath.Join(tempDir, "update-task.json")
	if err := os.WriteFile(taskPath, taskBytes, 0600); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("写入更新任务失败：%w", err)
	}
	if err := launchUpdateHelper(taskPath); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("启动独立 Go 更新进程失败：%w", err)
	}
	s.progressStage.Store("launching")
	if logger := s.log(); logger != nil { logger.Info("verified update package launched", "target_version", strings.TrimPrefix(s.latest.TagName, "v"), "package_type", s.packageType) }
	if s.quit != nil {
		// The helper independently waits for this process to exit before replacing the executable.
		go s.quit()
	}
	return nil
}

type idleTimeoutReader struct {
	reader io.Reader
	timer *time.Timer
}

func (r *idleTimeoutReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.timer.Reset(60 * time.Second)
	}
	return n, err
}

type updateDownloadCandidate struct {
	name string
	url  string
}

func (s *UpdateService) downloadCandidates(rawURL string) []updateDownloadCandidate {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return []updateDownloadCandidate{{name: "original", url: rawURL}}
	}
	bases := s.mirrorBases
	if bases == nil { bases = defaultUpdateMirrors }
	candidates := make([]updateDownloadCandidate, 0, len(bases)+1)
	seen := map[string]bool{}
	for _, base := range bases {
		base = strings.TrimSpace(base)
		if base == "" { continue }
		candidate := strings.TrimRight(base, "/") + "/" + rawURL
		if !seen[candidate] {
			seen[candidate] = true
			candidates = append(candidates, updateDownloadCandidate{name: base, url: candidate})
		}
	}
	if !seen[rawURL] {
		candidates = append(candidates, updateDownloadCandidate{name: "GitHub 原始地址", url: rawURL})
	}
	return candidates
}

// fastestDownloadCandidate probes every source concurrently and chooses the
// fastest responsive source. It deliberately does not choose a slower fallback.
func (s *UpdateService) fastestDownloadCandidate(rawURL string) (updateDownloadCandidate, error) {
	candidates := s.downloadCandidates(rawURL)
	type probe struct { candidate updateDownloadCandidate; speed float64; err error }
	results := make(chan probe, len(candidates))
	var wg sync.WaitGroup
	for _, candidate := range candidates {
		candidate := candidate
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate.url, nil)
			if err != nil { results <- probe{candidate:candidate, err:err}; return }
			req.Header.Set("Range", "bytes=0-262143")
			started := time.Now()
			resp, err := (&http.Client{Timeout:8*time.Second}).Do(req)
			if err != nil { results <- probe{candidate:candidate, err:err}; return }
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
				results <- probe{candidate:candidate, err:fmt.Errorf("HTTP %d", resp.StatusCode)}
				return
			}
			n, readErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 256<<10))
			elapsed := time.Since(started).Seconds()
			if readErr != nil || n == 0 || elapsed <= 0 {
				if readErr == nil { readErr = errors.New("测速响应为空") }
				results <- probe{candidate:candidate, err:readErr}
				return
			}
			results <- probe{candidate:candidate, speed:float64(n)/elapsed}
		}()
	}
	wg.Wait()
	close(results)
	var best probe
	found := false
	var failures []string
	for item := range results {
		if item.err != nil { failures = append(failures, item.candidate.name+": "+item.err.Error()); continue }
		if !found || item.speed > best.speed { best = item; found = true }
	}
	if !found { return updateDownloadCandidate{}, fmt.Errorf("所有下载源测速均失败：%s", strings.Join(failures, "；")) }
	if logger := s.log(); logger != nil { logger.Info("fastest update source selected", "source", best.candidate.name, "probe_bytes_per_second", int64(best.speed)) }
	return best.candidate, nil
}

func (s *UpdateService) downloadChecksumWithFallback(rawURL, assetName string) (string, error) {
	var failures []string
	for _, candidate := range s.downloadCandidates(rawURL) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate.url, nil)
		if err != nil { cancel(); failures = append(failures, candidate.name+": "+err.Error()); continue }
		response, err := s.httpClient.Do(request)
		if err != nil {
			cancel()
			failures = append(failures, candidate.name+": "+err.Error())
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		response.Body.Close()
		cancel()
		if readErr != nil {
			failures = append(failures, candidate.name+": "+readErr.Error())
			continue
		}
		if response.StatusCode != http.StatusOK {
			failures = append(failures, fmt.Sprintf("%s: HTTP %d", candidate.name, response.StatusCode))
			continue
		}
		if len(data) > 1<<20 {
			failures = append(failures, candidate.name+": 校验清单超过大小限制")
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == assetName && len(fields[0]) == 64 {
				if logger := s.log(); logger != nil { logger.Info("update checksum downloaded", "source", candidate.name) }
				return strings.ToLower(fields[0]), nil
			}
		}
		failures = append(failures, candidate.name+": 校验清单中没有目标文件的有效 SHA256")
	}
	return "", fmt.Errorf("所有校验清单下载源均失败：%s", strings.Join(failures, "；"))
}
func (s *UpdateService) downloadAndVerify(destination string) error {
	expected := ""
	if s.asset != nil {
		digest := strings.TrimSpace(s.asset.Digest)
		if strings.HasPrefix(strings.ToLower(digest), "sha256:") {
			expected = strings.ToLower(strings.TrimPrefix(strings.ToLower(digest), "sha256:"))
		}
	}
	if expected == "" {
		checksumsURL := ""
		for _, asset := range s.latest.Assets {
			if asset.Name == "SHA256SUMS" { checksumsURL = asset.BrowserDownloadURL; break }
		}
		if checksumsURL == "" { return errors.New("Release 缺少 SHA256SUMS，且 GitHub API 未提供文件摘要，已取消更新") }
		checksum, err := s.downloadChecksumWithFallback(checksumsURL, s.asset.Name)
		if err != nil { return fmt.Errorf("下载校验清单失败：%w", err) }
		expected = checksum
	}
	if len(expected) != 64 { return fmt.Errorf("没有 %s 的有效 SHA256", s.asset.Name) }
	if s.asset.Size <= 0 || s.asset.Size > 1<<30 { return fmt.Errorf("Release 更新包大小异常：%d 字节", s.asset.Size) }

	s.progressDownloaded.Store(0)
	s.progressTotal.Store(s.asset.Size)
	s.progressStage.Store("downloading")
	candidate, selectErr := s.fastestDownloadCandidate(s.asset.BrowserDownloadURL)
	if selectErr != nil { s.progressStage.Store("failed"); return selectErr }
	partialPath := destination + ".part"
	{
		var attemptErr error
		_ = os.Remove(partialPath)
		_ = os.Remove(partialPath)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate.url, nil)
		if err != nil {
			cancel()
			failures = append(failures, candidate.name+": "+err.Error())
			continue
		}
		request.Header.Set("Accept", "application/octet-stream")
		var idleTimedOut atomic.Bool
		idleTimer := time.AfterFunc(60*time.Second, func() { idleTimedOut.Store(true); cancel() })
		client := &http.Client{Timeout: 30*time.Minute}
		response, err := client.Do(request)
		if err != nil {
			idleTimer.Stop(); cancel()
			if idleTimedOut.Load() { err = errors.New("连续 60 秒没有收到响应") }
			failures = append(failures, candidate.name+": "+err.Error())
			continue
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close(); idleTimer.Stop(); cancel()
			failures = append(failures, fmt.Sprintf("%s: HTTP %d", candidate.name, response.StatusCode))
			continue
		}
		if response.ContentLength >= 0 && response.ContentLength != s.asset.Size {
			response.Body.Close(); idleTimer.Stop(); cancel()
			failures = append(failures, fmt.Sprintf("%s: 文件大小声明不匹配（%d）", candidate.name, response.ContentLength))
			continue
		}
		file, err := os.OpenFile(partialPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			response.Body.Close(); idleTimer.Stop(); cancel()
			return fmt.Errorf("创建更新包临时文件失败：%w", err)
		}
		s.progressDownloaded.Store(0)
		hash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(file, hash, updateProgressWriter{service: s}), io.LimitReader(&idleTimeoutReader{reader: response.Body, timer: idleTimer}, s.asset.Size+1))
		syncErr := file.Sync()
		closeErr := file.Close()
		response.Body.Close(); idleTimer.Stop(); cancel()
		var attemptErr error
		switch {
		case idleTimedOut.Load(): attemptErr = errors.New("连续 60 秒没有收到下载数据")
		case copyErr != nil: attemptErr = copyErr
		case syncErr != nil: attemptErr = syncErr
		case closeErr != nil: attemptErr = closeErr
		case written == 0: attemptErr = errors.New("下载服务器返回空更新包（0 字节）")
		case written != s.asset.Size: attemptErr = fmt.Errorf("文件大小不匹配，期望 %d 字节，实际 %d 字节", s.asset.Size, written)
		case hex.EncodeToString(hash.Sum(nil)) != expected: attemptErr = errors.New("SHA256 校验失败")
		}
		if attemptErr == nil && s.packageType == "portable" {
			reader, zipErr := zip.OpenReader(partialPath)
			if zipErr != nil { attemptErr = fmt.Errorf("不是有效 ZIP：%w", zipErr)
			} else if len(reader.File) == 0 { attemptErr = errors.New("ZIP 内容为空") }
			if reader != nil { _ = reader.Close() }
		}
		if attemptErr == nil {
			if err := os.Rename(partialPath, destination); err != nil { return fmt.Errorf("发布已验证的更新包失败：%w", err) }
			s.progressStage.Store("ready")
			if logger := s.log(); logger != nil { logger.Info("update package downloaded and verified", "source", candidate.name, "bytes", written) }
			return nil
		}
		_ = os.Remove(partialPath)
		failures = append(failures, candidate.name+": "+attemptErr.Error())
		if logger := s.log(); logger != nil { logger.Warn("fastest update source failed; refusing slower fallback", "source", candidate.name, "error", attemptErr) }
	}
	s.progressStage.Store("failed")
	return fmt.Errorf("最快下载源下载或校验失败（不会切换到较慢源）：%s", attemptErr)
}
