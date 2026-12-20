package supervision

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"silverwing-go/internal/storage"
)

func TestSetHooksPreservesExistingConfiguration(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "Silverwing & O'Brien $", "silverwing.exe")
	path := filepath.Join(home, "hooks.json")
	original := []byte(`{
		"description": "user settings",
		"futureSetting": {"integer": 9007199254740993},
		"hooks": {
			"Stop": [{"matcher":"","customGroup":{"future":true},"hooks":[{"type":"command","command":"echo mine","customHandler":17}]}],
			"FutureEvent": [42]
		}
	}`)
	writeHookFixture(t, path, original)
	config := filepath.Join(home, "config.toml")
	writeHookFixture(t, config, []byte("# User settings\n"))

	if err := SetHooks(home, exe, true); err != nil {
		t.Fatal(err)
	}
	if !HooksInstalled(home, exe) {
		t.Fatal("expected the five managed hooks")
	}
	installed := readHookFixture(t, path)
	groups := readHookEvents(t, installed.data)
	for event, seconds := range map[string]int{"UserPromptSubmit": 6, "PreToolUse": 2, "PostToolUse": 2, "Stop": 35, "Interrupt": 1} {
		var eventGroups []struct {
			Hooks []commandHookDefinition
		}
		if err := json.Unmarshal(groups[event], &eventGroups); err != nil || len(eventGroups) == 0 {
			t.Fatalf("%s: missing group: %v", event, err)
		}
		last := eventGroups[len(eventGroups)-1].Hooks
		if len(last) != 1 || last[0].Timeout != seconds || last[0].Type != "command" {
			t.Fatalf("%s: unexpected handler: %+v", event, last)
		}
		if runtime.GOOS == "windows" {
			want := "& '" + strings.ReplaceAll(exe, "'", "''") + "' --codex-supervision-hook"
			if last[0].Command != want {
				t.Fatalf("invalid PowerShell command %q", last[0].Command)
			}
		}
	}
	if err := SetHooks(home, exe, true); err != nil {
		t.Fatal(err)
	}
	again := readHookFixture(t, path)
	if !os.SameFile(installed.info, again.info) || !bytes.Equal(installed.data, again.data) {
		t.Fatal("unchanged installation rewrote hooks.json")
	}

	if err := SetHooks(home, exe, false); err != nil {
		t.Fatal(err)
	}
	if HooksInstalled(home, exe) {
		t.Fatal("managed hooks still reported installed after removal")
	}
	final := readHookFixture(t, path).data
	for _, retained := range []string{`"integer": 9007199254740993`, `"future": true`, `"customHandler": 17`, `"command": "echo mine"`, `"FutureEvent"`} {
		if !bytes.Contains(final, []byte(retained)) {
			t.Fatalf("user content %s changed: %s", retained, final)
		}
	}
	if bytes.Contains(final, []byte("--codex-supervision-hook")) {
		t.Fatalf("managed command was retained: %s", final)
	}
	if got, err := os.ReadFile(config); err != nil || string(got) != "# User settings\n" {
		t.Fatalf("config.toml changed: %q, %v", got, err)
	}
}

func TestSetHooksPreservesUserEditsAndGroupPositions(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "silverwing.exe")
	path := filepath.Join(home, "hooks.json")
	if err := SetHooks(home, exe, true); err != nil {
		t.Fatal(err)
	}
	current := readHookFixture(t, path).data
	events := readHookEvents(t, current)

	var stopGroups []struct {
		Hooks []hookObject `json:"hooks"`
	}
	if err := json.Unmarshal(events["Stop"], &stopGroups); err != nil {
		t.Fatal(err)
	}
	stopGroups[0].Hooks[0]["timeout"] = json.RawMessage("39")
	events["Stop"] = mustMarshalHookFixture(t, stopGroups)
	userGroup := json.RawMessage(`{"matcher":"Bash","hooks":[{"type":"command","command":"echo remains trusted"}]}`)
	var toolGroups []json.RawMessage
	if err := json.Unmarshal(events["PostToolUse"], &toolGroups); err != nil {
		t.Fatal(err)
	}
	var err error
	events["PostToolUse"], err = json.Marshal(append(toolGroups, userGroup))
	if err != nil {
		t.Fatal(err)
	}
	edited := mustMarshalHookFixture(t, hookObject{"hooks": mustMarshalHookFixture(t, events)})
	writeHookFixture(t, path, edited)

	if err := SetHooks(home, exe, true); err == nil {
		t.Fatal("enabling after a user edit should report the conflict")
	}
	if !bytes.Equal(readHookFixture(t, path).data, edited) {
		t.Fatal("attempted reinstallation changed the edited file")
	}
	if err := SetHooks(home, exe, false); err != nil {
		t.Fatal(err)
	}
	final := readHookEvents(t, readHookFixture(t, path).data)
	if !bytes.Contains(final["Stop"], []byte(`"timeout": 39`)) {
		t.Fatalf("edited Stop was removed: %s", final["Stop"])
	}
	if err := json.Unmarshal(final["PostToolUse"], &toolGroups); err != nil || len(toolGroups) != 2 {
		t.Fatalf("later group's index changed: %s (%v)", final["PostToolUse"], err)
	}
	if !bytes.Contains(toolGroups[1], []byte("echo remains trusted")) || bytes.Contains(toolGroups[0], []byte("--codex-supervision-hook")) {
		t.Fatalf("user tool hook changed: %s", final["PostToolUse"])
	}
}

func TestSetHooksRejectsInvalidOrBusyConfigWithoutReplacingIt(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "silverwing.exe")
	path := filepath.Join(home, "hooks.json")
	for _, malformed := range []string{"", `{"hooks":{},"hooks":{"Stop":[]}}`, `{"hooks":{"Stop":{}}}`} {
		writeHookFixture(t, path, []byte(malformed))
		if err := SetHooks(home, exe, true); err == nil {
			t.Fatalf("accepted invalid hooks config %q", malformed)
		}
		if !bytes.Equal(readHookFixture(t, path).data, []byte(malformed)) {
			t.Fatalf("changed invalid hooks config %q", malformed)
		}
	}

	existing := []byte(`{"hooks":{}}`)
	writeHookFixture(t, path, existing)
	release, err := storage.AcquireLock(filepath.Join(home, ".silverwing-hooks.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := SetHooks(home, exe, true); !errors.Is(err, storage.ErrLockBusy) {
		t.Fatalf("expected lock busy, got %v", err)
	}
	if !bytes.Equal(readHookFixture(t, path).data, existing) {
		t.Fatal("replaced hooks while another writer owned the lock")
	}
}

func TestWriteHooksPreservesConcurrentExternalEdit(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "hooks.json")
	writeHookFixture(t, path, []byte(`{"hooks":{}}`))
	before := readHookFixture(t, path)
	edit := []byte(`{"description":"updated while Silverwing was staging","hooks":{}}`)
	writeHookFixture(t, path, edit)
	if err := writeHooksIfUnchanged(path, before, []byte(`{"hooks":{"Stop":[]}}`)); err == nil {
		t.Fatal("replaced a concurrently edited file")
	}
	if got := readHookFixture(t, path).data; !bytes.Equal(got, edit) {
		t.Fatalf("concurrent edit was lost: %s", got)
	}
	if matches, err := filepath.Glob(filepath.Join(home, ".silverwing-hooks-*.tmp")); err != nil || len(matches) != 0 {
		t.Fatalf("staging file was left behind: %v, %v", matches, err)
	}
}

func TestPublishHooksFileLeavesConcurrentlyCreatedTargetIntact(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(home, "staged.json")
	target := filepath.Join(home, "hooks.json")
	writeHookFixture(t, source, []byte(`{"hooks":{"Stop":[]}}`))
	user := []byte(`{"description":"created by the user","hooks":{}}`)
	writeHookFixture(t, target, user)
	if err := publishHooksFile(source, target, false); err == nil {
		t.Fatal("install clobbered a concurrently created hooks file")
	}
	if got := readHookFixture(t, target).data; !bytes.Equal(got, user) {
		t.Fatalf("concurrently created file was overwritten: %s", got)
	}
}

func TestHooksDisabledWithMissingHomeLeavesItMissing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "missing Codex home")
	exe := filepath.Join(home, "silverwing.exe")
	if HooksInstalled(home, exe) {
		t.Fatal("unexpected installation on a missing Codex home")
	}
	if err := SetHooks(home, exe, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabling created the Codex home: %v", err)
	}
}

func writeHookFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readHookFixture(t *testing.T, path string) hooksFileSnapshot {
	t.Helper()
	snapshot, err := readHooksFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func readHookEvents(t *testing.T, data []byte) hookObject {
	t.Helper()
	var config struct {
		Hooks hookObject
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	return config.Hooks
}

func mustMarshalHookFixture(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
