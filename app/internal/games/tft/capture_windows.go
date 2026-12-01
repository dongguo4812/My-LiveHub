//go:build windows

package tft

import (
	"fmt"
	"image"
	_ "image/png"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var tftUser32 = syscall.NewLazyDLL("user32.dll")
func captureTFTScreen(ctx context.Context, region TFTCaptureRegion, path string) error {
	// CreateTemp leaves an empty file behind. Remove it before GDI+ saves the
	// PNG; saving over that pre-created file can produce an unreadable image
	// on some Windows/GDI+ combinations.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("准备 TFT 截图文件失败: %w", err)
	}
	script := "Add-Type -AssemblyName System.Drawing; $b=New-Object System.Drawing.Bitmap("+strconv.Itoa(region.Width)+","+strconv.Itoa(region.Height)+"); $g=[System.Drawing.Graphics]::FromImage($b); try { $g.CopyFromScreen("+strconv.Itoa(region.X)+","+strconv.Itoa(region.Y)+",0,0,$b.Size); $b.Save($args[0],[System.Drawing.Imaging.ImageFormat]::Png) } finally { $g.Dispose(); $b.Dispose() }"
	cmd:=exec.CommandContext(ctx,"powershell.exe","-NoProfile","-NonInteractive","-ExecutionPolicy","Bypass","-Command",script,path)
	if output,err:=cmd.CombinedOutput();err!=nil{return errors.New("TFT 屏幕截图失败: "+string(output)+": "+err.Error())}
	file, err := os.Open(path)
	if err != nil { return fmt.Errorf("TFT 截图文件未生成: %w", err) }
	config, _, decodeErr := image.DecodeConfig(file)
	_ = file.Close()
	if decodeErr != nil { return fmt.Errorf("TFT 截图文件不是有效 PNG: %w", decodeErr) }
	if config.Width != region.Width || config.Height != region.Height {
		return fmt.Errorf("TFT 截图尺寸异常: 实际 %dx%d，预期 %dx%d", config.Width, config.Height, region.Width, region.Height)
	}
	return nil
}
var tftGetSystemMetrics = tftUser32.NewProc("GetSystemMetrics")
var tftGetForegroundWindow = tftUser32.NewProc("GetForegroundWindow")
var tftShowWindow = tftUser32.NewProc("ShowWindow")
var tftSetForegroundWindow = tftUser32.NewProc("SetForegroundWindow")
var tftGetWindowThreadProcessID = tftUser32.NewProc("GetWindowThreadProcessId")

func captureTFTScreenPreview(ctx context.Context) ([]byte, int, int, error) {
	widthValue, _, _ := tftGetSystemMetrics.Call(0)
	heightValue, _, _ := tftGetSystemMetrics.Call(1)
	width, height := int(widthValue), int(heightValue)
	if width < 80 || height < 80 || width > 16384 || height > 16384 {
		return nil, 0, 0, errors.New("无法获取主显示器分辨率")
	}
	// Hide the active My-LiveHub window briefly so the preview contains the game
	// behind it rather than the TFT settings page itself.
	window, _, _ := tftGetForegroundWindow.Call()
	var foregroundPID uint32
	if window != 0 {
		tftGetWindowThreadProcessID.Call(window, uintptr(unsafe.Pointer(&foregroundPID)))
	}
	if window != 0 && foregroundPID == uint32(os.Getpid()) {
		tftShowWindow.Call(window, 0) // SW_HIDE
		defer func() {
			tftShowWindow.Call(window, 5) // SW_SHOW
			tftSetForegroundWindow.Call(window)
		}()
		time.Sleep(350 * time.Millisecond)
	}
	temp, err := os.CreateTemp("", "my-livehub-tft-preview-*.png")
	if err != nil { return nil, 0, 0, err }
	path := temp.Name()
	if err := temp.Close(); err != nil { _ = os.Remove(path); return nil, 0, 0, err }
	defer os.Remove(path)
	if err := captureTFTScreen(ctx, TFTCaptureRegion{X:0,Y:0,Width:width,Height:height}, path); err != nil {
		return nil, 0, 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil { return nil, 0, 0, err }
	return data, width, height, nil
}
