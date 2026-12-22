//go:build !windows

package streamcapture

import (
	"context"
	"errors"
)

func Capture(context.Context) (StreamInfo, error) {
	return StreamInfo{}, errors.New("快手推流码捕获目前仅支持 Windows")
}

func Watch(context.Context, func(StreamInfo)) error {
	return errors.New("快手推流码捕获目前仅支持 Windows")
}
