//go:build !windows

package huya

import "errors"

func protect([]byte) ([]byte, error) { return nil, errors.New("Huya credential storage is supported only on Windows") }
func unprotect([]byte) ([]byte, error) { return nil, errors.New("Huya credential storage is supported only on Windows") }
