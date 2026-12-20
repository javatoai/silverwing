//go:build windows

package main

import "silverwing-go/internal/codexdesktop"

func runCodexDesktopHelper(args []string) (bool, error) {
	if handled, err := codexdesktop.HandleWindowsDesktopRelay(args); handled {
		return true, err
	}
	return codexdesktop.HandlePackagedLaunch(args)
}
