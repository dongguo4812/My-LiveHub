//go:build windows

package lcu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var leagueClientQueryCache struct {
	sync.Mutex
	pid int
	output []byte
	err string
}

// queryLeagueClientProcess follows ChampR's two-step discovery:
// read only the PID without elevation, then always read the full command line
// through an elevated PowerShell/CIM query.
func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	pid, err := getLeagueClientPID(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 LeagueClientUx 进程 PID 失败：%w", err)
	}
	if pid == 0 {
		leagueClientQueryCache.Lock()
		leagueClientQueryCache.pid = 0
		leagueClientQueryCache.output = nil
		leagueClientQueryCache.err = ""
		leagueClientQueryCache.Unlock()
		return []byte("[]"), nil
	}

	leagueClientQueryCache.Lock()
	defer leagueClientQueryCache.Unlock()
	if leagueClientQueryCache.pid == pid {
		if leagueClientQueryCache.err != "" {
			return append([]byte(nil), leagueClientQueryCache.output...), errors.New(leagueClientQueryCache.err)
		}
		if len(leagueClientQueryCache.output) > 0 {
			return append([]byte(nil), leagueClientQueryCache.output...), nil
		}
	}

	record := processInfo{Name: "LeagueClientUx.exe", ProcessID: pid}
	commandLine, queryErr := getLeagueClientCommandLineElevated(ctx)
	if queryErr == nil {
		record.CommandLine = commandLine
	}
	output, marshalErr := json.Marshal([]processInfo{record})
	if marshalErr != nil {
		return nil, fmt.Errorf("序列化 LeagueClientUx 进程信息失败：%w", marshalErr)
	}
	leagueClientQueryCache.pid = pid
	leagueClientQueryCache.output = output
	leagueClientQueryCache.err = ""
	if queryErr != nil {
		leagueClientQueryCache.err = queryErr.Error()
		return append([]byte(nil), output...), fmt.Errorf("已检测到 LeagueClientUx PID %d，但 ChampR 同款管理员命令行查询失败：%w", pid, queryErr)
	}
	return append([]byte(nil), output...), nil
}

// ChampR uses an ordinary-privilege Get-Process call only to obtain the PID.
// It does not attempt to read the protected process command line here.
func getLeagueClientPID(ctx context.Context) (int, error) {
	const command = "Get-Process LeagueClientUx -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Id"
	output, err := runPowerShellDirect(ctx, command)
	if err != nil {
		return 0, fmt.Errorf("执行 LeagueClientUx PID 查询失败：%w", err)
	}
	value := strings.TrimSpace(string(output))
	if value == "" {
		return 0, nil
	}
	pid, err := strconv.Atoi(value)
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("LeagueClientUx PID 返回值无效：%q", value)
	}
	return pid, nil
}

// getLeagueClientCommandLineElevated mirrors ChampR's get_cmd_output ->
// run_powershell(LCU_COMMAND, true) -> Start-Process -Verb RunAs flow.
func getLeagueClientCommandLineElevated(ctx context.Context) (string, error) {
	dir, err := os.MkdirTemp("", "my-livehub-lcu-")
	if err != nil {
		return "", fmt.Errorf("创建 LCU 临时目录失败：%w", err)
	}
	defer os.RemoveAll(dir)

	scriptPath := filepath.Join(dir, "query.ps1")
	stdoutPath := filepath.Join(dir, "stdout.txt")
	stderrPath := filepath.Join(dir, "stderr.txt")

	innerScript := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
try {
    $result = Get-CimInstance Win32_Process -Filter "name = 'LeagueClientUx.exe'" | Select-Object -ExpandProperty CommandLine | Out-String
    if ([string]::IsNullOrWhiteSpace($result)) {
        throw 'LeagueClientUx.exe command line is empty'
    }
    [System.IO.File]::WriteAllText(%s, $result, [System.Text.Encoding]::UTF8)
    exit 0
} catch {
    [System.IO.File]::WriteAllText(%s, ($_ | Out-String), [System.Text.Encoding]::UTF8)
    exit 1
}
`, powerShellLiteral(stdoutPath), powerShellLiteral(stderrPath))
	if err := os.WriteFile(scriptPath, []byte(innerScript), 0o600); err != nil {
		return "", fmt.Errorf("写入 LCU 管理员查询脚本失败：%w", err)
	}

	launchScript := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$proc = Start-Process -FilePath 'PowerShell.exe' -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',%s)
if ($null -eq $proc) {
    exit 1
}
exit $proc.ExitCode
`, powerShellLiteral(scriptPath))

	outerOutput, launchErr := runPowerShellDirect(ctx, launchScript)
	if launchErr != nil {
		detail, _ := os.ReadFile(stderrPath)
		if len(detail) == 0 {
			detail = outerOutput
		}
		return "", fmt.Errorf("ChampR 同款 UAC 管理员查询未成功：%w；%s", launchErr, strings.TrimSpace(strings.TrimPrefix(string(detail), "\ufeff")))
	}

	raw, err := os.ReadFile(stdoutPath)
	if err != nil {
		detail, _ := os.ReadFile(stderrPath)
		return "", fmt.Errorf("读取管理员查询结果失败：%w；%s", err, strings.TrimSpace(strings.TrimPrefix(string(detail), "\ufeff")))
	}
	commandLine := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if commandLine == "" {
		return "", errors.New("管理员查询成功，但 LeagueClientUx 命令行为空")
	}
	return commandLine, nil
}

func runPowerShellDirect(ctx context.Context, command string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", command).CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("PowerShell 执行失败：%w：%s", err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

func powerShellLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
