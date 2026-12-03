//go:build !windows

package main

func runCodexDesktopHelper([]string) (bool, error) { return false, nil }
