//go:build !windows

package supervision

import "context"

func probeHarness(context.Context) (string, string, bool) { return "", "", false }

func reviewWithHarness(_ context.Context, _ reviewerMessages) ([]byte, error) {
	return nil, errReviewerHarnessUnavailable
}
