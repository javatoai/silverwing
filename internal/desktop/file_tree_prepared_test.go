package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFileTreePreparedProjectionOwnsVisibleRowsAndInputScope(t *testing.T) {
	prepared := &FileTreeProjection{
		rows:     []FileTreeRow{{ID: "folder", Name: "folder", Path: "/fixture/folder", Directory: true}},
		expanded: map[string]bool{}, opened: "folder/hidden.txt", openedAncestors: map[string]bool{"folder": true},
	}
	var inputs []FileTreeInput
	state := &FileTreeState{}
	tt := ui.NewTester(func() {
		FileTree(setTheme(false), FileTreeProps{Key: "prepared", Root: FileTreeRow{ID: "root", Name: "materials", Directory: true}, State: state,
			// Legacy inputs intentionally disagree: Prepared is one coherent value.
			Rows: []FileTreeRow{{ID: "wrong", Name: "wrong.txt"}}, Expanded: map[string]bool{"folder": true}, Opened: "wrong",
			Prepared: prepared, OnInput: func(input FileTreeInput) { inputs = append(inputs, input) },
		})
	}, 248, 200)
	if !tt.HasText("folder") || tt.HasText("wrong.txt") || tt.HasText("hidden.txt") {
		t.Fatal("FileTree recomputed prepared visibility from unrelated legacy values")
	}
	if err := tt.Click("展开或收起 folder"); err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 1 || inputs[0].Kind != FileTreeToggle || inputs[0].Row.ID != "folder" {
		t.Fatalf("prepared row input changed: %+v", inputs)
	}
}

func TestFileTreeRetainsFocusAndUsesLatestVisibleOrder(t *testing.T) {
	initial := []FileTreeRow{{ID: "first", Name: "first.md"}, {ID: "current", Name: "current.md"}, {ID: "last", Name: "last.md"}}
	rows := ui.NewSignalFunc(initial, nil)
	state := &FileTreeState{}
	var inputs []FileTreeInput
	tt := ui.NewTester(func() {
		FileTree(setTheme(false), FileTreeProps{Key: "reactive-tree", Root: FileTreeRow{ID: "root", Name: "资料"}, HideRoot: true, State: state,
			Read:    func() FileTreeData { return FileTreeData{Rows: rows.Get()} },
			OnInput: func(i FileTreeInput) { inputs = append(inputs, i) },
		})
	}, 280, 240)
	if err := tt.Click("current.md"); err != nil {
		t.Fatal(err)
	}
	before := state.rowHandles["current"]
	rows.Set([]FileTreeRow{initial[2], initial[1], initial[0]})
	tt.Frame()
	if !before.Valid() || state.rowHandles["current"] != before || !tt.Focused("current.md") {
		t.Fatal("changing the row order replaced the focused tree item")
	}
	tt.Key(0, ui.KeyDown)
	if len(inputs) != 2 || inputs[1].Kind != FileTreeSelect || inputs[1].Row.ID != "first" {
		t.Fatalf("keyboard navigation used stale row order: %+v", inputs)
	}
}
