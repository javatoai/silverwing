//go:build !windows

package supervision

import "os"

func publishHooksFile(source, target string, replace bool) error {
	if replace {
		return os.Rename(source, target)
	}
	return os.Link(source, target)
}
