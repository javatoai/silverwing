package desktop

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

type requirementBatchTestBackend struct {
	application.Backend
	opens chan application.Action
}

func (b requirementBatchTestBackend) Dispatch(_ context.Context, action application.Action) (application.ActionResult, error) {
	if b.opens == nil {
		panic("unexpected dispatch in desktop dialog test")
	}
	b.opens <- action
	return application.ActionResult{}, nil
}

func (requirementBatchTestBackend) CreateTaskBatch(context.Context, application.TaskBatchCreateRequest, func(application.TaskBatchCreateProgress)) ([]application.TaskBatchRowResult, error) {
	panic("desktop dialog test must not create tasks")
}

func TestRequirementBatchDialogSelectionAndNames(t *testing.T) {
	for _, width := range []float32{360, 800} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.0f dark=%t", width, dark), func(t *testing.T) {
				s := newApp(requirementBatchTestBackend{}, Options{CapturePath: "isolated-batch-create"})
				s.page, s.loading = "requirements", false
				state := &s.requirementUnit.state
				state.requirementsSelectedSprintKey = "sprint-a"
				state.requirementsLoaded = true
				state.requirements = []application.Requirement{
					namingStatusItem("103", "【P3-项目】现有归档需求"),
					namingStatusItem("102", "【P2-项目】支持退款记录"),
					namingStatusItem("101", "【P1-项目】同步状态"),
				}
				s.taskUnit.state.tasks = []task{{
					id: "linked", requirementURL: state.requirements[0].URL + "?source=task", title: "现有文件夹", archived: true,
				}}
				tester := ui.NewTester(func() {
					ui.Current().SetMenuPresentation(ui.PopoverMenus)
					p := setTheme(dark)
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
						s.renderRequirementListToolbar(p, s.requirementPagePresentation())
						item := func() application.Requirement { return state.requirements[0] }
						s.mountRequirementDetail(p, item, item)
						s.renderRequirementBatchDialog(p)
					})
				}, width, 420)
				if _, ok := tester.Find("打开任务"); !ok {
					t.Fatal("fixture did not mount the existing-task action")
				}
				if err := tester.Click("批量创建"); err != nil {
					t.Fatal(err)
				}
				view := state.batchCreate
				if view == nil {
					t.Fatal("batch dialog did not open")
				}
				for _, heading := range []string{"需求名称", "文件夹名", "创建 0 个任务"} {
					if !tester.HasText(heading) {
						t.Fatalf("missing %q in %v", heading, tester.Texts())
					}
				}
				if len(view.rows) != 2 || view.rows[0].title != "同步状态" || view.rows[1].title != "支持退款记录" {
					t.Fatal("batch rows did not exclude the archived task or preserve the requirement order")
				}
				if _, ok := tester.AccessByRole(ui.RoleTextField, "文件夹名 现有归档需求"); ok || tester.HasExactText("已创建") {
					t.Fatal("the batch dialog shows a row for an archived task")
				}
				if view.rows[1].name.Peek() != "支持退款记录" {
					t.Fatal("wrong fallback folder name")
				}
				if err := tester.Click("选择 支持退款记录"); err != nil {
					t.Fatal(err)
				}
				if !tester.HasText("创建 1 个任务") {
					t.Fatal("the row checkbox did not select the requirement")
				}
				if err := tester.Click("全选可创建项"); err != nil {
					t.Fatal(err)
				}
				if !tester.HasText("创建 2 个任务") {
					t.Fatal("select all did not include both available requirements")
				}
				if err := tester.Click("文件夹名 支持退款记录"); err != nil {
					t.Fatal(err)
				}
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type("我的文件夹")
				view.applyNaming(view.rows[1], domain.RequirementAiNamingSuggestion{FolderName: "退款记录", BranchSuffix: "refund_history"})
				view.applyNaming(view.rows[0], domain.RequirementAiNamingSuggestion{FolderName: "状态同步", BranchSuffix: "status_sync"})
				if got := view.rows[1].name.Peek(); got != "我的文件夹" {
					t.Fatalf("cached name overwrote manual edit: %q", got)
				}
				if got := view.rows[0].name.Peek(); got != "状态同步" {
					t.Fatalf("untouched name did not receive cache: %q", got)
				}
				if button, ok := tester.Find("创建 2 个任务"); !ok || button.X+button.W > width || button.Y+button.H > 420 {
					t.Fatalf("dialog footer clipped: %+v, %t", button, ok)
				}
				tester.Key(0, ui.KeyEscape)
				if s.requirementUnit.state.batchCreate != nil || tester.HasText("需求名称") {
					t.Fatal("Escape left the dialog open")
				}
			})
		}
	}
}

func TestRequirementBatchTitleOpensOriginalLink(t *testing.T) {
	opens := make(chan application.Action, 1)
	s := newApp(requirementBatchTestBackend{opens: opens}, Options{CapturePath: "isolated-batch-create"})
	s.page, s.loading = "requirements", false
	state := &s.requirementUnit.state
	state.requirementsSelectedSprintKey = "sprint-a"
	item := namingStatusItem("102", "【P2-项目】支持退款记录")
	item.URL += "?source=sprint&view=actual#details"
	state.requirements = []application.Requirement{item}
	s.openRequirementBatch()
	view := state.batchCreate
	view.applyNaming(view.rows[0], domain.RequirementAiNamingSuggestion{FolderName: "退款记录", BranchSuffix: "refund_history"})
	tester := ui.NewTester(func() { s.renderRequirementBatchDialog(setTheme(false)) }, 360, 420)
	link, ok := tester.AccessByRole(ui.RoleLink, "支持退款记录")
	if !ok || !link.Focusable || link.Offscreen {
		t.Fatalf("requirement title is not a visible, focusable link: %+v", link)
	}
	if field, ok := tester.AccessByRole(ui.RoleTextField, "文件夹名 支持退款记录"); !ok || field.Value != "退款记录" || field.ReadOnly {
		t.Fatalf("suggested folder name is not editable: %+v", field)
	}
	for _, text := range []string{"需求编号", item.ID, item.Title} {
		if tester.HasExactText(text) {
			t.Fatalf("unexpected visible text %q in %v", text, tester.Texts())
		}
	}
	tester.ClickAt(link.Bounds.Center())
	select {
	case action := <-opens:
		if action.Kind != "system.open" || action.Path != item.URL {
			t.Fatalf("wrong open target: %+v", action)
		}
	case <-time.After(time.Second):
		t.Fatal("clicking the requirement title did not request opening its link")
	}
	if state.batchCreate != view || view.rows[0].selected.Peek() {
		t.Fatal("opening the link changed the batch dialog or selection")
	}
}

func TestRequirementBatchOnlyShowsRequirementsWithoutTasks(t *testing.T) {
	s := newApp(requirementBatchTestBackend{}, Options{CapturePath: "isolated-batch-create"})
	s.page, s.loading = "requirements", false
	state := &s.requirementUnit.state
	state.requirementsSelectedSprintKey = "sprint-a"
	state.requirements = []application.Requirement{
		namingStatusItem("101", "当前需求"), namingStatusItem("102", "已归档需求"),
	}
	s.taskUnit.state.tasks = []task{
		{id: "active", requirementURL: state.requirements[0].URL},
		{id: "archived", requirementURL: state.requirements[1].URL + "?source=task", archived: true},
	}
	tester := ui.NewTester(func() {
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.renderRequirementListToolbar(p, s.requirementPagePresentation())
			s.requirementDetail(p, state.requirements[0])
			s.renderRequirementBatchDialog(p)
		})
	}, 360, 420)
	if err := tester.Focus("批量创建"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEnter)
	if !tester.HasExactText("当前 Sprint 没有可创建的需求") {
		t.Fatalf("the empty state is missing: %v", tester.Texts())
	}
	for _, title := range []string{"当前需求", "已归档需求"} {
		if _, ok := tester.AccessByRole(ui.RoleTextField, "文件夹名 "+title); ok {
			t.Fatal("the empty batch dialog shows previously created tasks")
		}
	}
}

func TestRequirementBatchSelectAllSkipsCompletedButAllowsExplicitSelection(t *testing.T) {
	active := namingStatusItem("101", "开发中")
	active.Status = "开发中"
	done := namingStatusItem("102", "历史补建")
	done.Status = "已验收"
	view := &requirementBatchView{rows: requirementBatchRows([]application.Requirement{active, done}, nil, "")}
	if len(view.rows) != 2 || view.rows[0].completed.Peek() || !view.rows[1].completed.Peek() {
		t.Fatal("expected active and completed rows")
	}
	view.selectAll(true)
	if !view.rows[0].selected.Peek() || view.rows[1].selected.Peek() {
		t.Fatal("all must include only unfinished requirements by default")
	}
	if !view.rows[1].selectable() {
		t.Fatal("completed requirements must still allow explicit backfill")
	}
	view.rows[1].selected.Set(true)
	view.selectAll(true)
	if selected, _ := view.selectionCounts(); selected != 2 {
		t.Fatal("select all discarded an explicitly selected completed requirement")
	}
	view.selectAll(false)
	if selected, _ := view.selectionCounts(); selected != 0 {
		t.Fatal("cancel all did not clear completed selection")
	}
}

func TestRequirementBatchRechecksStatusAfterOpening(t *testing.T) {
	s := newApp(requirementBatchTestBackend{}, Options{CapturePath: "isolated-batch-create"})
	s.page, s.loading = "requirements", false
	state := &s.requirementUnit.state
	state.requirementsSelectedSprintKey = "sprint-a"
	items := []application.Requirement{
		namingStatusItem("101", "状态变更"),
		namingStatusItem("102", "继续开发"),
		namingStatusItem("103", "手工补建"),
	}
	items[0].Status, items[1].Status, items[2].Status = "开发中", "开发中", "已验收"
	state.requirements = items
	s.openRequirementBatch()
	view := state.batchCreate
	if view == nil {
		t.Fatal("batch dialog did not open")
	}
	tester := ui.NewTester(func() { s.renderRequirementBatchDialog(setTheme(false)) }, 700, 580)
	for _, label := range []string{"选择 手工补建", "全选可创建项", "文件夹名 状态变更"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("保留自定义名称")
	items[0].Status = "已验收"

	// The submit path must reconcile even if the window has not been
	// repainted since the single-item refresh completed.
	if got := view.rowsForSubmit(items, nil); len(got) != 0 {
		t.Fatalf("stale selection reached submission: %v", got)
	}
	s.syncRequirementBatchDialog()
	tester.Frame()
	if !tester.HasText("创建 2 个任务") || !tester.HasText("请手动重新选择补建") ||
		view.rows[0].name.Peek() != "保留自定义名称" || view.rows[0].selected.Peek() ||
		!view.rows[2].selected.Peek() {
		t.Fatalf("status refresh lost a draft, a backfill, or the review prompt: %v", tester.Texts())
	}
	if retry := view.rowsForSubmit(items, view.rows[0]); len(retry) != 0 {
		t.Fatal("row retry bypassed confirmation")
	}
	if err := tester.Click("选择 状态变更"); err != nil {
		t.Fatal(err)
	}
	if got := view.rowsForSubmit(items, nil); len(got) != 3 {
		t.Fatalf("explicit backfill failed after refresh: %d", len(got))
	}
}

func TestRequirementBatchFinishesPartialResultsAndAllowsFailedRetry(t *testing.T) {
	s := newApp(requirementBatchTestBackend{}, Options{CapturePath: "isolated-batch-create"})
	s.page, s.loading = "requirements", false
	state := &s.requirementUnit.state
	state.requirementsSelectedSprintKey = "sprint-a"
	state.requirements = []application.Requirement{
		namingStatusItem("101", "已保存的任务"), namingStatusItem("102", "需要重试"),
		namingStatusItem("103", "等待中的任务"), namingStatusItem("104", "已并发关联"),
	}
	s.openRequirementBatch()
	view := state.batchCreate
	view.started.Set(true)
	view.running.Set(true)
	view.selectAll(true)
	tester := ui.NewTester(func() { s.renderRequirementBatchDialog(setTheme(false)) }, 800, 600)
	results := []application.TaskBatchRowResult{
		{Index: 0, Result: application.OperationResult[domain.TaskManifest]{
			Data: domain.TaskManifest{TaskDirectoryName: "已保存的任务"}, Text: "工具打开失败",
		}},
		{Index: 1, Err: errors.New("文件夹已存在")},
		{Index: 3, Err: workspace.ErrRequirementTaskAlreadyAssociated},
	}
	view.finish(view.rows, results, context.Canceled, nil)
	tester.Frame()
	if view.running.Peek() || !view.rows[0].outcome.Peek().created || view.rows[0].selectable() || view.rows[0].selected.Peek() ||
		!view.rows[1].outcome.Peek().failed || !view.rows[1].selectable() || !view.rows[2].selectable() || view.rows[3].selectable() {
		t.Fatal("partial success, retry eligibility, or cancellation not retained")
	}
	if view.message.Peek() != "已创建 1 个，1 个失败，1 个已关联，已跳过。已停止本批操作。部分任务有后续操作提示" {
		t.Fatalf("unexpected summary: %q", view.message.Peek())
	}
	_, saved := tester.AccessByRole(ui.RoleTextField, "文件夹名 已保存的任务")
	_, linked := tester.AccessByRole(ui.RoleTextField, "文件夹名 已并发关联")
	_, failed := tester.AccessByRole(ui.RoleTextField, "文件夹名 需要重试")
	_, pending := tester.AccessByRole(ui.RoleTextField, "文件夹名 等待中的任务")
	if saved || linked || !failed || !pending ||
		!tester.HasExactText("文件夹已存在") || !tester.HasExactText("重试") {
		t.Fatalf("unexpected batch rows after partial results: %v", tester.Texts())
	}
	state.requirementsSelectedSprintKey = "sprint-b"
	s.refreshRequirementDesktop()
	if state.batchCreate != nil {
		t.Fatal("old dialog survived Sprint change")
	}
}
