//go:build !windows

package tft

import "os"

func openTFTLogReadFile(path string) (*os.File,error) { return os.Open(path) }
