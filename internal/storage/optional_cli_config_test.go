package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"silverwing-go/internal/domain"
)

func TestOptionalCLIConfigPreservesLegacyPathsAndExplicitSettings(t *testing.T) {
	paths := NewPaths(t.TempDir())
	store := NewConfigStore(paths)
	cfg, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"lark", "genbu"} {
		if cfg.OptionalCLIEnabled(tool) || cfg.OptionalCLIPath(tool) != "" {
			t.Fatalf("fresh config enables %s", tool)
		}
	}

	shardPath := filepath.Join(paths.Config, "integrations.json")
	data, err := os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	legacyFields := map[string]json.RawMessage{
		"genbuExecutablePath":          json.RawMessage(`"genbu-fixture"`),
		"genbuExecutableAutoDetected":  json.RawMessage(`true`),
		"dragonExecutablePath":         json.RawMessage(`"dragon-fixture"`),
		"dragonExecutableAutoDetected": json.RawMessage(`true`),
	}
	for key, raw := range legacyFields {
		if _, ok := fields[key]; ok {
			t.Fatalf("fresh configuration persisted retired key %s", key)
		}
		fields[key] = raw
	}
	// Include a retired switch alongside an unknown extension.
	fields["larkExecutablePath"] = json.RawMessage(`"  lark-fixture  "`)
	fields["optionalCLIs"] = json.RawMessage(`{"dragon":true,"future":true}`)
	data, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shardPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := NewConfigStore(paths).Load()
	if err != nil {
		t.Fatal(err)
	}
	if legacy.OptionalCLIs != (domain.OptionalCLISettings{}) || !legacy.OptionalCLIEnabled("lark") || legacy.OptionalCLIPath("lark") != "lark-fixture" || legacy.OptionalCLIEnabled("genbu") {
		t.Fatalf("legacy config lost the path-based defaults: %#v", legacy.OptionalCLIs)
	}
	archive := filepath.Join(t.TempDir(), "legacy-config.zip")
	if _, err := store.ExportTo(archive); err != nil {
		t.Fatal(err)
	}
	imported, err := NewConfigStore(NewPaths(t.TempDir())).ImportFrom(archive)
	if err != nil {
		t.Fatal(err)
	}
	if imported.OptionalCLIPath("genbu") != "" {
		t.Fatal("legacy archive lost stored values or activated a retired executable")
	}

	disabled := false
	legacy.OptionalCLIs.Lark = &disabled
	if err := store.Save(legacy); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted map[string]json.RawMessage
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatal(err)
	}
	var switches map[string]json.RawMessage
	if err := json.Unmarshal(persisted["optionalCLIs"], &switches); err != nil {
		t.Fatal(err)
	}
	if persisted["dragonExecutablePath"] != nil || persisted["dragonExecutableAutoDetected"] != nil ||
		switches["dragon"] != nil || string(switches["future"]) != "true" {
		t.Fatal("retired keys survived or the unknown extension was lost")
	}
	saved, err := NewConfigStore(paths).Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.OptionalCLIEnabled("lark") || saved.OptionalCLIPath("lark") != "lark-fixture" || saved.OptionalCLIs.Lark == nil || saved.OptionalCLIEnabled("codex") {
		t.Fatalf("roundtrip altered optional CLI settings: %#v", saved.OptionalCLIs)
	}
}

func TestRetiredServiceSettingsOnImport(t *testing.T) {
	files, err := importedConfigFiles(decodedConfig{Files: map[string][]byte{
		"workspace.json": []byte("{}"), "integrations.json": []byte("{}"),
		"services.json": []byte(`{"schema":1,"services":[{"id":"example","genbuProbeEnabled":true,"genbuServiceName":"old","future":42,"productionMergeMode":"ff-only"}]}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if !equalConfigJSON(files["services.json"], []byte(`{"schema":1,"services":[{"id":"example","future":42,"productionMergeMode":"ff-only"}]}`)) {
		t.Fatal(string(files["services.json"]))
	}
}
