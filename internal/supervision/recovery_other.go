//go:build !windows

package supervision

// Other platforms start at a new user event. Never store goals in plaintext.
func (*Service) saveActive()        {}
func (*Service) restoreActive(bool) {}
