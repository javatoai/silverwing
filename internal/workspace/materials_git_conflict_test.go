package workspace

import (
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func assertMaterialsGitConflict(t *testing.T, conflict *MaterialsGitConflict, kind, branch string, paths ...string) {
	t.Helper()
	if conflict == nil || conflict.Kind != kind || conflict.Branch != branch || !slices.Equal(conflict.Paths, paths) {
		t.Fatalf("conflict = %+v, want %s on %s with paths %q", conflict, kind, branch, paths)
	}
}

func TestMaterialsGitStatusReadsLegacyOverwriteConflict(t *testing.T) {
	paths := storage.NewPaths(t.TempDir())
	service := MaterialsGitSyncService{Paths: paths}
	scope := MaterialsGitScope{Home: paths.Home, URL: "https://example.invalid/task.git", Branch: "main", RepositoryRole: domain.TaskMaterialsRepositoryRole}
	scope.Root = domain.ManagedTaskMaterialsRoot(scope.Home, domain.MaterialsGitSyncSettings{RepositoryURL: scope.URL})
	diagnostic := strings.Join([]string{
		"Git 命令失败：git merge --no-edit refs/remotes/origin/main",
		"error: Your local changes to the following files would be overwritten by merge:",
		"\tknowledge/wiki/local notes.md",
		"\t" + `"knowledge/wiki/\350\265\204\346\226\231.md"`,
		"\t../outside.md",
		"\thttps://example.invalid/source.git",
		"Please commit your changes or stash them before you merge.",
		"Aborting",
		"\tignored diagnostic text",
	}, "\r\n")
	state := materialsGitBinding{
		MaterialsGitSyncStatus: MaterialsGitSyncStatus{Paused: true, Error: managedMaterialsGitMergeFailure + "：" + diagnostic},
		URL:                    scope.URL,
		Branch:                 scope.Branch,
	}
	if err := service.save(scope, state); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(scope)
	if err != nil || !status.Paused || status.Error != state.Error {
		t.Fatalf("reading the legacy status: %+v %v", status, err)
	}
	assertMaterialsGitConflict(t, status.Conflict, MaterialsGitConflictWouldOverwrite, "main", "knowledge/wiki/local notes.md", "knowledge/wiki/资料.md")

	state.Error = "读取远端失败：" + diagnostic
	if err := service.save(scope, state); err != nil {
		t.Fatal(err)
	}
	status, err = service.Status(scope)
	if err != nil || !status.Paused || status.Conflict != nil {
		t.Fatalf("a generic failure acquired conflict metadata: %+v %v", status, err)
	}
}
