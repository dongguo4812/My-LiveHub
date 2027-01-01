//go:build !windows

package desktop

import "errors"

func readWebView2ProcessSnapshots() ([]WebView2ProcessSnapshot, error) {
	return nil, errors.New("WebView2 process enumeration is only implemented on Windows")
}

func readProcessMemorySnapshot() (ProcessMemorySnapshot, error) {
	return ProcessMemorySnapshot{}, errors.New("process memory sampling is only implemented on Windows")
}
