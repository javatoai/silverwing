package application

import (
	"fmt"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/process"
	"silverwing-go/internal/storage"
)

// Both entry points bind the same profile-scoped stores. Only the desktop
// initializes a missing profile and reconciles generated documents at startup.
func profilePaths(home string, identity func(string) (string, error)) (storage.Paths, error) {
	paths, _, err := applicationPaths(home)
	if err != nil {
		return storage.Paths{}, err
	}
	paths.ProfileID, err = identity(paths.Home)
	return paths, err
}

func OpenDesktop(home string) (*App, error) {
	paths, err := profilePaths(home, storage.LoadOrCreateProfileID)
	if err != nil {
		return nil, err
	}
	app := composeApp(paths, storage.NewProfileManifestStore(paths))
	app.Documents = documents.NewProfileService(paths)
	config, err := app.Config.Load()
	if err != nil {
		return nil, err
	}
	app.rebindProfileTaskDocuments(config)
	return app, nil
}

func openExistingProfile(home string) (*App, error) {
	paths, err := profilePaths(home, func(dir string) (string, error) {
		id, err := storage.ReadProfileID(dir)
		if err != nil {
			return "", fmt.Errorf("读取 Silverwing 数据目录的实例标识失败：%w", err)
		}
		return id, nil
	})
	if err != nil {
		return nil, err
	}
	// sw only needs the existing profile's stores and local Git/process runner.
	return &App{Paths: paths, Config: storage.NewConfigStore(paths),
		Manifests: storage.NewProfileManifestStore(paths), Runner: process.NewRunner()}, nil
}

// Compatibility constructors retain the initialization behavior of their
// callers, including document rebinding after moving a legacy Tag profile.
func New(home string) (*App, error)       { return OpenDesktop(home) }
func NewTagCLI(home string) (*App, error) { return OpenDesktop(home) }
