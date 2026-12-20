package main

import (
	"context"

	"silverwing-go/internal/application"
	"silverwing-go/internal/profilelaunch"
)

// Parse and validate flags before resolving the directory, so help, invalid
// requests and canceled commands do not open a profile.
func openCommands(ctx context.Context, directories profilelaunch.DirectoryFlags) (application.Commands, int, error) {
	if err := ctx.Err(); err != nil {
		return application.Commands{}, exitError, err
	}
	home, err := directories.Resolve()
	if err != nil {
		code := exitError
		if directories.Explicit() {
			code = exitUsage
		}
		return application.Commands{}, code, err
	}
	commands, err := application.OpenCommands(home)
	if err != nil {
		return application.Commands{}, exitError, err
	}
	return commands, 0, nil
}
