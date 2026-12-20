package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
)

func TestMaterialsQuickPickerRetainsQueryAndKeyboardSelection(t *testing.T) {
	s, _, _ := materialsTextPreviewFixture(t, "other.txt", []byte("example"))
	root := s.taskUnit.currentTask().materialsPath
	first, second := filepath.Join(root, "project-first.txt"), filepath.Join(root, "project-second.txt")
	s.materialsUnit.state.documents = append(s.materialsUnit.state.documents,
		application.Document{Path: first, Name: filepath.Base(first), Kind: "text"},
		application.Document{Path: second, Name: filepath.Base(second), Kind: "text"},
	)
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.materialQuickPickerDialog(setTheme(false))
		})
	}, 440, 260)
	open := func() {
		c.Post(s.completeMaterialsAction(s.materialsUnit.openMaterialsQuickPicker))
		tester.Frame()
	}
	open()
	tester.Type("project-")
	if tester.HasText("other.txt") || !tester.HasText("project-second.txt") {
		t.Fatalf("filter did not update mounted picker: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyEnter)
	if got := s.materialsUnit.state.documentPath; got != second || tester.HasText("快速打开文件") {
		t.Fatalf("keyboard selection opened %q, expected %q; view %v", got, second, tester.Texts())
	}
	open()
	tester.Key(0, ui.KeyEscape)
	if s.materialsUnit.state.materialsPicker.quickOpen || tester.HasText("快速打开文件") {
		t.Fatalf("Escape did not dismiss the picker: %v", tester.Texts())
	}
}

func TestMaterialsFullTextDialogPublishesProgressAndCancelsOnEscape(t *testing.T) {
	s, _, _ := materialsTextPreviewFixture(t, "example.txt", []byte("example"))
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.materialFullTextSearchDialog(setTheme(false))
		})
	}, 480, 310)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.Post(s.completeMaterialsAction(func() {
		s.openMaterialsFullTextSearch()
		state := s.materialsUnit.state.materialsPicker
		state.searchQuery = "example"
		state.searchLoading = true
		state.searchCancel = cancel
	}))
	tester.Frame()
	if !tester.HasText("正在准备搜索…") {
		t.Fatalf("pending search is not visible: %v", tester.Texts())
	}
	c.Post(s.completeMaterialsAction(func() {
		path := "example.txt"
		s.materialsUnit.state.materialsPicker.searchProgress = documents.MaterialsSearchProgress{
			TotalFiles: 4, CompletedFiles: 1, CurrentPath: &path,
		}
	}))
	tester.Frame()
	if !tester.HasText("正在搜索 1 / 4 个文件…") || !tester.HasText("example.txt") {
		t.Fatalf("progress did not update mounted dialog: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	if state := s.materialsUnit.state.materialsPicker; state.searchOpen || state.searchLoading || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("Escape did not close and cancel current search: open=%t loading=%t err=%v", state.searchOpen, state.searchLoading, ctx.Err())
	}
}
