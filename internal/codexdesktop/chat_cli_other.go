//go:build !windows

package codexdesktop

import "context"

// ChatListCLI uses the same registered desktop application as the handoff.
func ChatListCLI(ctx context.Context) (string, error) {
	return BundledCLI(ctx)
}
