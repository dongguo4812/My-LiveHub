//go:build windows

package lcu

import (
	"context"
	"os/exec"
	"syscall"
)

func queryLeagueClientProcess(ctx context.Context) ([]byte, error) {
	script := "$ErrorActionPreference='Stop'; Get-CimInstance -ClassName Win32_Process -Filter \"Name='LeagueClientUx.exe' OR Name='RiotClientServices.exe' OR Name='TFTTencentClient-Win64-Shipping.exe'\" | Select-Object Name,ProcessId,CommandLine,@{Name='StartTime';Expression={$_.CreationDate.ToLocalTime().ToString('o')}} | ConvertTo-Json -Compress"
	command := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow:true, CreationFlags:0x08000000}
	return command.Output()
}
