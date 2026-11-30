//go:build !windows

package tft

import ("context";"errors")
func captureTFTScreenSelectionWindows(context.Context) (TFTCaptureRegion,string,error) { return TFTCaptureRegion{},"",errors.New("TFT F1 框选截图目前仅支持 Windows") }
func captureTFTScreen(context.Context,TFTCaptureRegion,string) error { return errors.New("TFT F1 截图目前仅支持 Windows") }
func startTFTF1Hotkey(context.Context,func()) {}

func captureTFTScreenPreview(context.Context) ([]byte, int, int, error) {
	return nil, 0, 0, errors.New("TFT 屏幕预览目前仅支持 Windows")
}
