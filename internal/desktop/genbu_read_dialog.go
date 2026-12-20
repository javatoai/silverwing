package desktop

import (
	"context"
	"fmt"
	"slices"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type genbuReadRequest struct {
	cancel context.CancelFunc
}

func cancelGenbuRead(slot **genbuReadRequest) {
	if request := *slot; request != nil {
		*slot = nil
		request.cancel()
	}
}

func (s *app) runGenbuRead(slot **genbuReadRequest, current func() bool, action application.Action, publish func(application.ActionResult, error)) {
	defer s.publishGenbuReadDialogs()
	cancelGenbuRead(slot)
	if !current() || s.taskServicesUnit.stopped {
		return
	}
	win, backend := s.win, s.backend
	if win == nil || win.IsDestroyed() || backend == nil {
		publish(application.ActionResult{}, fmt.Errorf("Genbu 查询窗口或后端不可用"))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &genbuReadRequest{cancel: cancel}
	*slot = request
	wg := &s.taskServicesUnit.wg
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		result, err := executeServiceOperation(ctx, backend, action)
		if ctx.Err() != nil || win.IsDestroyed() {
			return
		}
		done := make(chan struct{})
		s.postDesktop(win, func() {
			defer close(done)
			defer s.publishGenbuReadDialogs()
			if ctx.Err() != nil || *slot != request {
				return
			}
			*slot = nil
			if current() {
				publish(result, err)
			}
		})
		select {
		case <-done:
		case <-ctx.Done():
		}
	}()
}

func genbuReadData[T any](result application.ActionResult, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	value, ok := result.Data.(T)
	if !ok {
		return zero, fmt.Errorf("无法识别 Genbu 查询结果")
	}
	return value, nil
}

type genbuServiceReadScope struct {
	view  *taskServicesView
	row   *taskServiceRow
	epoch uint64
}

func (s *app) genbuServiceReadCurrent(scope genbuServiceReadScope) bool {
	v, row := scope.view, scope.row
	return row != nil && row.genbuName != "" && s.taskServicesCurrent(v) &&
		v.epoch == scope.epoch && row.environment == v.environment && slices.Contains(v.rows, row)
}

func (s *app) openTagHistoryBuildLog(state *tagHistoryViewState, record application.TagRecord) {
	cfg, err := s.readSnapshotAppConfig()
	if err != nil || state == nil || record.ID == "" || record.TaskID != state.TaskID {
		return
	}
	service, err := cfg.Service(record.ServiceID)
	if err != nil || !service.GenbuProbeEnabled || service.GenbuServiceName == "" {
		return
	}
	scope, page := s.tagJobScope(), s.page
	current := func() bool {
		if (page != "tasks" && page != "archive") || s.page != page || s.tab != taskTagTab ||
			!s.tagHistoryStateCurrent(state) || s.tagJobScope() != scope {
			return false
		}
		return slices.ContainsFunc(s.snapshot.TagHistory, func(item application.TagRecord) bool {
			return item.TaskID == record.TaskID && item.ID == record.ID && item.CreatedAt == record.CreatedAt &&
				item.ServiceID == record.ServiceID && item.ModuleID == record.ModuleID && item.Tag == record.Tag &&
				domain.TagGenbuProbeEligible(domain.TagOperationState(item.State), item.Tag)
		})
	}
	if !current() {
		return
	}
	s.openGenbuBuildLog(firstNonEmpty(record.ServiceName, record.ServiceID), service.GenbuServiceName, "测试", record.Tag, current,
		application.Action{Kind: "tag.history.build-log", TaskID: record.TaskID, ServiceID: record.ServiceID,
			ModuleID: record.ModuleID, Payload: s.tagHistoryRecordPayload(record)})
}

func productionTagRecordCurrent(current *production.Batch, b production.Batch, tag production.Tag) bool {
	if current == nil || current.ID != b.ID || current.Target != b.Target {
		return false
	}
	return slices.ContainsFunc(current.Tags, func(item production.Tag) bool {
		return item.Name == tag.Name && item.Commit == tag.Commit && item.Object == tag.Object
	})
}

func (s *app) openProductionBuildLog(b production.Batch, tag production.Tag, currentBatch func() *production.Batch) {
	state := s.releaseUnit.state.production
	if !s.productionAvailable() || state == nil || b.ID == "" || tag.Name == "" || b.Target.GenbuService == "" {
		return
	}
	home, config := state.loadedHome, state.configScope
	current := func() bool {
		return s.releaseUnit.state.production == state && state.loadedHome == home && state.configScope == config &&
			!state.deletedBatches[b.ID] && productionTagRecordCurrent(currentBatch(), b, tag)
	}
	if !current() {
		return
	}
	s.openGenbuBuildLog(firstNonEmpty(b.Target.ServiceName, b.Target.ServiceID), b.Target.GenbuService, "PROD", tag.Name, current,
		application.Action{Kind: "production.build-log", Payload: map[string]any{"batchId": b.ID, "tag": tag.Name}})
}

func (s *app) closeGenbuReadDialogs() {
	if s.genbuBuildLog == nil && s.genbuApprovals == nil {
		return
	}
	defer s.publishGenbuReadDialogs()
	if d := s.genbuBuildLog; d != nil {
		s.genbuBuildLog = nil
		d.open = false
		if d.cancelPoll != nil {
			d.cancelPoll()
			d.cancelPoll = nil
		}
		cancelGenbuRead(&d.logRequest)
		d.text, d.preview = "", nativeCodePreviewState{}
	}
	if d := s.genbuApprovals; d != nil {
		s.genbuApprovals = nil
		d.open = false
		cancelGenbuRead(&d.listRequest)
		cancelGenbuRead(&d.detailRequest)
		d.list, d.detail = production.GenbuApprovalPage{}, production.GenbuApprovalDetail{}
		d.comparison, d.comparisonFile = nil, ""
		d.metadataOpen = false
	}
}

func (s *app) genbuReadChanges() *ui.Signal[uint64] {
	if s.genbuReadRevision == nil {
		s.genbuReadRevision = ui.NewSignal(uint64(0))
	}
	return s.genbuReadRevision
}

func (s *app) publishGenbuReadDialogs() {
	if s.genbuReadRevision != nil {
		s.genbuReadRevision.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (s *app) renderGenbuReadDialogs(p palette) {
	changed := s.genbuReadChanges()
	current := func() bool {
		changed.Get()
		if s.shell != nil {
			s.shell.changes.Get()
		}
		switch {
		case s.genbuBuildLog != nil:
			return s.genbuBuildLogCurrent(s.genbuBuildLog)
		case s.genbuApprovals != nil:
			return s.genbuApprovalsCurrent(s.genbuApprovals)
		default:
			return false
		}
	}
	ui.Watch(current, func(valid, _ bool) {
		if !valid && (s.genbuBuildLog != nil || s.genbuApprovals != nil) {
			s.closeGenbuReadDialogs()
		}
	})
	ui.DynamicOn(func() *genbuBuildLogDialogState {
		if current() {
			return s.genbuBuildLog
		}
		return nil
	}, func(d *genbuBuildLogDialogState) {
		if d != nil {
			s.renderGenbuBuildLogDialog(p, d)
		}
	})
	ui.DynamicOn(func() *genbuApprovalsDialogState {
		if current() {
			return s.genbuApprovals
		}
		return nil
	}, func(d *genbuApprovalsDialogState) {
		if d != nil {
			s.renderGenbuApprovalsDialog(p, d)
		}
	})
}

func genbuReadDialog(p palette, key string, title func() string, scope string, closeDialog func(), content func(ui.Element)) {
	c := ui.Current()
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(open, wasOpen bool) {
		if !open && wasOpen {
			closeDialog()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
		panel.Key(key).Style(
			style.Width(func() style.Length { return style.Px(max(1, c.Size().Get().Width*.85)) }),
			style.Height(func() style.Length { return style.Px(max(1, c.Size().Get().Height*.88)) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16)).
			Label(title).Description(scope).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					ui.Text(title).Style(style.FontSize(17), style.TextColor(p.text), style.FontWeight(600))
					label(scope, 12, p.muted).Style(style.SingleLine(true)).Tooltip(scope)
				})
				iconButton(key+"-close", "close", "关闭", p).OnClick(closeDialog)
			})
			ui.Divider()
			content(panel)
		})
	})
}

func genbuReadPagination(p palette, page, size, total int, showTotal, disabled bool, move func(int)) {
	pages := 1
	if total > 0 && size > 0 {
		pages = (total-1)/size + 1
	}
	ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
		pageLabel := fmt.Sprintf("第 %d / %d 页", page, pages)
		if showTotal {
			pageLabel += fmt.Sprintf(" · 共 %d 条", total)
		}
		label(pageLabel, 11, p.muted).Style(style.Grow(1), style.NoWrap(true))
		ui.Button("上一页").Key("previous").Disabled(disabled || page <= 1).OnClick(func() {
			move(page - 1)
		})
		ui.Button("下一页").Key("next").Disabled(disabled || page >= pages).OnClick(func() {
			move(page + 1)
		})
	})
}
