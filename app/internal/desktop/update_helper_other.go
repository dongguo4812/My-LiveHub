//go:build !windows

package desktop

import (
	"errors"
	"os/exec"
	"time"
)

func waitForUpdateProcess(pid int, timeout time.Duration) error { return errors.New("自动更新仅支持 Windows") }
func configureUpdateProcess(command *exec.Cmd) error { return nil }
func replaceUpdateFile(source,destination string) error { return errors.New("自动更新仅支持 Windows") }
func startUpdatedApplication(executable string) error { return errors.New("自动更新仅支持 Windows") }
func launchUpdateHelper(taskPath string) error { return errors.New("自动更新仅支持 Windows") }
func scheduleUpdateHelperRemoval() {}

func runInstallerPackage(string, string) error { return errors.New("自动更新仅支持 Windows") }
