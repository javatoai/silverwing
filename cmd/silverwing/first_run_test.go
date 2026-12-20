package main

import (
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func TestNewProfileWelcomeOnlyOnNormalFirstLaunch(t *testing.T) {
	home := t.TempDir()
	for _, test := range []struct {
		page                        string
		explicit                    bool
		capture, updateHealth, want string
	}{
		{"tasks", false, "", "", "welcome"},
		{"tasks", true, "", "", "tasks"},
		{"settings", true, "", "", "settings"},
		{"tasks", false, "capture.png", "", "tasks"},
		{"tasks", false, "", "health", "tasks"},
	} {
		if got := initialDesktopPage(home, test.page, test.explicit, test.capture, test.updateHealth); got != test.want {
			t.Fatalf("initial page %+v: got %q", test, got)
		}
	}
	if _, err := storage.LoadOrCreateProfileID(home); err != nil {
		t.Fatal(err)
	}
	legacy := t.TempDir()
	if err := storage.NewConfigStore(storage.NewPaths(legacy)).Save(domain.DefaultAppConfig()); err != nil {
		t.Fatal(err)
	}
	for _, existing := range []string{home, legacy} {
		if got := initialDesktopPage(existing, "tasks", false, "", ""); got != "tasks" {
			t.Fatalf("intercepted an existing profile %s: %s", existing, got)
		}
		if got := initialDesktopPage(existing, "welcome", true, "", ""); got != "welcome" {
			t.Fatalf("existing profiles cannot reopen welcome: %s", got)
		}
	}
}
