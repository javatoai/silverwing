package storage

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"silverwing-go/internal/domain"
)

func TestWorkspaceToolDefaultsPreserveExplicitChoices(t *testing.T) {
	store := NewConfigStore(NewPaths(t.TempDir()))
	config, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(config.DefaultWorkspaceToolIDs, []string{"codex"}) {
		t.Fatal(config.DefaultWorkspaceToolIDs)
	}
	for _, tc := range []struct {
		name string
		raw  string
		want []string
	}{
		{"missing", "", []string{"codex"}},
		{"codex", `["codex"]`, []string{"codex"}},
		{"cursor-only", `["cursor"]`, []string{}},
		{"legacy-and-other", `["custom","cursor","codex"]`, []string{"custom", "codex"}},
		{"none", `[]`, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editConfigObject(t, store, "tools.json", func(fields map[string]json.RawMessage) {
				if tc.raw == "" {
					delete(fields, "defaultWorkspaceToolIds")
				} else {
					fields["defaultWorkspaceToolIds"] = json.RawMessage(tc.raw)
				}
			})
			reopened, err := store.Load()
			if err != nil || reopened.DefaultWorkspaceToolIDs == nil || !slices.Equal(reopened.DefaultWorkspaceToolIDs, tc.want) {
				t.Fatalf("load tool selection: %v %v", reopened.DefaultWorkspaceToolIDs, err)
			}
			export := filepath.Join(t.TempDir(), "tools.zip")
			if _, err := store.ExportTo(export); err != nil {
				t.Fatal(err)
			}
			target := NewConfigStore(NewPaths(t.TempDir()))
			imported, err := target.ImportFrom(export)
			if err != nil || imported.DefaultWorkspaceToolIDs == nil || !slices.Equal(imported.DefaultWorkspaceToolIDs, tc.want) {
				t.Fatalf("import tool selection: %v %v", imported.DefaultWorkspaceToolIDs, err)
			}
			imported.DefaultWorkspaceToolIDs = []string{"different", " Cursor "}
			if err := target.Save(imported); err != nil {
				t.Fatal(err)
			}
			assertConfigJSON(t, readConfigObject(t, target, "tools.json")["defaultWorkspaceToolIds"], `["different"]`)
			restored, err := target.ImportFrom(export)
			if err != nil || restored.DefaultWorkspaceToolIDs == nil || !slices.Equal(restored.DefaultWorkspaceToolIDs, tc.want) {
				t.Fatalf("restore tool selection: %v %v", restored.DefaultWorkspaceToolIDs, err)
			}
		})
	}
}

func TestWorktreeApprovalDefaultsToManualAndFollowsProfile(t *testing.T) {
	paths := NewPaths(t.TempDir())
	store := NewConfigStore(paths)
	cfg, err := store.Load()
	if err != nil || cfg.WorktreeAutoApprove || cfg.WorktreeAutoReuse {
		t.Fatalf("new profile must require confirmation: %v", err)
	}
	for _, mode := range [][2]bool{{true, false}, {true, true}, {false, true}} {
		cfg.WorktreeAutoApprove, cfg.WorktreeAutoReuse = mode[0], mode[1]
		if err := store.Save(cfg); err != nil {
			t.Fatal(err)
		}
		reopened, err := NewConfigStore(paths).LoadForPreview(t.Context())
		if err != nil || reopened.WorktreeAutoApprove != mode[0] || reopened.WorktreeAutoReuse != mode[1] {
			t.Fatalf("CLI read after saving %v: got %t, %t, %v", mode, reopened.WorktreeAutoApprove, reopened.WorktreeAutoReuse, err)
		}
	}
	editConfigObject(t, store, "tools.json", func(fields map[string]json.RawMessage) {
		delete(fields, "worktreeAutoApprove")
		delete(fields, "worktreeAutoReuse")
	})
	legacy, err := store.LoadForPreview(t.Context())
	if err != nil || legacy.WorktreeAutoApprove || legacy.WorktreeAutoReuse {
		t.Fatalf("older profile must require confirmation: %v", err)
	}
}

func TestCodexFirstMessageSettingsRoundTrip(t *testing.T) {
	store := NewConfigStore(NewPaths(t.TempDir()))
	config, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !config.CodexAutoSendFirstMessage || config.EffectiveCodexFirstMessage() != domain.DefaultCodexFirstMessage {
		t.Fatal("new configuration did not default to automatic first message")
	}
	editConfigObject(t, store, "tools.json", func(fields map[string]json.RawMessage) {
		delete(fields, "codexAutoSendFirstMessage")
		delete(fields, "codexFirstMessage")
	})
	config, err = store.Load()
	if err != nil || !config.CodexAutoSendFirstMessage || config.EffectiveCodexFirstMessage() != domain.DefaultCodexFirstMessage {
		t.Fatalf("older configuration did not inherit first message defaults: %v", err)
	}
	config.CodexFirstMessage = " \t\n "
	if config.EffectiveCodexFirstMessage() != domain.DefaultCodexFirstMessage {
		t.Fatal("whitespace-only message did not fall back to the default")
	}
	const customMessage = "  核对需求。\n请列出待确认事项。\n"
	config.CodexAutoSendFirstMessage = false
	config.CodexFirstMessage = customMessage
	config.DefaultWorkspaceToolIDs = []string{}
	if err := store.Save(config); err != nil {
		t.Fatal(err)
	}
	fields := readConfigObject(t, store, "tools.json")
	assertConfigJSON(t, fields["codexAutoSendFirstMessage"], "false")
	encodedMessage, err := json.Marshal(customMessage)
	if err != nil {
		t.Fatal(err)
	}
	assertConfigJSON(t, fields["codexFirstMessage"], string(encodedMessage))

	export := filepath.Join(t.TempDir(), "tools.zip")
	if _, err := store.ExportTo(export); err != nil {
		t.Fatal(err)
	}
	imported, err := NewConfigStore(NewPaths(t.TempDir())).ImportFrom(export)
	if err != nil || imported.CodexAutoSendFirstMessage || imported.EffectiveCodexFirstMessage() != customMessage || len(imported.DefaultWorkspaceToolIDs) != 0 {
		t.Fatalf("backup did not preserve the explicit settings: %v", err)
	}
}

func TestCodexNewTaskTrustSettingsRoundTrip(t *testing.T) {
	const key = "codexAutoTrustNewTaskFolder"
	paths := NewPaths(t.TempDir())
	paths.ProfileID = "source"
	store := NewConfigStore(paths)
	config, err := store.Load()
	if err != nil || !config.CodexAutoTrustNewTaskFolder {
		t.Fatalf("fresh profile trust = %t, error = %v", config.CodexAutoTrustNewTaskFolder, err)
	}
	assertConfigJSON(t, readConfigObject(t, store, "tools.json")[key], "true")
	editConfigObject(t, store, "tools.json", func(fields map[string]json.RawMessage) { delete(fields, key) })
	config, err = store.Load()
	if err != nil || !config.CodexAutoTrustNewTaskFolder {
		t.Fatalf("legacy profile trust = %t, error = %v", config.CodexAutoTrustNewTaskFolder, err)
	}
	legacyExport := exportConfigFixture(t, store)
	config.CodexAutoTrustNewTaskFolder = false
	if err := store.Save(config); err != nil {
		t.Fatal(err)
	}
	assertConfigJSON(t, readConfigObject(t, store, "tools.json")[key], "false")
	loaded, err := store.Load()
	if err != nil || loaded.CodexAutoTrustNewTaskFolder || !loaded.CodexAutoSendFirstMessage {
		t.Fatalf("reload did not preserve the independent switches: trust = %t, auto-send = %t, error = %v", loaded.CodexAutoTrustNewTaskFolder, loaded.CodexAutoSendFirstMessage, err)
	}
	targetPaths := NewPaths(t.TempDir())
	targetPaths.ProfileID = "target"
	target := NewConfigStore(targetPaths)
	imported, err := target.ImportFrom(exportConfigFixture(t, store))
	if err != nil || imported.CodexAutoTrustNewTaskFolder || !imported.CodexAutoSendFirstMessage {
		t.Fatalf("import did not preserve explicit opt-out: trust = %t, auto-send = %t, error = %v", imported.CodexAutoTrustNewTaskFolder, imported.CodexAutoSendFirstMessage, err)
	}
	imported, err = target.ImportFrom(legacyExport)
	if err != nil || !imported.CodexAutoTrustNewTaskFolder {
		t.Fatalf("legacy import trust = %t, error = %v", imported.CodexAutoTrustNewTaskFolder, err)
	}
}
