//go:build !windows

package streamcapture

import (
	"context"
	"errors"
)

func CaptureElevated(context.Context) (StreamInfo, error) {
	return StreamInfo{}, errors.New("管理员推流捕获仅支持 Windows")
}

func WatchElevated(context.Context, func(StreamInfo)) error {
	return errors.New("管理员推流监控仅支持 Windows")
}

func RunElevatedHelper([]string) int { return 2 }
