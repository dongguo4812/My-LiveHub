//go:build windows

package tft

import (
 "context"
 "os/exec"
 "syscall"
)

func queryTFTProcessState(ctx context.Context) ([]byte,error) {
 const script = "$ErrorActionPreference='Stop'; $items = @(Get-CimInstance Win32_Process -Filter \"Name='TFTTencentClient-Win64-Shipping.exe'\" | ForEach-Object { $p = Get-Process -Id $_.ProcessId -ErrorAction SilentlyContinue; [pscustomobject]@{ ProcessId=$_.ProcessId; WindowHandle=[int64]$p.MainWindowHandle; WindowTitle=$p.MainWindowTitle } }); if ($items.Count -eq 0) { '[]' } else { $items | ConvertTo-Json -Compress }"
 cmd:=exec.CommandContext(ctx,"powershell.exe","-NoLogo","-NoProfile","-NonInteractive","-Command",script)
 cmd.SysProcAttr=&syscall.SysProcAttr{HideWindow:true,CreationFlags:0x08000000}
 return cmd.Output()
}
