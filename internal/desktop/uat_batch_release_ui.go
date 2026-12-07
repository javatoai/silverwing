package desktop

import (
	"fmt"
	"slices"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const uatBatchReleaseLabel = "批量发布"

func (s *app) uatBatchActionTargets(history *tagHistoryViewState, group tagHistoryGroup) ([]uatBatchTarget, string, bool) {
	scope := s.tagBatchReleaseScope(group.Item.GroupID)
	if group.Item.BatchID == nil || !s.tagBatchReleaseCurrent(scope, history) || !s.integrationReady("genbu") {
		return nil, "", false
	}
	records := s.tagBatchReleaseRecords(history.TaskID, scope.groupID)
	if len(records) != len(group.Item.Operations) {
		return nil, "批次记录不完整，请刷新 Tag 历史", false
	}
	targets, reason := s.tagBatchReleaseTargets(records, scope.groupID)
	if len(targets) == 1 && slices.ContainsFunc(group.Visible, func(record application.TagRecord) bool {
		return record.ID == targets[0].item.OperationID
	}) {
		return nil, "", false
	}
	return targets, reason, len(targets) != 0 || reason != ""
}

func (s *app) renderUATBatchActions(p palette, history *tagHistoryViewState, group tagHistoryGroup) {
	changes := s.desktopState().changes
	reason := func() string {
		changes.Get()
		_, unavailable, _ := s.uatBatchActionTargets(history, group)
		if unavailable == "" && (s.busy || s.taskServicesUnit.uatWriteRunning()) {
			return "有操作正在执行"
		}
		return unavailable
	}
	ui.Show(func() bool {
		changes.Get()
		_, _, visible := s.uatBatchActionTargets(history, group)
		return visible
	}, func() {
		reactiveTagAction(p, "uat-batch-release", "", uatBatchReleaseLabel, true, func() bool { return reason() != "" }).
			FocusRing(true).Label(uatBatchReleaseLabel + " · " + group.Item.GroupID).Description(reason).
			Tooltip(func() string { return firstNonEmpty(reason(), "批量发布到 UAT") }).OnClick(func() {
			targets, unavailable, _ := s.uatBatchActionTargets(history, group)
			if unavailable == "" && len(targets) != 0 {
				s.openUATBatchRelease(history, group, targets)
			}
		})
	})
}

func (s *app) renderUATBatchDialog(p palette) {
	d := s.taskServicesUnit.uatBatchDialog
	if !s.uatBatchDialogCurrent(d) {
		s.closeUATBatchDialog(d)
		return
	}
	changes := s.desktopState().changes
	open := ui.NewSignal(true)
	close := func() {
		open.Set(false)
		s.closeUATBatchDialog(d)
		s.refreshDesktop()
	}
	ui.Watch(func() bool {
		changes.Get()
		return s.uatBatchDialogCurrent(d)
	}, func(current, _ bool) {
		if !current {
			close()
		}
	})
	title := func() string {
		changes.Get()
		if d.completed {
			return "UAT 批量发布结果"
		}
		return "UAT 批量发布"
	}
	scope := fmt.Sprintf("%s · UAT · %d 项", d.title, len(d.targets))
	submitting := func() bool {
		changes.Get()
		return s.taskServicesUnit.uatBatchSubmission == d
	}
	if d.scroll == nil {
		d.scroll = ui.NewScrollState()
	}
	// The linked read-only dialog owns focus until the user returns to the receipt.
	ui.Show(func() bool {
		changes.Get()
		linked := s.taskServicesUnit.linked
		return linked == nil || !s.taskServiceDialogCurrent(linked, linked.dialog)
	}, func() {
		renderUATActionDialog(p, "uat-batch-dialog", title, scope, open, d.scroll, close, func() {
			ui.Show(func() bool { changes.Get(); return d.failure != "" }, func() {
				ui.Text(func() string { changes.Get(); return d.failure }).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true)).Selectable()
			})
			ui.Show(func() bool { changes.Get(); return d.previewRequest != nil }, func() {
				label("正在准备发布…", 12, p.muted)
			}, func() {
				ui.Show(submitting, func() { label("正在提交…", 12, p.muted) })
			})
			for i, target := range d.targets {
				type rowState struct {
					outcome  uatBatchRowOutcome
					showPods bool
				}
				ui.DynamicOn(func() rowState {
					changes.Get()
					var state rowState
					if i < len(d.rows) {
						state.outcome = d.rows[i]
					}
					state.showPods = d.completed && (state.outcome.status == "submitted" || state.outcome.status == "unknown")
					return state
				}, func(state rowState) {
					var showPods func()
					if state.showPods {
						showPods = func() {
							s.openLinkedUATPods(target.item.ServiceID, func() bool { return s.uatBatchDialogCurrent(d) })
							s.refreshDesktop()
						}
					}
					renderUATBatchTarget(p, target, state.outcome, showPods)
				})
			}
		}, func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Justify(style.End)).Children(func() {
				ui.Show(func() bool { return submitting() || d.completed }, func() {
					ui.Button("关闭").Key("uat-batch-close").OnClick(close)
				}, func() {
					ui.Button("取消").Key("uat-batch-cancel").OnClick(close)
					uatPrimaryButton("uat-batch-submit", uatBatchReleaseLabel, func() bool {
						changes.Get()
						return !d.open || s.busy || d.previewRequest != nil || s.taskServicesUnit.uatWriteRunning()
					}).OnClick(func() { s.previewUATBatchRelease(d) })
				})
			})
		})
	})
}

func renderUATBatchTarget(p palette, target uatBatchTarget, outcome uatBatchRowOutcome, showPods func()) {
	ui.Column().Key(target.item.OperationID).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(8, 10), style.Gap(4), style.Background(p.soft), style.Radius(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				label(target.service, 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
				label(target.item.Tag, 12, p.muted).Style(style.Wrap(true)).Selectable()
			})
			switch outcome.status {
			case "submitted":
				label("已提交", 12, p.green).Style(style.NoWrap(true))
			case "not-sent":
				label("未提交", 12, p.danger).Style(style.NoWrap(true))
			case "unknown":
				label("结果待确认", 12, p.amber).Style(style.NoWrap(true))
			}
			if showPods != nil {
				taskServiceDetailAction(p, "查看 Pod").Label("查看 Pod · " + target.service).OnClick(showPods)
			}
		})
		if outcome.detail != "" {
			label(outcome.detail, 12, p.muted).Style(style.Wrap(true)).Selectable()
		}
	})
}
