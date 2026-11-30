//go:build !windows

package tft

import ("context";"errors")
func captureTFTScreen(context.Context,TFTCaptureRegion,string) error { return errors.New("TFT F1 截图目前仅支持 Windows") }
func startTFTF1Hotkey(context.Context,func()) {}
