//go:build windows

package lcu

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

var elevatedQueryAttempted sync.Map

func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	normal, err := runProcessQuery(ctx)
	if err != nil {
		return nil, err
	}
	// 普通权限足以发现进程，但在目标客户端以管理员权限运行时，
	// Win32_Process.CommandLine 可能为空。仅在确实缺少 LCU 参数时请求 UAC。
	pid := leagueClientUxPID(normal)
	if pid == 0 {
		elevatedQueryAttempted.Range(func(key, _ any) bool { elevatedQueryAttempted.Delete(key); return true })
		return normal, nil
	}
	if processHasLCUArguments(normal) {
		return normal, nil
	}
	if cached, attempted := elevatedQueryAttempted.Load(pid); attempted {
		if elevated, ok := cached.([]byte); ok && len(elevated) > 0 {
			return elevated, nil
		}
		return normal, nil
	}
	elevatedQueryAttempted.Store(pid, []byte{})
	elevated, elevatedErr := runElevatedProcessQuery(ctx)
	if elevatedErr != nil || leagueClientUxPID(elevated) != pid || !processHasLCUArguments(elevated) {
		// UAC 被取消/拒绝时保留普通权限的进程发现结果，让上层走受约束的日志兜底。
		return normal, nil
	}
	elevatedQueryAttempted.Store(pid, elevated)
	return elevated, nil
}

func runProcessQuery(ctx context.Context) ([]byte, error) {
	script := "$ErrorActionPreference='Stop'; $items = @(Get-CimInstance -ClassName Win32_Process -Filter \"Name='LeagueClientUx.exe' OR Name='RiotClientServices.exe' OR Name='TFTTencentClient-Win64-Shipping.exe'\" | ForEach-Object { $startTime = ''; if ($_.CreationDate) { $startTime = $_.CreationDate.ToLocalTime().ToString('o') }; [pscustomobject]@{ Name=[string]$_.Name; ProcessId=[int]$_.ProcessId; CommandLine=[string]$_.CommandLine; StartTime=$startTime } }); ConvertTo-Json -InputObject $items -Compress"
	command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return command.Output()
}

func runElevatedProcessQuery(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "my-livehub-lcu-")
	if err != nil {
		return nil, fmt.Errorf("创建 LCU 提权查询临时目录失败: %w", err)
	}
	defer os.RemoveAll(dir)

	scriptPath := filepath.Join(dir, "query-lcu.ps1")
	outputPath := filepath.Join(dir, "processes.json")
	script := `param([Parameter(Mandatory=$true)][string]$OutputPath)
$ErrorActionPreference = 'Stop'
$items = @(Get-CimInstance -ClassName Win32_Process -Filter "Name='LeagueClientUx.exe' OR Name='RiotClientServices.exe' OR Name='TFTTencentClient-Win64-Shipping.exe'" | ForEach-Object {
    $startTime = ''
    if ($_.CreationDate) { $startTime = $_.CreationDate.ToLocalTime().ToString('o') }
    [pscustomobject]@{ Name=[string]$_.Name; ProcessId=[int]$_.ProcessId; CommandLine=[string]$_.CommandLine; StartTime=$startTime }
})
$json = ConvertTo-Json -InputObject $items -Compress
[System.IO.File]::WriteAllText($OutputPath, $json, (New-Object System.Text.UTF8Encoding($false)))
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o600); err != nil {
		return nil, fmt.Errorf("写入 LCU 提权查询脚本失败: %w", err)
	}

	// Start-Process -Verb RunAs mirrors ChampR: only the process-command-line
	// query is elevated; My-LiveHub itself remains asInvoker.
	quotePS := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	parentScript := "$ErrorActionPreference='Stop'; $scriptPath=" + quotePS(scriptPath) +
		"; $outputPath=" + quotePS(outputPath) +
		"; $argumentLine='-NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File \"' + $scriptPath + '\" -OutputPath \"' + $outputPath + '\"'; " +
		"$p=Start-Process -FilePath 'powershell.exe' -Verb RunAs -ArgumentList $argumentLine -Wait -PassThru; if($p.ExitCode -ne 0){exit $p.ExitCode}"
	command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", parentScript)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("管理员权限读取 LeagueClientUx 命令行失败: %w: %s", err, strings.TrimSpace(string(output)))
	}
	raw, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("读取管理员权限查询结果失败: %w", err)
	}
	// Windows PowerShell may emit a UTF-8 BOM depending on host configuration.
	raw = []byte(strings.TrimPrefix(string(raw), "\uFEFF"))
	if !json.Valid(raw) {
		return nil, fmt.Errorf("管理员权限查询返回了无效 JSON")
	}
	return raw, nil
}

func leagueClientUxPID(raw []byte) int {
	var records []processInfo
	if err := json.Unmarshal(raw, &records); err != nil {
		var record processInfo
		if json.Unmarshal(raw, &record) != nil {
			return 0
		}
		records = []processInfo{record}
	}
	for _, record := range records {
		if strings.EqualFold(record.Name, "LeagueClientUx.exe") && record.ProcessID > 0 {
			return record.ProcessID
		}
	}
	return 0
}

func processHasLCUArguments(raw []byte) bool {
	_, portOK := parseProcessPort(raw)
	_, credentialsOK := parseProcessCredentials(raw)
	return portOK && credentialsOK
}
