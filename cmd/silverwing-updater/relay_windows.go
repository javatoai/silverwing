//go:build windows

package main

import "silverwing-go/internal/codexdesktop"

func runCodexDesktopRelay(args []string) (bool, error) {
	return codexdesktop.HandleWindowsDesktopRelay(args)
}
