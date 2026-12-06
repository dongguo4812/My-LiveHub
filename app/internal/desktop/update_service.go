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
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dongguo4812/My-LiveHub/app/internal/logging"
)

const updateRepository = "dongguo4812/My-LiveHub"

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
	}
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

func (s *UpdateService) downloadAndVerify(destination string) error {
	checksumsURL := ""
	for _, asset := range s.latest.Assets {
		if asset.Name == "SHA256SUMS" {
			checksumsURL = asset.BrowserDownloadURL
			break
		}
	}
	if checksumsURL == "" {
		return errors.New("Release 缺少 SHA256SUMS，已取消更新")
	}

	checksumRequest, err := http.NewRequest(http.MethodGet, checksumsURL, nil)
	if err != nil {
		return fmt.Errorf("创建校验清单请求失败：%w", err)
	}
	checksumResponse, err := s.httpClient.Do(checksumRequest)
	if err != nil {
		return fmt.Errorf("下载校验清单失败：%w", err)
	}
	checksumData, readErr := io.ReadAll(io.LimitReader(checksumResponse.Body, 1<<20))
	checksumResponse.Body.Close()
	if readErr != nil {
		return fmt.Errorf("读取校验清单失败：%w", readErr)
	}
	if checksumResponse.StatusCode != http.StatusOK {
		return fmt.Errorf("下载校验清单失败：HTTP %d", checksumResponse.StatusCode)
	}

	expected := ""
	for _, line := range strings.Split(string(checksumData), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == s.asset.Name {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if len(expected) != 64 {
		return fmt.Errorf("校验清单中没有 %s 的有效 SHA256", s.asset.Name)
	}

	if s.asset.Size <= 0 || s.asset.Size > 1<<30 {
		return fmt.Errorf("Release 更新包大小异常：%d 字节", s.asset.Size)
	}

	// Never expose a zero-byte final ZIP while a network read is stalled.
	// Download to a .part file and publish it only after size/hash/archive checks pass.
	partialPath := destination + ".part"
	_ = os.Remove(partialPath)
	defer os.Remove(partialPath)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.asset.BrowserDownloadURL, nil)
	if err != nil {
		return fmt.Errorf("创建更新包下载请求失败：%w", err)
	}
	request.Header.Set("Accept", "application/octet-stream")

	// Start the idle watchdog before waiting for response headers as well:
	// a stalled TLS/redirect/header phase must not leave the UI waiting for 30 minutes.
	var idleTimedOut atomic.Bool
	idleTimer := time.AfterFunc(60*time.Second, func() {
		idleTimedOut.Store(true)
		cancel()
	})
	defer idleTimer.Stop()

	client := &http.Client{Timeout: 30 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		if idleTimedOut.Load() {
			return errors.New("连接 GitHub 更新服务器后连续 60 秒没有收到响应，已中止；请检查网络或 GitHub 下载连接")
		}
		return fmt.Errorf("下载更新包失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载更新包失败：HTTP %d", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != s.asset.Size {
		return fmt.Errorf("下载服务器返回的文件大小不匹配：Release 标记 %d 字节，响应声明 %d 字节", s.asset.Size, response.ContentLength)
	}

	s.progressDownloaded.Store(0)
	s.progressTotal.Store(s.asset.Size)
	s.progressStage.Store("downloading")

	file, err := os.OpenFile(partialPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("创建更新包临时文件失败：%w", err)
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash, updateProgressWriter{service: s}), io.LimitReader(&idleTimeoutReader{reader: response.Body, timer: idleTimer}, s.asset.Size+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if idleTimedOut.Load() {
		return errors.New("下载更新包连续 60 秒没有收到任何数据，已中止；请检查网络或 GitHub 下载连接")
	}
	if copyErr != nil {
		return fmt.Errorf("保存更新包失败：%w", copyErr)
	}
	if syncErr != nil {
		return fmt.Errorf("写入更新包磁盘失败：%w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("关闭更新包临时文件失败：%w", closeErr)
	}
	if written == 0 {
		return errors.New("下载服务器返回了空更新包（0 字节），已取消安装")
	}
	s.progressStage.Store("verifying")
	if written != s.asset.Size {
		return fmt.Errorf("更新包大小不匹配：期望 %d 字节，实际 %d 字节", s.asset.Size, written)
	}

	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != expected {
		return fmt.Errorf("更新包 SHA256 校验失败：期望 %s，实际 %s", expected, actual)
	}
	if s.packageType == "portable" {
		reader, err := zip.OpenReader(partialPath)
		if err != nil {
			return fmt.Errorf("免安装更新包不是有效 ZIP：%w", err)
		}
		if len(reader.File) == 0 {
			reader.Close()
			return errors.New("免安装更新包内容为空，已取消安装")
		}
		if err := reader.Close(); err != nil {
			return fmt.Errorf("关闭 ZIP 校验文件失败：%w", err)
		}
	}
	if err := os.Rename(partialPath, destination); err != nil {
		return fmt.Errorf("发布已验证的更新包失败：%w", err)
	}
	s.progressStage.Store("ready")
	return nil
}
