//go:build !windows

package desktop

func trimApplicationWorkingSets() (int, error) {
	// Windows working-set trimming is not available on other platforms.
	return 0, nil
}
