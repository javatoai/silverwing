//go:build windows

package main

import "silverwing-go/internal/codexdesktop"

func runCodexDesktopHelper(args []string) (bool, error) {
	return codexdesktop.HandlePackagedLaunch(args)
}
