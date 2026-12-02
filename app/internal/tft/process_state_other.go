//go:build !windows

package tft

import (
 "context"
 "errors"
)

func queryTFTProcessState(context.Context) ([]byte,error) { return nil, errors.New("TFT 游戏客户端检测仅支持 Windows") }
