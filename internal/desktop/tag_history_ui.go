package desktop

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func (s *app) renderTagHistory(p palette) {
	s.renderTaskTagHistory(p, s.taskUnit.currentTask())
}

func (s *app) replicaTags(p palette) {
	s.renderTaskTagHistory(p, s.taskUnit.currentTask())
}

const (
	tagHistoryActionHeight = 28
	tagHistoryPublishWidth = 104
)
const tagHistoryWideContentWidth = 650

func (s *app) renderTaskTagHistory(p palette, t task) {
	if t.id == "" {
		emptyPanel(p, "没有研发任务", "请先选择需求对应的研发任务。")
		return
	}
	state := s.ensureTaskTagHistoryView(t)
	changes := s.desktopState().changes
	records := ui.NewMemoFunc(func() []application.TagRecord {
		changes.Get()
		return s.taskTagHistoryRecords(t.id)
	}, func(a, b []application.TagRecord) bool { return reflect.DeepEqual(a, b) })
	groups := ui.NewMemoFunc(func() []tagHistoryGroup {
		return filterTagHistory(records.Get(), "", false)
	}, func(a, b []tagHistoryGroup) bool { return reflect.DeepEqual(a, b) })
	ui.WatchFunc(groups.Get, func(current, _ []tagHistoryGroup) {
		if s.reconcileTagHistorySelection(state, current) {
			changes.Update(func(revision uint64) uint64 { return revision + 1 })
		}
	}, func(a, b []tagHistoryGroup) bool { return reflect.DeepEqual(a, b) })
	probeError := func() string {
		changes.Get()
		if s.integrationReady("genbu") && slices.ContainsFunc(records.Get(), s.tagServiceProbeEnabled) {
			if message := strings.TrimSpace(*s.input(tagGenbuTaskErrorKey(t.id), "")); message != "" {
				return "Genbu 刷新失败：" + message
			}
		}
		return ""
	}
	historyError := func() string { changes.Get(); return state.Error }
	errorColor := func() style.Color { changes.Get(); return tagStatusErrorColor(s.dark) }
	pending := ui.NewMemoFunc(func() []tagPendingCard {
		changes.Get()
		return s.visibleTagPendingCards()
	}, func(a, b []tagPendingCard) bool { return reflect.DeepEqual(a, b) })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(8, 28, 28, 8), style.Gap(10)).Children(func() {
		ui.Show(func() bool { return probeError() != "" }, func() {
			ui.Text(probeError).Style(style.FontSize(12), style.TextColor(errorColor), style.Wrap(true))
		})
		ui.Show(func() bool { return historyError() != "" }, func() {
			ui.Text(historyError).Style(style.FontSize(12), style.TextColor(errorColor), style.Wrap(true))
		})
		list := ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Gap(10)).Label("Tag 历史列表")
		canvas := list.Size()
		reserveReleaseColumn := ui.NewMemo(func() bool {
			changes.Get()
			return canvas.Get().Width >= tagHistoryWideContentWidth && slices.ContainsFunc(records.Get(), func(record application.TagRecord) bool {
				_, reason := s.tagUATPodService(record)
				return reason == ""
			})
		})
		list.Children(func() {
			ui.For(pending, func(card tagPendingCard) string { return card.pending.Nonce }, func(card tagPendingCard) {
				renderPendingTagSubmission(p, card)
			})
			ui.Show(func() bool { return len(groups.Get()) == 0 && len(pending.Get()) == 0 }, func() {
				emptyPanel(p, "没有构建记录", "创建 Tag 后可在这里查看历史记录。")
			})
			ui.For(groups, func(group tagHistoryGroup) string { return group.Item.GroupID }, func(group tagHistoryGroup) {
				s.renderTagHistoryGroup(p, state, group, reserveReleaseColumn.Get)
			})
			s.renderTagHistoryActions(p, state, groups)
		})
	})
	s.renderTagHistoryDeleteDialog(p, state)
}

func (s *app) renderTagHistoryActions(p palette, state *tagHistoryViewState, groups *ui.Memo[[]tagHistoryGroup]) {
	changes := s.desktopState().changes
	busy := func() bool { changes.Get(); return s.busy }
	managing := func() bool { changes.Get(); return state.Managing }
	count := func() int { changes.Get(); return len(state.Selected) }
	noGroups := func() bool { return busy() || len(groups.Get()) == 0 }
	ui.Row().Key(tagHistoryActionsKey(state)).Style(
		style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Center),
	).Label("Tag 历史操作").Children(func() {
		ui.Show(managing, func() {
			allSelected := ui.NewSignal(false)
			ui.Watch(func() bool {
				changes.Get()
				current := groups.Get()
				return len(current) > 0 && !slices.ContainsFunc(current, func(group tagHistoryGroup) bool {
					return !state.Selected[group.Item.GroupID]
				})
			}, func(selected, _ bool) { allSelected.Set(selected) })
			ui.Checkbox(allSelected, "全选").Key("tag-history-select-visible").Style(style.NoShrink(true)).
				Disabled(noGroups).OnChange(func() {
				if !s.tagHistoryStateCurrent(state) {
					return
				}
				for _, group := range groups.Get() {
					if allSelected.Peek() {
						state.Selected[group.Item.GroupID] = true
					} else {
						delete(state.Selected, group.Item.GroupID)
					}
				}
				s.refreshDesktop()
			})
			ui.Text(func() string { return fmt.Sprintf("已选 %d 批", count()) }).Style(
				style.FontSize(11), style.TextColor(p.muted), style.Grow(1), style.NoWrap(true),
			)
		})
		reactiveTagAction(p, "refresh", "refresh", "刷新", false, busy).FocusRing(true).OnClick(func() {
			s.requestTagHistoryRefresh()
			s.refreshDesktop()
		})
		ui.Show(managing, func() {
			reactiveTagAction(p, "delete-selected", "delete", "删除所选", false, func() bool { return busy() || count() == 0 }).
				FocusRing(true).OnClick(func() { s.beginTagHistoryDelete(false) })
			danger := p
			danger.text = p.danger
			reactiveTagAction(danger, "clear-history", "delete", "清空该任务历史", false, noGroups).
				FocusRing(true).OnClick(func() { s.beginTagHistoryDelete(true) })
			reactiveTagAction(p, "management-done", "check", "完成", false, busy).FocusRing(true).OnClick(func() {
				state.Managing = false
				clear(state.Selected)
				state.DeleteOpen = false
				s.refreshDesktop()
			})
		}, func() {
			reactiveTagAction(p, "manage-history", "settings", "管理历史", false, noGroups).FocusRing(true).OnClick(func() {
				state.Managing = true
				clear(state.Selected)
				s.refreshDesktop()
			})
		})
	})
}

func (s *app) renderTagHistoryGroup(p palette, state *tagHistoryViewState, group tagHistoryGroup, reserveReleaseColumn func() bool) {
	changes := s.desktopState().changes
	card := ui.Column().Key(group.Item.GroupID).Style(
		style.Width(style.Fill), style.Padding(8, 12), style.Gap(4), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
	).Label("Tag 批次 · " + group.Item.GroupID)
	ui.Watch(changes.Get, func(_, _ uint64) {
		if s.consumeTagBatchFocus(group.Item.GroupID) {
			card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	card.Children(func() {
		for i, record := range group.Visible {
			if i > 0 {
				ui.Divider()
			}
			// Keep the batch footer below all the service records.
			s.renderTagHistoryRecord(p, state, record, reserveReleaseColumn)
		}
		ui.Divider()
		s.renderTagHistoryBatchInfo(p, state, group)
	})
}

func (s *app) renderTagHistoryBatchInfo(p palette, state *tagHistoryViewState, group tagHistoryGroup) {
	c := ui.Current()
	changes := s.desktopState().changes
	groupID := group.Item.GroupID
	busy := func() bool { changes.Get(); return s.busy }
	ui.Row().Style(
		style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Center),
	).Label("Tag 批次信息 · " + groupID).Children(func() {
		ui.Show(func() bool { changes.Get(); return state.Managing }, func() {
			selected := ui.NewSignal(state.Selected[groupID])
			ui.Watch(func() bool { changes.Get(); return state.Selected[groupID] }, func(checked, _ bool) { selected.Set(checked) })
			ui.Checkbox(selected, "").Key("group-select").Style(style.NoShrink(true)).Disabled(busy).Label("选择批次 " + groupID).
				Tooltip(fmt.Sprintf("选择整个批次（%d 条记录）", len(group.Item.Operations))).OnChange(func() {
				if !s.tagHistoryStateCurrent(state) {
					return
				}
				if selected.Peek() {
					state.Selected[groupID] = true
				} else {
					delete(state.Selected, groupID)
				}
				s.refreshDesktop()
			})
		})
		ui.Column().Style(style.Grow(1), style.Basis(150), style.MinWidth(0), style.Gap(2)).Children(func() {
			label(tagHistoryBatchTimeLabel(group.Item.CreatedAt), 11, p.muted).Style(style.Wrap(true)).Label("Tag 批次时间 · " + groupID)
			if len(group.Item.Operations) > 1 {
				summary := ui.NewMemo(func() tagHistoryBatchSummary {
					changes.Get()
					return s.tagHistoryBatchSummary(group.Item.Operations)
				})
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Label("Tag 批次状态 · " + groupID).Children(func() {
					ui.Text(func() string { return summary.Get().text() }).Style(
						style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.FontSize(11), style.TextColor(func() style.Color {
							changes.Get()
							if summary.Get().hasFailures() {
								return tagStatusErrorColor(s.dark)
							}
							return p.muted
						}),
					).Tooltip("按服务统计。同一服务的全部 Tag 均成功后计为成功。未核对包括探测未启用、Tag 尚未推送或未获取到状态。")
				})
			}
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			reactiveTagAction(p, "copy-announcement", "copy", "复制发版通知", false, busy).FocusRing(true).
				Label("复制发版通知 · " + groupID).Tooltip("复制整个批次的发版通知").OnClick(func() {
				if s.tagHistoryStateCurrent(state) {
					text, feedback := s.tagReleaseNoticeCopy(state.TaskID, group)
					s.copyTextToClipboard(c, text, feedback)
				}
			})
			s.renderUATBatchActions(p, state, group)
		})
	})
	unavailable := func() string {
		changes.Get()
		_, reason, _ := s.uatBatchActionTargets(state, group)
		return reason
	}
	ui.Show(func() bool { return unavailable() != "" }, func() {
		ui.Text(unavailable).Style(style.FontSize(11), style.TextColor(p.muted), style.Wrap(true))
	})
	progress := ui.NewMemo(func() tagJobProgress { changes.Get(); return s.tagBatchProgress(groupID) })
	ui.Show(func() bool { return progress.Get().Total > 0 }, func() {
		ui.Text(func() string {
			value := progress.Get()
			return fmt.Sprintf("本次操作 %d 项 · 执行中 %d · 完成 %d · 失败 %d", value.Total, value.Running, value.Completed, value.Failed)
		}).Style(style.FontSize(11), style.TextColor(p.muted), style.Wrap(true))
	})
}

func (s *app) tagServiceProbeEnabled(record application.TagRecord) bool {
	cfg, err := s.readSnapshotAppConfig()
	if err != nil {
		return false
	}
	service, err := cfg.Service(record.ServiceID)
	return err == nil && service.GenbuProbeEnabled
}

func (s *app) tagHistorySoleRemote(record application.TagRecord) string {
	task := s.taskUnit.currentTask()
	if task.id == "" || task.id != record.TaskID {
		return ""
	}
	for _, item := range task.workspaces {
		if item.ServiceID == record.ServiceID && item.ModuleID == record.ModuleID {
			return s.workspaceSoleRemote(item)
		}
	}
	return ""
}

func (s *app) renderTagHistoryRecord(p palette, state *tagHistoryViewState, record application.TagRecord, reserveReleaseColumn func() bool) {
	changes := s.desktopState().changes
	type recordState struct {
		genbuEnabled, genbuEligible, recordActive, canRelease, dark bool
		phase, remote, probeError                                   string
	}
	data := func() recordState {
		changes.Get()
		genbuEnabled := s.integrationReady("genbu") && s.tagServiceProbeEnabled(record)
		genbuEligible := genbuEnabled && domain.TagGenbuProbeEligible(domain.TagOperationState(record.State), record.Tag)
		item, _ := s.tagRecordJobItem(record)
		recordActive := item.Busy || item.Queued
		phase := s.tagRecordPhase(record)
		if s.tagHistoryRecordCommandQueued(record) {
			if !recordActive {
				phase = "等待执行"
			}
			recordActive = true
		}
		canRelease := false
		if genbuEligible {
			_, reason := s.tagUATPodService(record)
			canRelease = reason == ""
		}
		return recordState{genbuEnabled, genbuEligible, recordActive, canRelease, s.dark, phase, s.tagHistorySoleRemote(record), s.tagGenbuError(record.ID)}
	}
	ui.DynamicOn(data, func(view recordState) {
		genbuEnabled, genbuEligible, recordActive, phase := view.genbuEnabled, view.genbuEligible, view.recordActive, view.phase
		ui.Column().Key(record.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(5, 0), style.Gap(5)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Start)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(230), style.MinWidth(0), style.Gap(2)).Children(func() {
					name := firstNonEmpty(record.ServiceName, record.ServiceID)
					text := firstNonEmpty(record.Tag, "尚未生成 Tag")
					identity := ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Center))
					if genbuEligible {
						identity.Style(style.MinHeight(tagHistoryActionHeight))
					}
					identity.Children(func() {
						label(name, 13, p.text).Style(style.FontWeight(600), style.Shrink(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(name).Selectable()
						label(text, 13, p.blue).Style(style.FontWeight(600), style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(60)), style.SingleLine(true)).Tooltip(text).Selectable()
					})
					remote := view.remote
					source, target := displayGitBranch(record.SourceBranch, remote), displayGitBranch(record.TargetBranch, remote)
					branches := source + " → " + target
					ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Label("合并分支 · " + record.ID).Tooltip(branches).Children(func() {
						label(source, 11, p.muted).Style(style.Shrink(1), style.MinWidth(0), style.SingleLine(true)).Label("来源分支 · " + record.ID)
						label("→", 11, p.muted).Style(style.NoShrink(true), style.NoWrap(true))
						label(target, 11, p.muted).Style(style.Shrink(1), style.MinWidth(0), style.SingleLine(true)).Label("目标分支 · " + record.ID)
					})
				})
				if genbuEligible {
					s.renderTagHistoryGenbuActions(p, state, record, view.canRelease, reserveReleaseColumn)
				}
			})
			// SUCCESS is the local create/push operation, not the remote build.
			// Its normal detail repeats the service and Tag already shown above.
			compactFailure := tagWorkspaceCheckEligible(record)
			if phase != "" {
				color := p.muted
				if recordActive {
					color = p.blue
				}
				label(phase, 11, color).Style(style.Wrap(true))
			} else if record.State != "SUCCESS" && !compactFailure && !recordActive {
				stateLabel := tagHistoryStateLabel(record.State)
				if record.State == "FAILED" {
					stateLabel = "Tag 创建失败"
				}
				if stateLabel == "" {
					stateLabel = "Tag 状态未知"
				}
				label(stateLabel, 11, p.muted).Style(style.Wrap(true))
			}
			detail := strings.TrimSpace(record.Detail)
			if record.State == "SUCCESS" {
				parts := strings.SplitN(strings.ReplaceAll(detail, "：", ":"), ":", 2)
				if len(parts) == 2 && strings.TrimSpace(parts[0]) == record.ServiceName && strings.TrimSpace(parts[1]) == record.Tag {
					detail = ""
				}
			}
			if detail != "" && !compactFailure && !recordActive {
				label(detail, 12, p.muted).Style(style.Wrap(true), style.LineHeight(1.5))
			}
			if compactFailure && !recordActive {
				s.renderTagConflictCard(p, state, record)
			}
			if genbuEligible {
				renderTagGenbuNotes(p, view.dark, record, view.probeError)
			}
			retryLabel, retryExplanation := tagHistoryRetryPresentation(record)
			retryAvailable := tagHistoryRetryable(record) && (record.RetryKind != "RETAG" || genbuEnabled)
			if retryExplanation != "" && retryAvailable && !compactFailure && !recordActive {
				label(retryExplanation, 12, tagStatusErrorColor(s.dark)).Style(style.Wrap(true), style.LineHeight(1.5))
			}
			if !compactFailure && retryAvailable && !recordActive {
				ui.Row().Style(style.Gap(8)).Children(func() {
					reactiveTagAction(p, "tag-retry-"+record.ID, "refresh", retryLabel, false, func() bool { changes.Get(); return s.tagRecordBusy(record) }).OnClick(func() {
						s.queueTagAction(application.Action{Kind: "tag.retry", TaskID: record.TaskID, ServiceID: record.ServiceID, ModuleID: record.ModuleID, Payload: s.tagHistoryRecordPayload(record)})
					})
				})
			}
		})
	})
}

func (s *app) renderTagHistoryGenbuActions(p palette, state *tagHistoryViewState, record application.TagRecord, canRelease bool, reserveReleaseColumn func() bool) {
	changes := s.desktopState().changes
	ui.Row().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Gap(16), style.Wrap(true), style.Justify(style.End), style.Align(style.Center)).Children(func() {
		renderTagGenbuStages(p, s.dark, record)
		if canRelease {
			text := tagUATReleaseLabel(record)
			target := text + " · " + record.Tag
			reactiveTagAction(p, "tag-uat-release-"+record.ID, "", text, true, func() bool {
				changes.Get()
				return s.busy || s.taskServicesUnit.uatWriteRunning()
			}).FocusRing(true).
				Style(style.Width(tagHistoryPublishWidth), style.Justify(style.Center)).Label(target).Tooltip(target).OnClick(func() {
				s.openTagUATPodAction(state, record)
			})
		} else {
			ui.Show(reserveReleaseColumn, func() {
				ui.Box().Style(style.Width(tagHistoryPublishWidth), style.NoShrink(true))
			})
		}
	})
}

// Pending commands have no job item until the backend acknowledges them.
// Match the record itself; repository-level busy only guards duplicate actions.
func (s *app) tagHistoryRecordCommandQueued(record application.TagRecord) bool {
	view := s.currentTagJobView()
	if view == nil || record.TaskID != s.taskUnit.currentTask().id {
		return false
	}
	for _, command := range view.commands {
		action := command.action
		if (action.Kind == "tag.retry" || action.Kind == "tag.workspace-check") &&
			action.TaskID == record.TaskID && action.ServiceID == record.ServiceID && action.ModuleID == record.ModuleID &&
			payloadString(action.Payload, "operationId") == record.ID {
			return true
		}
	}
	return false
}

func tagHistoryBatchTimeLabel(value string) string {
	if parsed, err := domain.ParseSilverWingTime(strings.TrimSpace(value)); err == nil {
		return "批次创建于 " + parsed.Local().Format("2006-01-02 15:04")
	}
	return "批次创建时间未知"
}
