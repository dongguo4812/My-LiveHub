//go:build !windows

package desktop

import (
	"errors"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func collectMemoryInvestigationProcesses(_ *application.App, _ time.Time) ([]MemoryInvestigationProcess, []MemoryInvestigationEnvironmentEvidence, error) {
	return nil, nil, errors.New("逐 WebView2 进程调查目前仅支持 Windows")
}
