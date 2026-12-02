//go:build !windows

package lcu

import (
	"context"
	"errors"
)

func queryLeagueClientProcess(context.Context) ([]byte, error) {
	return nil, errors.New("LCU 进程凭据发现仅支持 Windows")
}
