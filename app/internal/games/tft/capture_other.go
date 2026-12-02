//go:build !windows

package tft

import (
	"context"
	"errors"
)

func captureTFTScreenPreview(context.Context) ([]byte, int, int, error) {
	return nil, 0, 0, errors.New("TFT 屏幕预览目前仅支持 Windows")
}
