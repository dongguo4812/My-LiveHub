//go:build windows

package lcu

import (
	"context"
	"os/exec"
	"syscall"
)

func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	script := "$ErrorActionPreference='Stop'; $items = @(Get-CimInstance -ClassName Win32_Process -Filter \"Name='LeagueClientUx.exe' OR Name='RiotClientServices.exe' OR Name='TFTTencentClient-Win64-Shipping.exe'\" | ForEach-Object { $startTime = ''; if ($_.CreationDate) { $startTime = $_.CreationDate.ToLocalTime().ToString('o') }; [pscustomobject]@{ Name=[string]$_.Name; ProcessId=[int]$_.ProcessId; CommandLine=[string]$_.CommandLine; StartTime=$startTime } }); ConvertTo-Json -InputObject $items -Compress"
	command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow:true, CreationFlags:0x08000000}
	return command.Output()
}
