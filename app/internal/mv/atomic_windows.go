//go:build windows

package mv

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func writeAtomically(destination string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(destination), ".mv-favorites-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary favorites file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write temporary favorites file: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync temporary favorites file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary favorites file: %w", err)
	}
	from, err := windows.UTF16PtrFromString(tempPath)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return fmt.Errorf("replace favorites file: %w", err)
	}
	_ = unsafe.Pointer(nil)
	return nil
}
