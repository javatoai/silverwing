package desktop

import (
	"fmt"
	"slices"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const uatBatchReleaseLabel = "批量发布"

const (
	uatBatchPreviewLabel = "检查发布目标"
	uatBatchConfirmLabel = "确认发布"
)

func (s *app) uatBatchActionTargets(history *tagHistoryViewState, group tagHistoryGroup) ([]uatBatchTarget, string, bool) {
	scope := s.tagBatchReleaseScope(group.Item.GroupID)
	if group.Item.BatchID == nil || !s.tagBatchReleaseCurrent(scope, history) || !s.integrationReady("genbu") {
		return nil, "", false
	}
	records := s.tagBatchReleaseRecords(history.TaskID, scope.groupID)
	if len(records) != len(group.Item.Operations) {
		return nil, "批次记录不完整，请刷新 Tag 历史", false
	}
	targets, reason := s.tagBatchReleaseTargets(records, scope.groupID, true)
	if len(targets) == 1 && targets[0].unavailable == "" && slices.ContainsFunc(group.Visible, func(record application.TagRecord) bool {
		return record.ID == targets[0].item.OperationID
	}) {
		return nil, "", false
	}
	if reason == "" && len(targets) != 0 && !slices.ContainsFunc(targets, func(target uatBatchTarget) bool { return target.unavailable == "" }) {
		// The action covers the full batch. A filtered card must not show
		// a different service's failure below the visible record.
		reason = "此批次暂无可发布到 UAT 的记录"
		for _, target := range targets {
			if slices.ContainsFunc(group.Visible, func(record application.TagRecord) bool {
				return record.ID == target.item.OperationID
			}) {
				reason = target.service + " · " + target.unavailable
				break
			}
		}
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
	if d == nil {
		return
	}
	// Publish a revision to the controls only after the rows, selection and
	// preflight all reflect the same history snapshot.
	changes := ui.NewSignal(uint64(0))
	open := ui.NewSignal(true)
	close := func() {
		open.Set(false)
		s.closeUATBatchDialog(d)
		s.refreshDesktop()
	}
	ui.Watch(s.desktopState().changes.Get, func(revision, _ uint64) {
		if !s.syncUATBatchDialog(d) {
			close()
			return
		}
		changes.Set(revision)
	})
	if !d.open {
		return
	}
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
	editing := func() bool {
		changes.Get()
		return d.open && !d.completed && d.previewRequest == nil && len(d.confirmed) == 0 && !submitting()
	}
	previewed := func() bool {
		changes.Get()
		return len(d.confirmed) != 0 && !submitting() && !d.completed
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
			ui.Show(editing, func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
					taskServiceDetailAction(p, "全选可发布项").OnClick(func() {
						for _, target := range d.targets {
							d.selected[target.item.OperationID] = target.unavailable == ""
						}
						d.changeSelection()
						s.refreshDesktop()
					})
					taskServiceDetailAction(p, "清空选择").OnClick(func() {
						clear(d.selected)
						d.changeSelection()
						s.refreshDesktop()
					})
					ui.Text(func() string {
						changes.Get()
						return fmt.Sprintf("已选 %d / %d 项", len(d.selectedTargets()), len(d.targets))
					}).Style(style.FontSize(12), style.TextColor(p.muted))
				})
			})
			ui.Show(previewed, func() {
				label("请核对所选目标。需要启用的 UAT 发布开关会随确认提交。", 12, p.muted).Style(style.Wrap(true))
			})
			for i := range d.targets {
				type rowState struct {
					target                       uatBatchTarget
					outcome                      uatBatchRowOutcome
					showPods, selectable, chosen bool
				}
				ui.DynamicOn(func() rowState {
					changes.Get()
					target := d.targets[i]
					state := rowState{target: target}
					if i < len(d.rows) {
						state.outcome = d.rows[i]
					}
					state.showPods = d.completed && (state.outcome.status == "submitted" || state.outcome.status == "unknown")
					state.selectable = editing() && target.unavailable == ""
					state.chosen = d.selected[target.item.OperationID]
					return state
				}, func(state rowState) {
					target := state.target
					var showPods func()
					if state.showPods {
						showPods = func() {
							s.openLinkedUATPods(target.item.ServiceID, func() bool { return len(s.activeUATBatchTargets(d)) != 0 })
							s.refreshDesktop()
						}
					}
					var selectTarget func(bool)
					if state.selectable {
						selectTarget = func(checked bool) {
							d.selected[target.item.OperationID] = checked
							d.changeSelection()
							s.refreshDesktop()
						}
					}
					renderUATBatchTarget(p, target, state.outcome, state.chosen, selectTarget, showPods)
				})
			}
		}, func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Justify(style.End)).Children(func() {
				ui.Show(func() bool { return submitting() || d.completed }, func() {
					ui.Button("关闭").Key("uat-batch-close").OnClick(close)
				}, func() {
					ui.Show(previewed, func() {
						ui.Button("修改选择").Key("uat-batch-edit").OnClick(func() { d.changeSelection(); s.refreshDesktop() })
						uatPrimaryButton("uat-batch-submit", uatBatchConfirmLabel, func() bool {
							changes.Get()
							return !d.open || s.busy || s.taskServicesUnit.uatWriteRunning()
						}).OnClick(func() { s.submitUATBatchRelease(d) })
					}, func() {
						ui.Button("取消").Key("uat-batch-cancel").OnClick(close)
						uatPrimaryButton("uat-batch-preview", uatBatchPreviewLabel, func() bool {
							changes.Get()
							return !editing() || s.busy || s.taskServicesUnit.uatWriteRunning() || len(d.selectedTargets()) == 0
						}).OnClick(func() { s.previewUATBatchRelease(d) })
					})
				})
			})
		})
	})
}

func renderUATBatchTarget(p palette, target uatBatchTarget, outcome uatBatchRowOutcome, chosen bool, selectTarget func(bool), showPods func()) {
	ui.Column().Key(target.item.OperationID).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(8, 10), style.Gap(4), style.Background(p.soft), style.Radius(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
			if selectTarget != nil {
				selected := ui.NewSignal(chosen)
				ui.Checkbox(selected, "").Key("uat-batch-select-" + target.item.OperationID).
					Label("发布 " + target.service + " · " + target.item.Tag).
					OnChange(func() { selectTarget(selected.Peek()) })
			}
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
			case "unselected":
				label("未选择", 12, p.muted).Style(style.NoWrap(true))
			}
			if showPods != nil {
				taskServiceDetailAction(p, "查看 Pod").Label("查看 Pod · " + target.service).OnClick(showPods)
			}
		})
		if target.unavailable != "" {
			label(target.unavailable, 12, p.muted).Style(style.Wrap(true))
		}
		if outcome.status == "preview" {
			result := outcome.release
			label(fmt.Sprintf("命名空间 %s · Pod Group %s (#%d) · 计划副本 %d", result.Namespace, result.Group, result.GroupID, result.PodCount), 12, p.text).Style(style.Wrap(true))
			if result.EnableStatus == "required" {
				label("需要开启 UAT 发布开关", 12, p.amber).Style(style.Wrap(true))
			}
		}
		if outcome.detail != "" {
			label(outcome.detail, 12, p.muted).Style(style.Wrap(true)).Selectable()
		}
	})
}
