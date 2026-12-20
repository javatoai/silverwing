package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/ui"
)

func worktreeNoticeFixture(t *testing.T) (*app, task, []application.WorktreeRequest) {
	t.Helper()
	owner := task{id: "payment", title: "支付渠道配置", createdAt: "first", updated: "v1", branch: "feature/pay", path: t.TempDir()}
	s := &app{page: "settings", tab: 1, inputs: map[string]*string{}, taskUnit: taskController{state: taskState{tasks: []task{{id: "another", path: t.TempDir()}, owner}}}}
	cfg := domain.DefaultAppConfig()
	var items []application.WorktreeRequest
	for _, id := range []string{"pay", "orders"} {
		cfg.Services = append(cfg.Services, domain.ServiceConfig{ID: id, DisplayName: id, RepositoryID: id, Enabled: true, MasterBranch: "origin/main", TestTagBaselineRef: "origin/main", DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Bootstrap: domain.BootstrapConfig{Commands: []domain.BootstrapCommand{}, CopyRules: []domain.BootstrapCopyRule{}},
			Modules: []domain.ServiceModuleConfig{{ID: "api", Name: "API", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch, CustomCommands: []domain.WorkspaceCommandConfig{}}, {ID: "worker", Name: "Worker", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch, CustomCommands: []domain.WorkspaceCommandConfig{}}}})
		items = append(items, application.WorktreeRequest{ID: "id-" + id, BatchID: "batch", ServiceID: id, Service: id, ModuleID: "api", Module: "API", Reason: "修改支付接口"})
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.snapshot.ConfigJSON = string(raw)
	s.settingsUnit.state.configJSON = string(raw)
	s.workspaceUnit.state.worktreeNotices = &worktreeNotices{}
	return s, owner, items
}

type worktreeInboxBackend struct {
	application.Backend
	items     []application.WorktreeRequest
	dismissed string
}

func (b *worktreeInboxBackend) PendingWorktrees(context.Context, application.WorktreeOwner) ([]application.WorktreeRequest, error) {
	return b.items, nil
}

func (b *worktreeInboxBackend) DismissWorktreeRequest(_ context.Context, _ application.WorktreeOwner, id string) error {
	b.dismissed = id
	return nil
}

func TestWorktreeNoticeSupersedesQueuedInboxRead(t *testing.T) {
	_, _, items := worktreeNoticeFixture(t)
	for _, tc := range []struct {
		name                     string
		previous, notified, want []application.WorktreeRequest
		dismiss                  string
	}{
		{"new batch members", items[:1], items, items, ""},
		{"previously empty", nil, items, items, ""},
		{"requests already handled", items[:1], items[:0], nil, ""},
		{"notice read failed", items[:1], nil, items[:1], ""},
		{"notice before dismissal acknowledged", nil, items, items[1:], items[0].ID},
		{"notice after dismissal acknowledged", nil, items[1:], items[1:], items[0].ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, target, _ := worktreeNoticeFixture(t)
			s.page, s.tab, s.taskUnit.state.selected = "tasks", 0, 1
			backend := &worktreeInboxBackend{items: tc.previous}
			s.backend = backend
			updates := make(chan func(), 1)
			s.taskUnit.state.taskContextUpdate = func(f func()) { updates <- f }
			s.startWorktreeReview(target, tc.dismiss)
			var applyQueuedResult func()
			select {
			case applyQueuedResult = <-updates:
			case <-time.After(2 * time.Second):
				t.Fatal("task inbox result did not reach the UI queue")
			}

			owner := worktreeOwner(target)
			n := s.workspaceUnit.state.worktreeNotices
			result := make(map[application.WorktreeOwner][]application.WorktreeRequest)
			if tc.notified != nil {
				result[owner] = tc.notified
			}
			s.applyWorktreeNotices(n, result)
			applyQueuedResult()
			badge, inbox := s.pendingWorktreeRequestsFor(target), s.worktreeRequestsFor(target)
			if backend.dismissed != tc.dismiss || !slices.Equal(badge, tc.want) || !slices.Equal(inbox, tc.want) {
				t.Fatalf("dismissed %q, want %q; expected %d requests, got %d on badge and %d in inbox", backend.dismissed, tc.dismiss, len(tc.want), len(badge), len(inbox))
			}
			if len(n.order) != min(len(tc.want), 1) {
				t.Fatalf("unexpected batches: %v", n.order)
			}
			if len(tc.want) == 0 {
				return
			}
			s.openWorktreeNotice(owner, n.batches[n.order[0]].items)
			form := s.workspaceUnit.state.workspaceAppend
			if form == nil || !slices.EqualFunc(form.requestIDs, tc.want, func(id string, r application.WorktreeRequest) bool { return id == r.ID }) {
				t.Fatal("the latest notification did not open all pending requests")
			}
		})
	}
}

func TestWorktreeNoticeOpensBatchAcrossPagesOnce(t *testing.T) {
	for _, theme := range []string{"light", "white", "dark"} {
		t.Run(theme, func(t *testing.T) {
			s, target, items := worktreeNoticeFixture(t)
			items[0].ReviewReason = "同名分支已存在"
			owner := worktreeOwner(target)
			current := s.workspaceUnit.state.worktreeNotices
			receive := func() {
				s.applyWorktreeNotices(current, map[application.WorktreeOwner][]application.WorktreeRequest{owner: items})
			}
			receive()
			receive()
			var shown []ui.Toast
			tester := ui.NewTester(func() {
				if theme == "white" {
					ui.Current().SetTheme(nativeClassicWhiteTheme())
				} else {
					setTheme(theme == "dark")
				}
				ui.ToastViewportBase(func(ui.Element) {}, func(parts ui.ToastParts) {
					shown = append(shown, parts.Toast)
					parts.ActionButton().Children(func() { ui.Text(parts.Action) })
				})
				ui.Watch(s.desktopState().changes.Get, func(uint64, uint64) { s.renderWorktreeNotifications() })
			}, 480, 360)
			if len(shown) != 1 || shown[0].Title != "Codex 申请添加工作区" || !strings.Contains(shown[0].Description, target.title) || !strings.Contains(shown[0].Description, "修改支付接口") || !strings.Contains(shown[0].Description, items[0].ReviewReason) {
				t.Fatalf("bad notifications: %+v", shown)
			}
			if err := tester.Click("查看申请"); err != nil {
				t.Fatal(err)
			}
			state := s.workspaceUnit.state.workspaceAppend
			if s.page != "tasks" || s.tab != 0 || s.taskUnit.currentTask().id != target.id || state == nil || !state.open || state.pending || s.busy {
				t.Fatalf("form not opened: %+v, %s", state, s.lastError)
			}
			for _, r := range items {
				if !state.selectedServices[r.ServiceID] || !slices.Equal(state.moduleOrder[r.ServiceID], []string{r.ModuleID}) {
					t.Fatalf("wrong preselection: %+v", state.moduleOrder)
				}
			}
			s.closeTaskAppend(state)
			receive()
			s.refreshDesktop()
			tester.Frame()
			if len(shown) != 1 || len(s.worktreeRequestsFor(target)) != 2 {
				t.Fatal("repeated or dismissed after form close", shown)
			}
		})
	}
}

func TestWorktreeAutomaticRefreshOnlyExtendsMatchingTask(t *testing.T) {
	s, row, _ := worktreeNoticeFixture(t)
	owner := worktreeOwner(row)
	s.snapshot.Tasks = []application.Task{{ID: row.id, CreatedAt: row.createdAt, Path: row.path, Title: row.title}}
	draft := s.input("unsaved", "本地草稿")
	revision := s.taskUnit.state.tasksRevision
	added := application.Task{Updated: "v2", Workspaces: []application.Workspace{{ServiceID: "pay", ModuleID: "api", Name: "支付"}}}
	wrong := owner
	wrong.CreatedAt = "replaced"
	s.applyWorktreeAdditions(map[application.WorktreeOwner]application.Task{wrong: added})
	if s.taskUnit.state.tasksRevision != revision {
		t.Fatal("refreshed a replacement task")
	}
	s.applyWorktreeAdditions(map[application.WorktreeOwner]application.Task{owner: added})
	got := s.taskUnit.state.tasks[1]
	if len(got.workspaces) != 1 || !slices.Equal(got.services, []string{"支付"}) || got.updated != "v2" || got.title != row.title ||
		len(s.snapshot.Tasks[0].Workspaces) != 1 || s.taskUnit.currentTask().id != "another" || s.page != "settings" || s.tab != 1 || *draft != "本地草稿" {
		t.Fatal("automatic refresh reset the current view or lost the new workspace", got)
	}
	revision = s.taskUnit.state.tasksRevision
	s.applyWorktreeAdditions(map[application.WorktreeOwner]application.Task{owner: added})
	if s.taskUnit.state.tasksRevision != revision {
		t.Fatal("duplicate file event refreshed tasks")
	}
}

func TestWorktreeNoticeProtectsUnsavedChangesAndReplacedTask(t *testing.T) {
	s, _, files := materialTextEditorFixture(t, map[string]string{"draft.txt": "draft"})
	state := bindMaterialTextTest(s, files["draft.txt"])
	s.tab, s.page = 1, "tasks"
	_, target, items := worktreeNoticeFixture(t)
	s.taskUnit.state.tasks = append(s.taskUnit.state.tasks, target)
	owner := worktreeOwner(target)
	before := s.taskUnit.currentTask()
	state.view.Buffer.SetMaxSourceBytes(-1)
	content := strings.Repeat("x", documents.MaxMaterialsText+1)
	state.view.Buffer.Set(content)
	s.openWorktreeNotice(owner, items)
	if s.taskUnit.currentTask().id != before.id || s.tab != 1 || s.lastError == "" || state.view.Buffer.OriginalText() != content || s.workspaceUnit.state.workspaceAppend != nil {
		t.Fatal("unsaved input lost or task switched")
	}
	s.lastError = ""
	s.taskUnit.state.tasks[len(s.taskUnit.state.tasks)-1].createdAt = "new"
	s.openWorktreeNotice(owner, items)
	if s.taskUnit.currentTask().id != before.id || s.workspaceUnit.state.workspaceAppend != nil {
		t.Fatal("stale notice opened another task")
	}
}

func TestWorktreeNoticeDirectoryCreationAndShutdown(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("no native watcher")
	}
	root := filepath.Join(t.TempDir(), "worktree-requests")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready, updated, done := make(chan struct{}), make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(done)
		watchMaterialsDirectory(ctx, root, func(string) {
			select {
			case updated <- struct{}{}:
			default:
			}
		}, func() { close(ready) })
	}()
	select {
	case <-ready:
	case <-time.After(6 * time.Second):
		t.Fatal("watcher not ready")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test.json"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-updated:
	case <-time.After(6 * time.Second):
		t.Fatal("missed first request")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("watcher not stopped")
	}
}

func TestWorktreeNoticesPreserveOrderAcrossRescans(t *testing.T) {
	s, target, items := worktreeNoticeFixture(t)
	n := s.workspaceUnit.state.worktreeNotices
	owner := worktreeOwner(target)
	items[1].BatchID = "other"
	receive := func(rows []application.WorktreeRequest) {
		s.applyWorktreeNotices(n, map[application.WorktreeOwner][]application.WorktreeRequest{owner: rows})
	}
	receive(items)
	if len(n.order) != 2 || n.batches[n.order[0]].items[0].ID != items[0].ID {
		t.Fatal(n.order)
	}
	first, second := n.order[0], n.order[1]
	n.batches[first].shown = true
	n.batches[second].shown = true
	// A read failure must neither dismiss a reported request nor create another reminder.
	s.applyWorktreeNotices(n, nil)
	if !slices.Equal(n.order, []string{first, second}) || !n.batches[first].shown || len(n.closeIDs) != 0 {
		t.Fatal(n.order, n.closeIDs)
	}
	receive(items[1:])
	if !slices.Equal(n.closeIDs, []string{first}) || len(n.order) != 1 || n.order[0] != second || !n.batches[second].shown {
		t.Fatal(n.order, n.closeIDs)
	}
}

func TestWorktreeApprovalBadgeUsesLiveOwnerAfterToast(t *testing.T) {
	s, owner, requests := worktreeNoticeFixture(t)
	notice := s.workspaceUnit.state.worktreeNotices
	s.applyWorktreeNotices(notice, map[application.WorktreeOwner][]application.WorktreeRequest{worktreeOwner(owner): requests})
	for _, batch := range notice.batches {
		batch.shown = true
	}
	if got := s.pendingWorktreeRequestsFor(owner); !slices.Equal(got, requests) {
		t.Fatalf("pending approvals disappeared after showing the toast: %+v", got)
	}
	replacement := owner
	replacement.createdAt = "second"
	if len(s.pendingWorktreeRequestsFor(replacement)) != 0 {
		t.Fatal("replacement inherited pending approvals")
	}
	s.workspaceUnit.state.worktreeInbox = &worktreeInbox{owner: worktreeOwner(owner), config: s.snapshot.ConfigJSON, updated: owner.updated, loaded: true}
	if len(s.pendingWorktreeRequestsFor(owner)) != 0 {
		t.Fatal("a verified empty inbox did not supersede a stale notice")
	}
}

func TestWorktreeMixedReviewShowsRemainingGroups(t *testing.T) {
	for _, existingFirst := range []bool{true, false} {
		s, target, requests := worktreeNoticeFixture(t)
		target.serviceIDs = []string{"pay"}
		s.taskUnit.state.tasks[1] = target
		if !existingFirst {
			requests[0], requests[1] = requests[1], requests[0]
		}
		s.applyWorktreeNotices(s.workspaceUnit.state.worktreeNotices, map[application.WorktreeOwner][]application.WorktreeRequest{worktreeOwner(target): requests})
		s.openWorktreeNotice(worktreeOwner(target), requests)
		state := s.workspaceUnit.state.workspaceAppend
		if state == nil || !slices.Equal(state.requestIDs, []string{requests[0].ID}) || state.requestsRemaining != 1 {
			t.Fatalf("unexpected group, existing first=%t: %+v", existingFirst, state)
		}
		if len(s.worktreeRequestsFor(target)) != 2 {
			t.Fatal("opening one group removed its sibling request")
		}
	}
}
