package codexdesktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsHasLocalProjectPrefersSQLite(t *testing.T) {
	home := t.TempDir()
	primaryRoot := filepath.Join(home, "公交项目")
	secondaryRoot := filepath.Join(home, "second-repository")
	staleRoot := filepath.Join(home, "stale-project")
	legacy := map[string]map[string]localProject{
		"local-projects": {"stale": {RootPaths: []string{staleRoot}}},
	}
	snapshot, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex-global-state.json"), snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := HasLocalProject(t.Context(), home, staleRoot); err != nil || !found {
		t.Fatalf("JSON fallback found = %t, err = %v", found, err)
	}

	projects, err := json.Marshal(map[string]localProject{
		"active": {RootPaths: []string{primaryRoot, secondaryRoot}},
	})
	if err != nil {
		t.Fatal(err)
	}
	createWindowsLocalProjectRegistry(t, filepath.Join(home, ".codex-global-state.sqlite"), string(projects))

	for _, test := range []struct {
		name string
		cwd  string
		want bool
	}{
		{name: "SQLite primary root", cwd: primaryRoot, want: true},
		{name: "SQLite secondary root", cwd: secondaryRoot, want: true},
		{name: "Windows extended path", cwd: `\\?\` + primaryRoot, want: true},
		{name: "unregistered descendant", cwd: filepath.Join(primaryRoot, "child")},
		{name: "stale JSON root", cwd: staleRoot},
	} {
		t.Run(test.name, func(t *testing.T) {
			found, err := HasLocalProject(t.Context(), home, test.cwd)
			if err != nil || found != test.want {
				t.Fatalf("HasLocalProject(%q) = %t, %v; want %t, nil", test.cwd, found, err, test.want)
			}
		})
	}
}

func createWindowsLocalProjectRegistry(t *testing.T, path, projects string) {
	t.Helper()
	if err := projectSQLite.Load(); err != nil {
		t.Fatal(err)
	}
	filename, err := windows.BytePtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	const openReadWrite, openCreate = 2, 4
	var db uintptr
	status, _, _ := projectSQLiteOpen.Call(uintptr(unsafe.Pointer(filename)), uintptr(unsafe.Pointer(&db)), openReadWrite|openCreate, 0)
	if db != 0 {
		defer projectSQLiteClose.Call(db)
	}
	if status != 0 {
		t.Fatalf("sqlite3_open_v2 returned %d", status)
	}
	const createTable = `CREATE TABLE settings (scope TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY (scope, key));`
	query, err := windows.BytePtrFromString(createTable + ` INSERT INTO settings VALUES ('global', 'local-projects', '` + strings.ReplaceAll(projects, "'", "''") + `');`)
	if err != nil {
		t.Fatal(err)
	}
	exec := projectSQLite.NewProc("sqlite3_exec")
	status, _, _ = exec.Call(db, uintptr(unsafe.Pointer(query)), 0, 0, 0)
	if status != 0 {
		t.Fatalf("sqlite3_exec returned %d", status)
	}
}
