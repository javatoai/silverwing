package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

const (
	regenerateTaskInstructionsLabel        = "重新生成任务说明"
	refreshAllTaskRequirementStatusesLabel = "刷新全部需求状态"
)

func captureTaskWorkspaceEvidence(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SILVERWING_RELEASE_NOTICE_EVIDENCE_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(file, tester.Image())
	if closeErr := file.Close(); encodeErr != nil || closeErr != nil {
		t.Fatalf("capture: %v / %v", encodeErr, closeErr)
	}
}

type taskMenuBackend struct {
	calls     chan application.Action
	clipboard string
}

func (b *taskMenuBackend) Snapshot(context.Context) (application.Snapshot, error) {
	return application.Snapshot{}, nil
}

func (b *taskMenuBackend) Dispatch(_ context.Context, action application.Action) (application.ActionResult, error) {
	b.calls <- action
	return application.ActionResult{}, nil
}

func (b *taskMenuBackend) WriteRichClipboard(content application.RichClipboardContent) error {
	b.clipboard = content.Text
	return nil
}

func (b *taskMenuBackend) ReadRichClipboard() (application.RichClipboardContent, error) {
	return application.RichClipboardContent{Text: b.clipboard}, nil
}

func taskMenuFixture(t *testing.T) (*app, *taskMenuBackend) {
	t.Helper()
	s := taskNavigationFixture()
	s.taskUnit.state.taskContextUpdate = func(update func()) { update() }
	b := &taskMenuBackend{calls: make(chan application.Action, 4)}
	s.backend = b
	root := t.TempDir()
	s.snapshot.Home = root
	defaults := domain.DefaultAppConfig()
	defaults.DefaultWorkspaceToolIDs = []string{"codex"}
	config, err := json.Marshal(defaults)
	if err != nil {
		t.Fatal(err)
	}
	s.settingsUnit.state.configJSON = string(config)
	for i := range s.taskUnit.state.tasks {
		s.taskUnit.state.tasks[i].path = filepath.Join(root, s.taskUnit.state.tasks[i].id)
		s.taskUnit.state.tasks[i].materialsPath = filepath.Join(root, "materials", s.taskUnit.state.tasks[i].id)
		s.taskUnit.state.tasks[i].materialsStatus = "READY"
	}
	base, branch := "origin/main", "feature/ui"
	s.taskUnit.state.tasks[1].branch = branch
	s.taskUnit.state.tasks[1].workspaces = []application.Workspace{{
		ServiceID: "service", ModuleID: "api", Name: "ui-service", Path: filepath.Join(s.taskUnit.state.tasks[1].path, "api"), Branch: branch, State: "READY",
		Record: domain.ServiceWorkspace{GroupServiceID: "service", ModuleID: "api", ServiceName: "ui-service", ModuleName: "api",
			WorktreePath: filepath.Join(s.taskUnit.state.tasks[1].path, "api"), Branch: branch, Health: domain.WorkspaceReady, BaseRef: &base, TargetBranch: &branch},
	}}
	s.tab = 1
	s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentDirty = "draft.md", "保留草稿", true
	s.materialsUnit.state.documentDrafts[s.materialsUnit.state.documentPath] = s.materialsUnit.state.documentContent
	return s, b
}

func TestTaskMenuMigratesActionsAndKeepsTarget(t *testing.T) {
	for _, action := range []string{"复制任务目录", "打开任务目录", "复制任务资料路径", "在 Codex 中打开", "打开任务资料目录", "批量合并主分支", "关联任务资料", "重试关联任务资料", "配置任务资料", "恢复已回收工作区", regenerateTaskInstructionsLabel} {
		t.Run(action, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			if strings.Contains(action, "关联任务资料") || action == "配置任务资料" {
				s.taskUnit.state.tasks[1].materialsPath, s.taskUnit.state.tasks[1].materialsStatus = "", ""
				s.settingsUnit.state.configJSON = `{"requirementMaterialsRoot":"D:/materials","requirementMaterialsSubdirectory":"docs","defaultWorkspaceToolIds":["codex"]}`
				if action == "重试关联任务资料" {
					s.taskUnit.state.tasks[1].materialsStatus = "FAILED"
				}
				if action == "配置任务资料" {
					s.settingsUnit.state.configJSON = `{}`
				}
			}
			target := s.taskUnit.state.tasks[1]
			tester := taskNavigationTester(s, 340, 560)
			navigationChooseTaskMenu(t, tester, target.title, action)
			if s.taskUnit.state.selected != 0 || s.tab != 1 || s.materialsUnit.state.documentContent != "保留草稿" || !s.materialsUnit.state.documentDirty ||
				s.materialsUnit.state.documentDrafts["draft.md"] != "保留草稿" || len(s.taskNavigationFor().value.Recent) != 0 {
				t.Fatal("migrated action changed selection, draft, detail tab or visits")
			}
			switch action {
			case "配置任务资料":
				if s.page != "settings" || s.settingsUnit.state.settingsPage != "paths" {
					t.Fatal("materials configuration did not open its settings page")
				}
			case "复制任务资料路径":
				if backend.clipboard != target.materialsPath {
					t.Fatal("copied the current task instead of the context target")
				}
			case "复制任务目录":
				if backend.clipboard != target.path {
					t.Fatal("copied a different task or materials directory")
				}
			case "批量合并主分支":
				state := s.workspaceUnit.state.workspaceMergeBatch
				if state == nil || state.TaskID != target.id || len(state.Items) != 1 || !state.Items[0].Selected {
					t.Fatal("non-current task could not open its merge confirmation")
				}
				confirmation := ui.NewTester(func() { s.renderWorkspaceMergeBatchDialog(setTheme(false)) }, 900, 600)
				if !confirmation.HasText(target.title) {
					t.Fatal("merge confirmation does not identify the target task")
				}
				s.submitWorkspaceMergeBatch(state)
				select {
				case got := <-backend.calls:
					if got.TaskID != target.id || got.Path != target.path || got.Kind != "workspace.merge-batch" {
						t.Fatalf("wrong merge target: %+v", got)
					}
				case <-time.After(time.Second):
					t.Fatal("merge was not dispatched")
				}
			default:
				select {
				case got := <-backend.calls:
					wantKind, wantPath := "codex.run", target.path
					if action == "打开任务资料目录" {
						wantKind, wantPath = "system.open", target.materialsPath
					} else if action == "打开任务目录" {
						wantKind, wantPath = "system.open", target.path
					} else if action == "恢复已回收工作区" {
						wantKind = "task.restore-recycled-workspaces"
					} else if action == regenerateTaskInstructionsLabel {
						wantKind = "task.refresh-agents"
					} else if strings.Contains(action, "关联任务资料") {
						wantKind, wantPath = "task.materials-retry", ""
					}
					if got.Kind != wantKind || got.TaskID != target.id || got.Path != wantPath {
						t.Fatalf("wrong context target: %+v", got)
					}
				case <-time.After(time.Second):
					t.Fatal("context action was not dispatched")
				}
			}
		})
	}
}

func TestTaskInstructionRefreshUsesRowContextMenu(t *testing.T) {
	for _, page := range []string{"tasks", "archive"} {
		t.Run(page, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			s.page, s.tab, s.taskUnit.state.selected = page, 0, 1
			if page == "archive" {
				s.taskUnit.state.selected = 3
			}
			target := s.taskUnit.currentTask()
			detail := ui.NewTester(func() { s.taskWorkspaceDetail(setTheme(false)) }, 1000, 600)
			if _, found := detail.Find(regenerateTaskInstructionsLabel); found {
				t.Fatal("detail toolbar still shows instruction refresh")
			}
			list := taskNavigationTester(s, 340, 560)
			navigationChooseTaskMenu(t, list, target.title, regenerateTaskInstructionsLabel)
			select {
			case action := <-backend.calls:
				if action.Kind != "task.refresh-agents" || action.TaskID != target.id || action.Path != target.path || action.Payload[applicationTaskContextPayloadKey] == nil {
					t.Fatalf("menu did not dispatch a scoped instruction refresh: %+v", action)
				}
			case <-time.After(time.Second):
				t.Fatal("menu did not dispatch an instruction refresh")
			}
		})
	}
}

func TestTaskMenuOrderAndMaterialsVariants(t *testing.T) {
	for _, mode := range []string{"ready", "missing-config", "associate", "failed", "archived"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := taskMenuFixture(t)
			index := 1
			materials := []string{"打开任务资料目录", "复制任务资料路径"}
			lifecycle := "归档任务"
			if mode == "archived" {
				index, s.page, s.taskUnit.state.selected, lifecycle = 3, "archive", 3, "恢复归档"
			} else if mode != "ready" {
				s.taskUnit.state.tasks[index].materialsStatus, s.taskUnit.state.tasks[index].materialsPath = "", ""
				s.taskUnit.state.tasks[index].requirementURL = "https://project.feishu.cn/demo/userstory/detail/123"
				materials = []string{"配置任务资料"}
				if mode != "missing-config" {
					s.settingsUnit.state.configJSON = `{"requirementMaterialsRoot":"D:/materials","requirementMaterialsSubdirectory":"docs","defaultWorkspaceToolIds":["codex"]}`
					materials = []string{"关联任务资料"}
					if mode == "failed" {
						s.taskUnit.state.tasks[index].materialsStatus = "FAILED"
						materials = []string{"重试关联任务资料"}
					}
				}
			}
			tester := taskNavigationTester(s, 340, 560)
			if err := tester.RightClick(s.taskUnit.state.tasks[index].title); err != nil {
				t.Fatal(err)
			}
			want := []string{"在 Codex 中打开", "-"}
			if s.taskUnit.state.tasks[index].requirementURL == "" {
				want = append(want, "关联需求")
			}
			want = append(want, "刷新全部需求状态", "同步需求评论", "批量合并主分支", "-", "打开任务目录", "复制任务目录", regenerateTaskInstructionsLabel, "-")
			want = append(want, materials...)
			want = append(want, "-", "置顶任务", "-", lifecycle, "恢复已回收工作区", "-", "删除任务")
			if got := tester.Menu(); !slices.Equal(got, want) {
				t.Fatalf("menu=%q want=%q", got, want)
			}
		})
	}
}

func TestTaskMenuRejectsChangedMaterialsAndConfiguration(t *testing.T) {
	for _, change := range []string{"materials", "configuration", "created"} {
		t.Run(change, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			tester := taskNavigationTester(s, 340, 560)
			if err := tester.RightClick(s.taskUnit.state.tasks[1].title); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "materials":
				s.taskUnit.state.tasks[1].materialsPath += "-changed"
			case "configuration":
				s.settingsUnit.state.configJSON = `{}`
			case "created":
				s.taskUnit.state.tasks[1].createdAt += "-replacement"
			}
			_ = tester.ChooseMenuItem("复制任务资料路径")
			if backend.clipboard != "" {
				t.Fatal("stale menu copied a changed target")
			}
		})
	}
}

func TestPinnedTaskStatusIcon(t *testing.T) {
	for _, archived := range []bool{false, true} {
		s := taskNavigationFixture()
		index := 1
		if archived {
			index, s.page = 3, "archive"
		}
		s.setTaskPinned(s.taskUnit.state.tasks[index], true)
		tester := taskNavigationTester(s, 240, 560)
		name := "已置顶：" + s.taskUnit.state.tasks[index].title
		if bounds, ok := tester.Find(name); !ok || bounds.W != 16 || bounds.H != 16 {
			t.Fatalf("missing fixed-size pinned status: %+v, %v", bounds, ok)
		}
		s.taskNavigationFor().value.Recent = []string{taskNavigationKey(s.taskUnit.state.tasks[0])}
		s.refreshDesktop()
		tester.Frame()
		if !tester.HasText(name) {
			t.Fatal("legacy recent data hid the pinned task or its status")
		}
		navigationChooseTaskMenu(t, tester, s.taskUnit.state.tasks[index].title, "取消置顶")
		if tester.HasText(name) {
			t.Fatal("unpin did not immediately remove the status icon")
		}
	}
}

func TestWorkspaceCardOmitsPathRowAndKeepsOptionalCopy(t *testing.T) {
	f := newWorkspaceCopyTooltipFixture(t, false)
	tester := ui.NewTester(func() { f.s.taskDetails(setTheme(false)) }, 1000, 560)
	for _, text := range tester.Texts() {
		if strings.Contains(text, f.w.Path) {
			t.Fatalf("workspace path row is still visible: %q", text)
		}
	}
	f.s.settingsUnit.state.configJSON = `{"tagEnabled":false,"showWorkspacePathActionGroup":true}`
	f.s.refreshDesktop()
	tester.Frame()
	if err := tester.Click("复制工作区路径"); err != nil {
		t.Fatal(err)
	}
	if tester.Clipboard() != f.w.Path {
		t.Fatal("optional workspace path action no longer copies the full path")
	}
}

func TestTaskMenuRefinementVisuals(t *testing.T) {
	for _, width := range []int{160, 240, 340} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, _ := taskMenuFixture(t)
				s.taskUnit.state.selected = 1
				s.taskUnit.state.tasks[0].title = "支付平台跨项目联调与异常场景修复的较长任务名称"
				s.setTaskPinned(s.taskUnit.state.tasks[0], true)
				s.setTaskPinned(s.taskUnit.state.tasks[1], true)
				tester := ui.NewTester(func() {
					ui.Current().SetMenuPresentation(ui.PopoverMenus)
					p := setTheme(dark)
					ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
						ui.Column().Style(style.Width(float32(width)), style.NoShrink(true)).Children(func() { s.taskIndex(p) })
						ui.ScrollView().Style(style.Grow(1), style.MinWidth(0), style.Padding(16)).Children(func() { s.taskDetails(p) })
					})
				}, 1100, 620)
				for _, target := range []task{s.taskUnit.state.tasks[0], s.taskUnit.state.tasks[1]} {
					bounds, ok := tester.Find("已置顶：" + target.title)
					if !ok || bounds.W != 16 || bounds.H != 16 || bounds.X+bounds.W > float32(width) {
						t.Fatalf("pinned indicator compressed or clipped: %+v", bounds)
					}
				}
				for _, removed := range []string{"任务更多操作", s.taskUnit.state.tasks[1].workspaces[0].Path} {
					if tester.HasText(removed) {
						t.Fatalf("removed toolbar or path row remains: %q", removed)
					}
				}
				captureTaskWorkspaceEvidence(t, tester, fmt.Sprintf("task-layout-%d-dark-%t", width, dark))
				if err := tester.RightClick(s.taskUnit.state.tasks[1].title); err != nil {
					t.Fatal(err)
				}
				for _, label := range []string{"在 Codex 中打开", "批量合并主分支", "复制任务资料路径", "取消置顶", "删除任务"} {
					bounds, found := tester.Find(label)
					if !found || bounds.X < 0 || bounds.X+bounds.W > 1100 || bounds.Y < 0 || bounds.Y+bounds.H > 620 {
						t.Fatalf("context menu is clipped: %s %+v", label, bounds)
					}
				}
				captureTaskWorkspaceEvidence(t, tester, fmt.Sprintf("task-layout-menu-%d-dark-%t", width, dark))
				tester.Key(0, ui.KeyEscape)
				if tester.HasText("在 Codex 中打开") || s.taskUnit.state.selected != 1 {
					t.Fatal("Escape failed to dismiss the task menu")
				}
			})
		}
	}
}
