//go:build windows

package tft

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

var tftUser32 = syscall.NewLazyDLL("user32.dll")
var tftGetAsyncKeyState = tftUser32.NewProc("GetAsyncKeyState")
func captureTFTScreen(ctx context.Context, region TFTCaptureRegion, path string) error {
	script := "Add-Type -AssemblyName System.Drawing; $b=New-Object System.Drawing.Bitmap("+strconv.Itoa(region.Width)+","+strconv.Itoa(region.Height)+"); $g=[System.Drawing.Graphics]::FromImage($b); try { $g.CopyFromScreen("+strconv.Itoa(region.X)+","+strconv.Itoa(region.Y)+",0,0,$b.Size); $b.Save($args[0],[System.Drawing.Imaging.ImageFormat]::Png) } finally { $g.Dispose(); $b.Dispose() }"
	cmd:=exec.CommandContext(ctx,"powershell.exe","-NoProfile","-NonInteractive","-ExecutionPolicy","Bypass","-Command",script,path)
	if output,err:=cmd.CombinedOutput();err!=nil{return errors.New("TFT 屏幕截图失败: "+string(output)+": "+err.Error())};return nil
}
func startTFTF1Hotkey(ctx context.Context, trigger func()) {
	go func(){ ticker:=time.NewTicker(60*time.Millisecond);defer ticker.Stop();pressed:=false
		for { select { case <-ctx.Done():return; case <-ticker.C:
			value,_,_:=tftGetAsyncKeyState.Call(uintptr(0x70));down:=value&0x8000!=0
			if down && !pressed { go trigger() };pressed=down
		} }
	}()
}
