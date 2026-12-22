//go:build !windows

package kuaishou

import "errors"

func protect([]byte) ([]byte, error) { return nil, errors.New("Kuaishou credential storage is supported only on Windows") }
func unprotect([]byte) ([]byte, error) { return nil, errors.New("Kuaishou credential storage is supported only on Windows") }
