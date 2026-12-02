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

func (s *UpdateService) CheckForUpdates() (UpdateInfo, error) {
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

func (s *UpdateService) InstallUpdate() error {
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
	scriptPath := filepath.Join(tempDir, "apply-update.ps1")
	if err := os.WriteFile(scriptPath, []byte(updatePowerShellScript), 0600); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("写入更新脚本失败：%w", err)
	}
	if err := launchUpdateHelper(scriptPath, taskPath); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("启动独立更新进程失败：%w", err)
	}
	s.progressStage.Store("launching")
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

const updatePowerShellScript = `param([Parameter(Mandatory=$true)][string]$Task)
$ErrorActionPreference = 'Stop'
$taskData = Get-Content -LiteralPath $Task -Raw | ConvertFrom-Json
$pidToWait = [int]$taskData.pid
$root = [IO.Path]::GetFullPath([string]$taskData.root)
$exe = [IO.Path]::GetFullPath([string]$taskData.exe)
$package = [string]$taskData.package
$temp = [string]$taskData.temp_dir
$targetVersion = [string]$taskData.target_version
$helperLog = Join-Path $temp 'update-helper.log'
function Write-UpdateLog([string]$message) {
  Add-Content -LiteralPath $helperLog -Value ("[{0}] {1}" -f (Get-Date -Format 'yyyy-MM-dd HH:mm:ss'), $message) -Encoding UTF8
}
function Assert-ExecutableVersion([string]$path) {
  $versionFile = Join-Path $temp 'verified-version.txt'
  Remove-Item -LiteralPath $versionFile -Force -ErrorAction SilentlyContinue
  $probe = Start-Process -FilePath $path -ArgumentList @('--write-version', ('"' + $versionFile + '"')) -Wait -PassThru -WindowStyle Hidden
  if ($probe.ExitCode -ne 0 -or !(Test-Path -LiteralPath $versionFile)) {
    throw "Unable to read version from updated executable (exit code $($probe.ExitCode))"
  }
  $actualVersion = (Get-Content -LiteralPath $versionFile -Raw).Trim()
  if ($actualVersion -ne $targetVersion) {
    throw "Updated executable version mismatch: expected $targetVersion, got $actualVersion"
  }
  Write-UpdateLog "Verified executable version $actualVersion"
}
try {
  Write-UpdateLog "Starting update: target=$targetVersion root=$root exe=$exe"
  Wait-Process -Id $pidToWait -Timeout 180 -ErrorAction SilentlyContinue
  $stillRunning = Get-Process -Id $pidToWait -ErrorAction SilentlyContinue
  if ($null -ne $stillRunning) { throw "Application process $pidToWait did not exit within 180 seconds" }
  Write-UpdateLog 'Application process exited; applying files.'
  if ($taskData.package_type -eq 'installer') {
    $backup = Join-Path $temp 'installer-backup'
    New-Item -ItemType Directory -Force -Path $backup | Out-Null
    function Is-Preserved([string]$relative) {
      $p = $relative.Replace([string][char]92,'/').ToLowerInvariant()
      return $p -eq 'config/local' -or $p.StartsWith('config/local/') -or
        $p -eq 'data' -or $p.StartsWith('data/') -or
        $p -eq 'imports' -or $p.StartsWith('imports/') -or
        $p -eq 'temp' -or $p.StartsWith('temp/') -or
        $p -eq 'cache' -or $p.StartsWith('cache/') -or
        $p -eq 'logs' -or $p.StartsWith('logs/') -or
        $p -eq 'secure' -or $p.StartsWith('secure/') -or
        $p -eq 'extensions/lol_hex_display/data' -or $p.StartsWith('extensions/lol_hex_display/data/') -or
        $p -eq 'extensions/lol_hex_display/screenshots' -or $p.StartsWith('extensions/lol_hex_display/screenshots/') -or
        $p -eq 'extensions/lol_hex_display/logs' -or $p.StartsWith('extensions/lol_hex_display/logs/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/data' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/data/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/screenshots' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/screenshots/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/logs' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/logs/')
    }
    $oldFiles = @(Get-ChildItem -LiteralPath $root -File -Recurse -Force | Where-Object { !$_.FullName.StartsWith(($temp.TrimEnd([char]92) + [IO.Path]::DirectorySeparatorChar), [StringComparison]::OrdinalIgnoreCase) })
    foreach ($file in $oldFiles) {
      $relative = $file.FullName.Substring($root.Length).TrimStart([char]92)
      if (Is-Preserved $relative) { continue }
      $backupFile = Join-Path $backup $relative
      New-Item -ItemType Directory -Force -Path (Split-Path -Parent $backupFile) | Out-Null
      Copy-Item -LiteralPath $file.FullName -Destination $backupFile -Force
    }
    # Preserve the running executable explicitly; do not rely only on recursive enumeration.
    $exeRelative = $exe.Substring($root.Length).TrimStart([char]92)
    $backupExe = Join-Path $backup $exeRelative
    if (!(Test-Path -LiteralPath $exe -PathType Leaf)) {
      throw "Installer target executable is missing before update: $exe"
    }
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $backupExe) | Out-Null
    Copy-Item -LiteralPath $exe -Destination $backupExe -Force
    if (!(Test-Path -LiteralPath $backupExe -PathType Leaf)) {
      throw "Could not back up installer target executable: $backupExe"
    }
    Write-UpdateLog "Installer executable backed up to $backupExe"
    try {
      $arguments = @('/VERYSILENT','/SUPPRESSMSGBOXES','/NORESTART',('/DIR="' + $root + '"'))
      $installer = Start-Process -FilePath $package -ArgumentList $arguments -Wait -PassThru
      if ($installer.ExitCode -ne 0) { throw "Installer exited with code $($installer.ExitCode)" }
      Assert-ExecutableVersion $exe
    } catch {
      Get-ChildItem -LiteralPath $root -File -Recurse -Force | Where-Object { !$_.FullName.StartsWith(($temp.TrimEnd([char]92) + [IO.Path]::DirectorySeparatorChar), [StringComparison]::OrdinalIgnoreCase) } | ForEach-Object {
        $relative = $_.FullName.Substring($root.Length).TrimStart([char]92)
        if ($_.FullName -ne $exe -and !(Is-Preserved $relative)) { Remove-Item -LiteralPath $_.FullName -Force -ErrorAction SilentlyContinue }
      }
      Get-ChildItem -LiteralPath $backup -File -Recurse -Force | ForEach-Object {
        $relative = $_.FullName.Substring($backup.Length).TrimStart([char]92)
        $destination = Join-Path $root $relative
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $destination) | Out-Null
        Copy-Item -LiteralPath $_.FullName -Destination $destination -Force
      }
      if (!(Test-Path -LiteralPath $backupExe -PathType Leaf)) {
        throw "Installer rollback backup is missing executable: $backupExe"
      }
      New-Item -ItemType Directory -Force -Path (Split-Path -Parent $exe) | Out-Null
      [IO.File]::Copy($backupExe, $exe, $true)
      if (!(Test-Path -LiteralPath $exe -PathType Leaf)) {
        throw "Installer rollback could not restore executable: $exe"
      }
      Write-UpdateLog "Installer rollback executable restored; bytes=$((Get-Item -LiteralPath $exe).Length)"
      Write-UpdateLog "Installer rollback restored executable from $backupExe"
      throw
    }
  } else {
    $stage = Join-Path $temp 'stage'
    $backup = Join-Path $temp 'backup'
    New-Item -ItemType Directory -Force -Path $stage | Out-Null
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    # Use the two-argument overload for compatibility with Windows PowerShell/.NET
    # runtimes that do not expose the overwrite-enabled ExtractToDirectory overload.
    [System.IO.Compression.ZipFile]::ExtractToDirectory($package, $stage)
    # Locate the actual application payload instead of assuming a fixed ZIP
    # nesting depth. Compress-Archive and third-party ZIP tools can differ in
    # how they preserve the top-level directory.
    $exeCandidates = @(Get-ChildItem -LiteralPath $stage -Filter 'My-LiveHub.exe' -File -Recurse -Force)
    if ($exeCandidates.Count -ne 1) { throw "Portable archive must contain exactly one My-LiveHub.exe; found $($exeCandidates.Count)" }
    $source = $exeCandidates[0].Directory.FullName
    Write-UpdateLog "Portable payload directory: $source"
    New-Item -ItemType Directory -Force -Path $backup | Out-Null
    $backupExe = Join-Path $backup 'My-LiveHub.exe'
    if (!(Test-Path -LiteralPath $exe -PathType Leaf)) { throw "Portable target executable is missing: $exe" }
    Copy-Item -LiteralPath $exe -Destination $backupExe -Force
    if (!(Test-Path -LiteralPath $backupExe -PathType Leaf)) { throw "Portable executable backup failed: $backupExe" }
    Write-UpdateLog "Portable executable backed up to $backupExe"
        function Is-Preserved([string]$relative) {
      $p = $relative.Replace([string][char]92,'/').ToLowerInvariant()
      return $p -eq 'config/local' -or $p.StartsWith('config/local/') -or
        $p -eq 'data' -or $p.StartsWith('data/') -or
        $p -eq 'imports' -or $p.StartsWith('imports/') -or
        $p -eq 'temp' -or $p.StartsWith('temp/') -or
        $p -eq 'cache' -or $p.StartsWith('cache/') -or
        $p -eq 'logs' -or $p.StartsWith('logs/') -or
        $p -eq 'secure' -or $p.StartsWith('secure/') -or
        $p -eq 'extensions/lol_hex_display/data' -or $p.StartsWith('extensions/lol_hex_display/data/') -or
        $p -eq 'extensions/lol_hex_display/screenshots' -or $p.StartsWith('extensions/lol_hex_display/screenshots/') -or
        $p -eq 'extensions/lol_hex_display/logs' -or $p.StartsWith('extensions/lol_hex_display/logs/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/data' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/data/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/screenshots' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/screenshots/') -or
        $p -eq 'extensions/lol_hex_display/dist/lol_hex_display/logs' -or $p.StartsWith('extensions/lol_hex_display/dist/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/logs/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/data' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/data/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/screenshots' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/screenshots/') -or
        $p -eq 'modules/lol_hex_display/dist/lol_hex_display/logs' -or $p.StartsWith('modules/lol_hex_display/dist/lol_hex_display/logs/')
    }
    $newFiles = @(Get-ChildItem -LiteralPath $source -File -Recurse -Force)
    $backupFiles = @{}
    foreach ($file in $newFiles) {
      $relative = $file.FullName.Substring($source.Length).TrimStart([char]92)
      if (Is-Preserved $relative) { continue }
      $destination = Join-Path $root $relative
      if (Test-Path -LiteralPath $destination -PathType Leaf) {
        $backupFile = Join-Path $backup $relative
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $backupFile) | Out-Null
        Copy-Item -LiteralPath $destination -Destination $backupFile -Force
        $backupFiles[$relative] = $true
      }
    }
    try {
      foreach ($file in $newFiles) {
        $relative = $file.FullName.Substring($source.Length).TrimStart([char]92)
        if (Is-Preserved $relative -or $relative -ieq 'My-LiveHub.exe') { continue }
        $destination = Join-Path $root $relative
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $destination) | Out-Null
        if (Test-Path -LiteralPath $destination -PathType Leaf) {
          Remove-Item -LiteralPath $destination -Force
        }
        Copy-Item -LiteralPath $file.FullName -Destination $destination -Force
        if (!(Test-Path -LiteralPath $destination -PathType Leaf)) {
          throw "Portable update did not create destination file: $destination"
        }
        Write-UpdateLog "Portable file replaced: $relative"
      }
      # Replace the application executable explicitly after all supporting files.
      # This avoids relying on recursive enumeration order for the critical file.
      $exeSource = Join-Path $source 'My-LiveHub.exe'
      $exeStaged = Join-Path $temp 'My-LiveHub.new.exe'
      Copy-Item -LiteralPath $exeSource -Destination $exeStaged -Force
      if (!(Test-Path -LiteralPath $exeStaged -PathType Leaf)) { throw 'Portable update did not stage the new executable' }
      Remove-Item -LiteralPath $exe -Force -ErrorAction SilentlyContinue
      Move-Item -LiteralPath $exeStaged -Destination $exe -Force
      Write-UpdateLog "Portable executable replaced explicitly; bytes=$((Get-Item -LiteralPath $exe).Length)"
      Assert-ExecutableVersion $exe
    } catch {
      foreach ($file in $newFiles) {
        $relative = $file.FullName.Substring($source.Length).TrimStart([char]92)
        if (Is-Preserved $relative -or $relative -ieq 'My-LiveHub.exe') { continue }
        $destination = Join-Path $root $relative
        if ($backupFiles.ContainsKey($relative)) {
          $backupFile = Join-Path $backup $relative
          Copy-Item -LiteralPath $backupFile -Destination $destination -Force
        } elseif (Test-Path -LiteralPath $destination -PathType Leaf) {
          Remove-Item -LiteralPath $destination -Force -ErrorAction SilentlyContinue
        }
      }
      if (!(Test-Path -LiteralPath $backupExe -PathType Leaf)) { throw "Portable rollback backup is missing executable: $backupExe" }
      [IO.File]::Copy($backupExe, $exe, $true)
      if (!(Test-Path -LiteralPath $exe -PathType Leaf)) { throw "Portable rollback could not restore executable: $exe" }
      Write-UpdateLog "Portable rollback restored executable; bytes=$((Get-Item -LiteralPath $exe).Length)"
      throw
    }
  }
  Write-UpdateLog "Update completed; launching $exe"
  Start-Process -FilePath $exe
  Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
} catch {
  $errorText = ($_ | Out-String)
  try {
    Write-UpdateLog "UPDATE FAILED: $errorText"
  } catch {}
  $failureDir = Join-Path (Join-Path $root 'cache') 'logs'
  try {
    New-Item -ItemType Directory -Force -Path $failureDir | Out-Null
    $failure = Join-Path $failureDir 'update-failed.txt'
    $errorText | Set-Content -LiteralPath $failure -Encoding UTF8
  } catch {
    try { $errorText | Set-Content -LiteralPath (Join-Path $temp 'update-failed.txt') -Encoding UTF8 } catch {}
  }
  try { Start-Process -FilePath $exe } catch { Write-UpdateLog "Could not restart application: $_" }
  exit 1
}
`

