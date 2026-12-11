//go:build !windows

package mv

import "errors"

func protectCredential([]byte) ([]byte, error) {
	return nil, errors.New("MV credential storage is supported only on Windows")
}

func unprotectCredential([]byte) ([]byte, error) {
	return nil, errors.New("MV credential storage is supported only on Windows")
}
