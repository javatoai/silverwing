package platform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func codexRPCProjectTrustFixture(mode, cwd, method string, id int, params map[string]any) {
	home, _ := os.UserHomeDir()
	home = filepath.Join(home, ".codex")
	path := filepath.Join(home, "config.toml")
	result := map[string]any{}
	output := json.NewEncoder(os.Stdout)
	switch method {
	case "initialize":
		if mode == "project-trust-wrong-home" {
			home = filepath.Join(home, "other-profile")
		}
		result["codexHome"] = home
	case "initialized":
		return
	case "config/read":
		config := map[string]any{"projects": map[string]any{}}
		projects := config["projects"].(map[string]any)
		projects[filepath.Join(filepath.Dir(cwd), "elsewhere")] = map[string]any{"trust_level": "untrusted"}
		exactReadback := params["includeLayers"] == false && mode != "project-trust-no-readback" && mode != "project-trust-windows-alias-only-readback"
		if exactReadback || mode == "project-trust-already-trusted" {
			projects[cwd] = map[string]any{"trust_level": "trusted"}
		}
		if mode == "project-trust-untrusted" {
			projects[cwd] = map[string]any{"trust_level": "untrusted"}
		}
		if mode == "project-trust-untrusted-parent" {
			projects[filepath.Dir(cwd)] = map[string]any{"trust_level": "untrusted"}
		}
		if mode == "project-trust-windows-trusted-alias" || mode == "project-trust-windows-alias-only-readback" {
			projects[codexProjectTrustPath(cwd)] = map[string]any{"trust_level": "trusted"}
		}
		if mode == "project-trust-windows-untrusted-alias" {
			projects[codexProjectTrustPath(cwd)] = map[string]any{"trust_level": "untrusted"}
		}
		result["config"] = config
		if params["includeLayers"] == true {
			layer := map[string]any{"name": map[string]any{"type": "user", "file": path}, "config": config, "version": "base-version"}
			if mode == "project-trust-no-version" {
				delete(layer, "version")
			}
			result["layers"] = []any{layer}
		}
	case "config/value/write":
		if mode == "project-trust-version-conflict" {
			_ = output.Encode(map[string]any{"id": id, "error": map[string]any{"code": -32600, "message": "Configuration was modified since last read"}})
			return
		}
		result = map[string]any{"status": "ok", "version": "new-version", "filePath": path}
	default:
		os.Exit(4)
	}
	_ = output.Encode(map[string]any{"id": id, "result": result})
}

func TestCodexProjectPretrustUsesExactVersionedDesktopConfig(t *testing.T) {
	for _, tc := range []struct {
		mode         string
		reads, edits int
		errorText    string
	}{
		{"eligible", 2, 1, ""},
		{"already-trusted", 1, 0, ""},
		{"untrusted", 1, 0, "设为不受信任"},
		{"untrusted-parent", 1, 0, "设为不受信任"},
		{"no-version", 1, 0, "用户配置版本"},
		{"wrong-home", 0, 0, "桌面端会话目录"},
		{"version-conflict", 1, 1, "配置已被其他程序修改"},
		{"no-readback", 2, 1, "未确认任务目录"},
		{"windows-trusted-alias", 2, 1, ""},
		{"windows-untrusted-alias", 1, 0, "设为不受信任"},
		{"windows-alias-only-readback", 2, 1, "未确认任务目录"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if strings.HasPrefix(tc.mode, "windows-") && runtime.GOOS != "windows" {
				t.Skip("Windows project path casing")
			}
			f := newCodexRPCFixture(t)
			if runtime.GOOS == "windows" {
				t.Setenv("USERPROFILE", f.root)
			} else {
				t.Setenv("HOME", f.root)
			}
			directoryName := `Trial.Ä Space`
			if runtime.GOOS != "windows" {
				directoryName += `\"`
			}
			cwd := filepath.Join(f.root, directoryName)
			if err := os.Mkdir(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.root, "mode"), []byte("project-trust-"+tc.mode), 0600); err != nil {
				t.Fatal(err)
			}
			err := f.service.pretrustCodexTaskProject(context.Background(), f.config, *f.config.CodexExecutablePath, cwd)
			if tc.errorText == "" && err != nil || tc.errorText != "" && (err == nil || !strings.Contains(err.Error(), tc.errorText)) {
				t.Fatalf("pretrust error = %v, expected %q", err, tc.errorText)
			}
			events := f.events(t)
			counts := codexRPCMethodCounts(events)
			if counts["config/read"] != tc.reads || counts["config/value/write"] != tc.edits {
				t.Fatalf("unexpected operations: %v", counts)
			}
			for _, event := range events {
				if event.Home != "" {
					t.Fatalf("project trust inherited an external CODEX_HOME: %q", event.Home)
				}
				if event.Method != "config/value/write" {
					continue
				}
				path := strings.ReplaceAll(cwd, `\`, `\\`)
				path = strings.ReplaceAll(path, `"`, `\"`)
				want := map[string]any{"keyPath": `projects."` + path + `".trust_level`, "expectedVersion": "base-version",
					"mergeStrategy": "replace", "value": "trusted", "filePath": filepath.Join(f.root, ".codex", "config.toml")}
				if !reflect.DeepEqual(event.Params, want) {
					t.Fatalf("write params = %#v, want %#v", event.Params, want)
				}
			}
		})
	}
}

func TestCodexProjectPretrustRequiresATaskDirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(root, "Task")
	if err := os.Mkdir(task, 0700); err != nil {
		t.Fatal(err)
	}
	if cwd, err := codexTaskProjectDirectory(&root, task); err != nil || cwd != task {
		t.Fatalf("task directory = %q, %v", cwd, err)
	}
	if runtime.GOOS == "windows" {
		for _, alias := range []string{filepath.Join(root, "task"), `\\?\` + task} {
			if cwd, err := codexTaskProjectDirectory(&root, alias); err != nil || cwd != task {
				t.Fatalf("task directory must use its filesystem spelling: %q, %v", cwd, err)
			}
		}
	}
	for _, directory := range []string{root, "relative", filepath.Join(root, "deleted"), t.TempDir()} {
		if _, err := codexTaskProjectDirectory(&root, directory); err == nil {
			t.Fatalf("accepted a directory outside the task scope: %q", directory)
		}
	}
	linked := filepath.Join(root, "linked-task")
	if err := os.Symlink(task, linked); err == nil {
		if _, err := codexTaskProjectDirectory(&root, linked); err == nil {
			t.Fatalf("accepted a symlink as a task directory: %q", linked)
		}
	}
}
