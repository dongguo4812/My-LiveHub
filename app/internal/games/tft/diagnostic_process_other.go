//go:build !windows

package tft

import (
	"context"
	"errors"
)

func queryTFTLeagueClientProcess(context.Context) ([]byte, error) {
	return nil, errors.New("LCU 进程凭据发现仅支持 Windows")
}
