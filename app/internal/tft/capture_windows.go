//go:build windows

package tft

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	tftUser32 = syscall.NewLazyDLL("user32.dll")
	tftGDI32 = syscall.NewLazyDLL("gdi32.dll")
	tftGetSystemMetrics = tftUser32.NewProc("GetSystemMetrics")
	tftGetForegroundWindow = tftUser32.NewProc("GetForegroundWindow")
	tftShowWindow = tftUser32.NewProc("ShowWindow")
	tftSetForegroundWindow = tftUser32.NewProc("SetForegroundWindow")
	tftGetWindowThreadProcessID = tftUser32.NewProc("GetWindowThreadProcessId")
	tftGetDC = tftUser32.NewProc("GetDC")
	tftReleaseDC = tftUser32.NewProc("ReleaseDC")
	tftCreateCompatibleDC = tftGDI32.NewProc("CreateCompatibleDC")
	tftDeleteDC = tftGDI32.NewProc("DeleteDC")
	tftCreateCompatibleBitmap = tftGDI32.NewProc("CreateCompatibleBitmap")
	tftDeleteObject = tftGDI32.NewProc("DeleteObject")
	tftSelectObject = tftGDI32.NewProc("SelectObject")
	tftBitBlt = tftGDI32.NewProc("BitBlt")
	tftGetDIBits = tftGDI32.NewProc("GetDIBits")
)

const (
	tftSRCCOPY = 0x00CC0020 | 0x40000000
	tftDIBRGBColors = 0
	tftBI_RGB = 0
)

type tftBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type tftBitmapInfo struct {
	Header tftBitmapInfoHeader
	Colors [1]uint32
}

func captureTFTScreen(ctx context.Context, region TFTCaptureRegion, path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ctx.Err(); err != nil { return err }
	if region.Width <= 0 || region.Height <= 0 || region.Width > 8192 || region.Height > 8192 || int64(region.Width)*int64(region.Height) > 64*1024*1024 {
		return fmt.Errorf("TFT 截图区域尺寸无效: %dx%d", region.Width, region.Height)
	}
	screenDC, _, _ := tftGetDC.Call(0)
	if screenDC == 0 { return errors.New("获取 Windows 屏幕设备上下文失败") }
	defer tftReleaseDC.Call(0, screenDC)

	memoryDC, _, _ := tftCreateCompatibleDC.Call(screenDC)
	if memoryDC == 0 { return errors.New("创建 TFT 截图内存设备上下文失败") }
	defer tftDeleteDC.Call(memoryDC)

	bitmap, _, _ := tftCreateCompatibleBitmap.Call(screenDC, uintptr(region.Width), uintptr(region.Height))
	if bitmap == 0 { return errors.New("创建 TFT 截图位图失败") }
	defer tftDeleteObject.Call(bitmap)

	previous, _, _ := tftSelectObject.Call(memoryDC, bitmap)
	if previous == 0 || previous == ^uintptr(0) { return errors.New("选择 TFT 截图位图失败") }
	selected := true
	defer func() { if selected { tftSelectObject.Call(memoryDC, previous) } }()

	if err := ctx.Err(); err != nil { return err }
	copied, _, _ := tftBitBlt.Call(memoryDC, 0, 0, uintptr(region.Width), uintptr(region.Height), screenDC, uintptr(region.X), uintptr(region.Y), tftSRCCOPY)
	if copied == 0 { return errors.New("BitBlt 复制 TFT 屏幕区域失败") }

	info := tftBitmapInfo{Header: tftBitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(tftBitmapInfoHeader{})),
		Width: int32(region.Width),
		Height: -int32(region.Height), // top-down DIB
		Planes: 1,
		BitCount: 32,
		Compression: tftBI_RGB,
	}}
	// GetDIBits requires the bitmap to be deselected from every device context.
	tftSelectObject.Call(memoryDC, previous)
	selected = false
	pixels := make([]byte, region.Width*region.Height*4)
	scanLines, _, _ := tftGetDIBits.Call(memoryDC, bitmap, 0, uintptr(region.Height), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), tftDIBRGBColors)
	runtime.KeepAlive(pixels)
	if scanLines != uintptr(region.Height) { return fmt.Errorf("读取 TFT 截图像素失败: 仅获取 %d/%d 行", scanLines, region.Height) }

	rgba := image.NewRGBA(image.Rect(0, 0, region.Width, region.Height))
	for i := 0; i < len(pixels); i += 4 {
		rgba.Pix[i+0] = pixels[i+2]
		rgba.Pix[i+1] = pixels[i+1]
		rgba.Pix[i+2] = pixels[i+0]
		rgba.Pix[i+3] = 0xff
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil { return fmt.Errorf("创建 TFT PNG 文件失败: %w", err) }
	encodeErr := png.Encode(file, rgba)
	closeErr := file.Close()
	if encodeErr != nil { _ = os.Remove(path); return fmt.Errorf("编码 TFT PNG 失败: %w", encodeErr) }
	if closeErr != nil { _ = os.Remove(path); return fmt.Errorf("关闭 TFT PNG 文件失败: %w", closeErr) }
	return nil
}

func captureTFTScreenPreview(ctx context.Context) ([]byte, int, int, error) {
	widthValue, _, _ := tftGetSystemMetrics.Call(0)
	heightValue, _, _ := tftGetSystemMetrics.Call(1)
	width, height := int(widthValue), int(heightValue)
	if width < 80 || height < 80 || width > 8192 || height > 8192 || int64(width)*int64(height) > 64*1024*1024 {
		return nil, 0, 0, errors.New("无法获取主显示器分辨率")
	}
	window, _, _ := tftGetForegroundWindow.Call()
	var foregroundPID uint32
	if window != 0 { tftGetWindowThreadProcessID.Call(window, uintptr(unsafe.Pointer(&foregroundPID))) }
	if window != 0 && foregroundPID == uint32(os.Getpid()) {
		tftShowWindow.Call(window, 0)
		defer func() { tftShowWindow.Call(window, 5); tftSetForegroundWindow.Call(window) }()
		time.Sleep(350 * time.Millisecond)
	}
	temp, err := os.CreateTemp("", "my-livehub-tft-preview-*.png")
	if err != nil { return nil, 0, 0, err }
	path := temp.Name()
	if err := temp.Close(); err != nil { _ = os.Remove(path); return nil, 0, 0, err }
	defer os.Remove(path)
	if err := captureTFTScreen(ctx, TFTCaptureRegion{X: 0, Y: 0, Width: width, Height: height}, path); err != nil {
		return nil, 0, 0, err
	}
	data, err := os.ReadFile(path)
	if err != nil { return nil, 0, 0, err }
	return data, width, height, nil
}
