//go:build !windows

package main

func runCodexDesktopRelay([]string) (bool, error) {
	return false, nil
}
