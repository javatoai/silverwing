//go:build !windows && !darwin

package codexdesktop

import "context"

type unsupportedPlatform struct{}

func NewPlatform() Platform { return unsupportedPlatform{} }

func discoverBundledCLI(context.Context) (string, error) { return "", ErrUnsupported }

func (unsupportedPlatform) Discover(context.Context) (AppIdentity, error) {
	return AppIdentity{}, ErrUnsupported
}

func (unsupportedPlatform) Find(context.Context, AppIdentity) ([]ProcessHandle, error) {
	return nil, ErrUnsupported
}

func (unsupportedPlatform) Start(context.Context, LaunchSpec) error { return ErrUnsupported }
func (unsupportedPlatform) Stop(context.Context, AppIdentity, []ProcessHandle) error {
	return ErrUnsupported
}
