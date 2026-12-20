package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/materialbrowser"
)

func TestMaterialsBrowserIndependentTaskAndCheckoutWrites(t *testing.T) {
	for _, name := range []string{"guide.md", "guide.txt"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			taskPane, _, files := materialTextEditorFixture(t, map[string]string{name: "original task\n"})
			taskFile := files[name]
			backend, err := application.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := backend.Config.Load()
			if err != nil {
				t.Fatal(err)
			}
			cfg.ProjectInstructionsGitURL = "https://example.invalid/materials.git"
			syncEnabled := false
			cfg.ProjectInstructionsGitEnabled = &syncEnabled
			if err := backend.Config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			scope := application.ProjectInstructionsGitScope(backend.Paths.Home, cfg)
			write := func(path string, content []byte) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			binding, err := json.Marshal(map[string]string{"URL": scope.URL, "Branch": "main", "StatusURL": scope.URL})
			if err != nil {
				t.Fatal(err)
			}
			write(scope.Root+".json", binding)
			write(filepath.Join(scope.Root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"))
			path := filepath.Join(scope.Root, scope.Subdirectory, name)
			write(path, []byte("original project\n"))
			lifetime, stop := context.WithCancel(context.Background())
			view := &projectInstructionsView{scope: scope, ctx: lifetime, cancel: stop}
			view.port = newProjectMaterialsBackend(backend, scope, lifetime, nil)
			view.browser = taskPane.newProjectMaterialsBrowser(view)
			t.Cleanup(func() {
				view.stop()
				if err := view.drain(); err != nil {
					t.Error(err)
				}
			})
			project := view.browser
			project.materialsUnit.state.markdownAutosave.SetDebounce(time.Hour)
			src := project.currentMaterials()
			if src.ID == "" || src.OwnerPath != filepath.Dir(path) || project.documentAutosaveKeyForTask(taskPane.currentMaterials().ID, path) != "" {
				t.Fatalf("project accepted an unrelated task or root: %+v", src)
			}
			fileScope, valid := project.materialsFileScope(src.ID)
			if !valid {
				t.Fatal("project identity did not resolve")
			}
			read := func() (application.Action, application.ActionResult) {
				t.Helper()
				action := project.prepareMaterialsFileAction(application.Action{Kind: "document.read", TaskID: src.ID, Path: path}, fileScope)
				result, err := view.port.Dispatch(ctx, action)
				if err != nil {
					t.Fatal(err)
				}
				return action, result
			}
			action, result := read()
			project.materialsUnit.state.documentPath = path
			project.applyMaterialsActionResult(action, result)
			taskAction, taskResult := writableMarkdownReadFixture(taskPane, taskFile)
			taskPane.materialsUnit.state.documentPath = taskFile.Path
			taskPane.applyMaterialsActionResult(taskAction, taskResult)
			taskKey, projectKey := taskPane.documentAutosaveKey(taskFile.Path), project.documentAutosaveKey(path)
			if projectKey == "" || taskKey == "" || taskKey == projectKey {
				t.Fatal("editor keys not independent")
			}
			for _, edit := range []struct {
				pane      *app
				key, body string
			}{
				{taskPane, taskKey, "task edit\n"}, {project, projectKey, "project edit\n"},
			} {
				ref, ok := edit.pane.materialsUnit.documentSaveRef(edit.key)
				if !ok || !markdownSaveRefWritable(ref) {
					t.Fatalf("missing editable binding for %q: %+v", edit.body, ref)
				}
				engine := edit.pane.materialsUnit.state.markdownAutosave
				engine.Edit(edit.key, edit.body)
				if err := engine.FlushDrafts(ctx); err != nil {
					t.Fatal(err)
				}
			}
			_, draftRead := read()
			content := draftRead.Data.(documents.Content)
			if name == "guide.md" && (content.Draft == nil || content.Draft.Content != "project edit\n") ||
				name == "guide.txt" && (content.TextDraft == nil || content.TextDraft.Content != "project edit\n") {
				t.Fatalf("draft did not return to its checkout: %+v", content)
			}
			check := func(path, want string) {
				t.Helper()
				disk, err := os.ReadFile(path)
				if err != nil || string(disk) != want {
					t.Fatalf("unexpected %s: %q %v", path, disk, err)
				}
			}
			check(path, "original project\n")
			if failures := project.materialsUnit.state.markdownAutosave.Flush(ctx); len(failures) > 0 {
				t.Fatal(failures)
			}
			check(path, "project edit\n")
			check(taskFile.Path, "original task\n")
			if failures := taskPane.materialsUnit.state.markdownAutosave.Flush(ctx); len(failures) > 0 {
				t.Fatal(failures)
			}
			check(taskFile.Path, "task edit\n")
			check(path, "project edit\n")
			// The former checkout may still finish its draft journal, but it
			// must never write through to the current file after retirement.
			stop()
			ref, _ := project.materialsUnit.documentSaveRef(projectKey)
			if _, err := ref.document().Save(ctx, project.materialsUnit.store, "late\n", false); !errors.Is(err, context.Canceled) {
				t.Fatalf("late write: %v", err)
			}
			if err := project.materialsUnit.writeMarkdownDraft(ctx, projectKey, "late draft\n", false); err != nil {
				t.Fatal(err)
			}
			check(path, "project edit\n")
		})
	}
}

type browserNavigationProbe struct {
	featureSelectionInputProbe
	revealed string
}

func (p *browserNavigationProbe) closeMarkdownEditor()            {}
func (p *browserNavigationProbe) revealMaterialsPath(path string) { p.revealed = path }

func TestMaterialsBrowserNavigatesWithoutWindow(t *testing.T) {
	var c materialsController
	c.initBrowser(materialbrowser.Fixed{}, &browserWriteProbe{}, nil)
	probe := &browserNavigationProbe{}
	first, second := "a.txt", "b.txt"
	if err := c.openDocument(probe, first, "", true); err != nil {
		t.Fatal(err)
	}
	c.state.documentDirty, c.state.documentContent = true, "draft"
	blocked := errors.New("active composition")
	probe.textError = blocked
	if err := c.openDocument(probe, second, "", true); !errors.Is(err, blocked) || c.state.documentPath != first {
		t.Fatalf("lost active editor: %v", err)
	}
	probe.textError = nil
	if err := c.openDocument(probe, second, "", false); err != nil {
		t.Fatal(err)
	}
	if probe.revealed != first || !slices.Equal(c.state.documentTabs, []string{first, second}) {
		t.Fatal("tab restore unexpectedly revealed a directory")
	}
	next, err := c.closeTab(probe, second)
	if err != nil || next != first {
		t.Fatalf("wrong next tab: %q %v", next, err)
	}
	if err := c.openDocument(probe, next, "", true); err != nil {
		t.Fatal(err)
	}
	if c.state.documentContent != "draft" || !c.state.documentDirty || len(c.state.documentTabs) != 1 {
		t.Fatal("reopening lost the local draft or duplicated a tab")
	}
	if _, err := c.closeTab(probe, first); err != nil || c.state.documentPath != "" || c.state.documentReadPending {
		t.Fatal("last close left a pending document")
	}
}

func TestMaterialsBrowserReadCannotOverrideSourcePermissions(t *testing.T) {
	s, _, files := materialTextEditorFixture(t, map[string]string{"read.txt": "data", "read.md": "# data"})
	src := s.currentMaterials()
	src.Permissions = documents.MaterialsDescriptor{Kind: documents.MaterialsNone, ReadRoot: src.Root}
	s.materialsUnit.sources = materialbrowser.Fixed{Source: src}
	for _, file := range files {
		action, result := writableMarkdownReadFixture(s, file)
		s.materialsUnit.state.documentPath = file.Path
		s.applyMaterialsActionResult(action, result)
		if !s.materialsUnit.state.documentReadOnly || s.currentMaterialTextEditor() != nil || s.materialsMarkdownWritable(file.Path) {
			t.Fatalf("read-only source acquired an editor for %s", file.Path)
		}
	}
}

type browserWriteProbe struct {
	started chan materialbrowser.Document
	release chan struct{}
}

func (p *browserWriteProbe) Save(ctx context.Context, doc materialbrowser.Document, _ string, _ bool) (materialbrowser.Saved, error) {
	select {
	case p.started <- doc:
	case <-ctx.Done():
		return materialbrowser.Saved{}, ctx.Err()
	}
	select {
	case <-p.release:
		return materialbrowser.Saved{Hash: "late"}, nil
	case <-ctx.Done():
		return materialbrowser.Saved{}, ctx.Err()
	}
}
func (*browserWriteProbe) WriteDraft(context.Context, materialbrowser.Document, string, bool) error {
	return nil
}

func TestMaterialsBrowserDelayedWriteCannotReplaceReopenedBinding(t *testing.T) {
	root := t.TempDir()
	src := materialbrowser.Source{ID: "source", Root: root, OwnerPath: root, CreatedAt: "first"}
	store := &browserWriteProbe{started: make(chan materialbrowser.Document, 1), release: make(chan struct{})}
	var c materialsController
	c.initBrowser(materialbrowser.Fixed{Source: src}, store, nil)
	ref := documentSaveRef{kind: "material-markdown", taskID: src.ID, taskPath: root, materialsRoot: root, path: filepath.Join(root, "guide.md"), createdAt: src.CreatedAt, hash: "original"}
	key := filepath.Join(root, ".silverwing-autosave-keys", "documents", "source-guide")
	c.state.documentSaveRefs[key] = ref
	engine := c.state.markdownAutosave
	engine.SetDebounce(time.Hour)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	engine.Seed(key, "old")
	engine.Edit(key, "new")
	done := make(chan int, 1)
	go func() { done <- len(engine.Flush(ctx)) }()
	select {
	case captured := <-store.started:
		if captured != ref.document() {
			t.Fatalf("wrong source: %+v", captured)
		}
	case n := <-done:
		t.Fatalf("flush exited before the store was called, failures: %d", n)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Reopening the same filename can bind a new incarnation with the same hash.
	replacement := ref
	replacement.createdAt = "second"
	c.state.documentSaveMu.Lock()
	c.state.documentSaveRefs[key] = replacement
	c.state.documentSaveMu.Unlock()
	close(store.release)
	if n := <-done; n != 0 {
		t.Fatalf("save failures: %d", n)
	}
	if got, _ := c.documentSaveRef(key); got != replacement {
		t.Fatalf("late result changed new binding: %+v", got)
	}
	if failures := engine.Close(ctx); len(failures) > 0 {
		t.Fatal(failures)
	}
}
