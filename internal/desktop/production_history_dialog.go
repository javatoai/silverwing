package desktop

import (
	"sort"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionHistoryDialog struct {
	Open, Loading              bool
	View                       *productionView
	State                      *productionUIState
	Selection                  production.Selection
	Home, Scope                string
	ServiceName                string
	Error                      string
	RowErrors                  map[string]string
	SelectedBatchID            string
	selectedTarget             production.Target
	DetailError, DetailMessage string
	ListScroll                 *ui.ScrollState
	request                    *productionWorker
	readOnly                   bool
}

func (s *app) productionHistoryCurrent(d *productionHistoryDialog) bool {
	return d != nil && d.Open && d.View != nil && d.State != nil && s.productionAvailable() && s.releaseUnit.state.production == d.State && d.State.historyDialog == d &&
		s.page == "production" && s.productionView() == d.View && d.View.Selection == d.Selection &&
		s.snapshot.Home == d.Home && s.releaseUnit.state.production.loadedHome == d.Home && s.currentProductionScope() == d.Scope
}

func (s *app) closeProductionHistory(d *productionHistoryDialog) {
	d.Open = false
	if worker := d.request; worker != nil && worker.cancelOnDisable {
		worker.cancel()
		if d.View.request == worker {
			d.View.Busy, d.View.request = false, nil
		}
	}
	if s.releaseUnit.state.production == d.State && d.State.historyDialog == d {
		d.State.historyDialog = nil
		s.pruneProductionHistoricalChoices(d.State)
	}
}

func (s *app) openProductionHistory(v *productionView) {
	if !s.productionAvailable() || v == nil || v.Busy || s.productionView() != v || s.confirmationDialog != nil {
		return
	}
	name := v.Selection.ServiceID
	for _, choice := range s.releaseUnit.state.production.choices {
		if choice.ID == v.Selection.ServiceID {
			name = choice.Name
			break
		}
	}
	d := &productionHistoryDialog{Open: true, View: v, State: s.releaseUnit.state.production, Selection: v.Selection,
		Home: s.snapshot.Home, Scope: s.currentProductionScope(), ServiceName: name, RowErrors: map[string]string{},
		readOnly: s.productionGenbuProbeDisabled(v.Selection.ServiceID)}
	s.releaseUnit.state.production.historyDialog = d
	s.readProductionHistory(d)
}

func (s *app) readProductionHistory(d *productionHistoryDialog) {
	if !s.productionHistoryCurrent(d) || d.View.Busy || s.confirmationDialog != nil {
		return
	}
	d.Error = ""
	// Without a backend, an already loaded snapshot is still readable (also used
	// by offline native previews). Live reads use only the local list action.
	if s.backend == nil {
		return
	}
	s.productionRequestViewFromHistory(d.View, application.Action{Kind: "production.list"}, "", d)
	d.Loading = d.View.Busy
	if !d.Loading {
		d.Error = "暂时无法读取历史批次，请重试。"
	}
}

func (s *app) productionHistoryRecords(d *productionHistoryDialog) []production.Batch {
	var records []production.Batch
	for _, b := range d.State.batches {
		if d.State.includesProductionHistoryBatch(b, d.Selection, d.readOnly) {
			records = append(records, b)
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		a, b := productionBatchOrderTime(records[i]), productionBatchOrderTime(records[j])
		if a.Equal(b) {
			return records[i].ID > records[j].ID
		}
		return a.After(b)
	})
	return records
}

func (state *productionUIState) includesProductionHistoryBatch(b production.Batch, selection production.Selection, readOnly bool) bool {
	return (b.Ended || readOnly) && b.Target.Selection == selection && !state.deletedBatches[b.ID]
}

func (state *productionUIState) productionHistoryCount(selection production.Selection, readOnly bool) int {
	count := 0
	for _, b := range state.batches {
		if state.includesProductionHistoryBatch(b, selection, readOnly) {
			count++
		}
	}
	return count
}

func (s *app) productionHistoryRequestCurrent(d *productionHistoryDialog, action application.Action) bool {
	if !s.productionHistoryCurrent(d) || s.confirmationDialog != nil {
		return false
	}
	switch action.Kind {
	case "production.list":
		return true
	case "production.delete":
		id, _ := action.Payload["batchId"].(string)
		if b := d.record(id); b != nil && action.Payload["confirmed"] == true {
			token, err := production.BatchRecordToken(*b)
			return err == nil && token == action.Payload["recordToken"]
		}
	case "production.refresh-build", "production.reconcile-ended", "production.open-ide":
		b := s.productionHistoryDetail(d)
		return b != nil && b.ID == action.Payload["batchId"]
	}
	return false
}

func (s *app) requestProductionHistoryDetail(d *productionHistoryDialog, b production.Batch, kind string) {
	if current := s.productionHistoryDetail(d); current == nil || current.ID != b.ID || current.Target != b.Target || d.View.Busy {
		return
	}
	d.DetailError, d.DetailMessage = "", ""
	s.productionRequestViewFromHistory(d.View, application.Action{Kind: kind, Payload: map[string]any{"batchId": b.ID}}, "", d)
}

func (s *app) finishProductionHistoryRequest(d *productionHistoryDialog, action application.Action, worker *productionWorker, generation uint64, report production.Report, result application.ActionResult, err error) {
	v := d.View
	if v.request == worker {
		v.Busy, v.request = false, nil
	}
	if d.request == worker {
		d.request = nil
	}
	d.Loading = false
	// A late list must not replace a newly selected service/home/configuration.
	// Deletion cleanup is likewise restricted to its original dialog scope.
	if v.Generation != generation || !s.productionHistoryCurrent(d) {
		return
	}
	if action.Kind == "production.list" {
		if err != nil {
			d.Error = err.Error()
			return
		}
		d.State.replaceBatches(report.Batches)
		d.State.addHistoricalChoices(s.snapshot)
		return
	}
	if action.Kind != "production.delete" {
		b := s.productionHistoryDetail(d)
		if b == nil || b.ID != action.Payload["batchId"] {
			return
		}
		if err != nil {
			if action.Kind == "production.open-ide" {
				s.recordDevelopmentToolUnavailable(err)
			}
			d.DetailError = err.Error()
			return
		}
		if action.Kind != "production.open-ide" {
			if report.Batch == nil || !report.Batch.Ended || report.Batch.ID != b.ID || report.Batch.Target != b.Target {
				d.DetailError = "返回的批次与当前记录不一致，请重新查看。"
				return
			}
			d.State.mergeBatch(*report.Batch)
		}
		d.DetailMessage = result.Message
		return
	}
	id, _ := action.Payload["batchId"].(string)
	if err != nil {
		d.RowErrors[id] = err.Error()
		return
	}
	if !d.State.productionDeleteRecordUnchanged(action) {
		d.RowErrors[id] = "批次记录已变化，请重新读取后核对。"
		return
	}
	delete(d.RowErrors, id)
	s.forgetProductionBatch(d.State, id)
	if id == d.SelectedBatchID {
		d.SelectedBatchID = ""
	}
	s.lastMessage = firstNonEmpty(result.Message, "本地批次记录已删除")
}

func (s *app) renderProductionHistoryDialog(p palette) {
	c := ui.Current()
	state := s.ensureProduction()
	changed := s.productionPresentationState().changed
	ui.DynamicOn(func() *productionHistoryDialog {
		changed.Get()
		if d := state.historyDialog; s.productionHistoryCurrent(d) {
			return d
		}
		return nil
	}, func(d *productionHistoryDialog) {
		if d == nil {
			return
		}
		if d.ListScroll == nil {
			d.ListScroll = ui.NewScrollState()
		}
		open := ui.NewSignal(true)
		closeDialog := s.productionAction(func() { s.closeProductionHistory(d) })
		ui.Watch(open.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				closeDialog()
			}
		})
		drawerWidth := func() style.Length {
			width := c.Size().Get().Width
			if width <= 700 {
				return style.Px(max(1, width))
			}
			return style.Px(max(1, min(float32(530), width*.68)))
		}
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Direction(style.Horizontal), style.Justify(style.End), style.Align(style.Stretch), style.Background(style.RGBA(0, 0, 0, .16)))
			panel.Key("production-history-dialog").Style(style.Width(drawerWidth),
				style.Height(func() style.Length { return style.Px(max(1, c.Size().Get().Height)) }),
				style.MinWidth(0), style.MinHeight(0), style.NoShrink(true), style.Padding(16), style.Gap(12),
				style.Background(p.surface), style.BorderWidth(0, 0, 0, 1), style.BorderColor(p.line)).
				Label("历史批次抽屉").Description(d.ServiceName)
			panel.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.NoShrink(true), style.Align(style.Center)).Children(func() {
					ui.Show(func() bool {
						changed.Get()
						return s.productionHistoryDetail(d) != nil
					}, func() {
						iconButton("production-history-back", "chevron-left", "返回历史批次", p).Disabled(func() bool {
							changed.Get()
							return d.View.Busy || s.productionConfirmationVisible()
						}).OnClick(s.productionAction(func() {
							d.SelectedBatchID = ""
						}))
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
						title := func() string {
							changed.Get()
							if b := s.productionHistoryDetail(d); b != nil {
								return productionHistoryTitle(*b)
							}
							return "历史批次"
						}
						ui.Text(title).Style(style.FontSize(17), style.TextColor(p.text), style.FontWeight(600), style.SingleLine(true)).Tooltip(title)
						label(d.ServiceName, 12, p.muted).Style(style.SingleLine(true)).Tooltip(d.ServiceName)
					})
					iconButton("production-history-close", "close", "关闭", p).AutoFocus().Disabled(func() bool {
						changed.Get()
						return s.productionConfirmationVisible()
					}).OnClick(closeDialog)
				})
				ui.Divider()
				ui.DynamicOn(func() string {
					changed.Get()
					if b := s.productionHistoryDetail(d); b != nil {
						return b.ID
					}
					return ""
				}, func(id string) {
					if id == "" {
						s.renderProductionHistoryList(p, d)
					} else {
						s.renderProductionHistoryDetail(p, d, id)
					}
				})
			})
		})
	})
}

func (s *app) renderProductionHistoryList(p palette, d *productionHistoryDialog) {
	ui.ScrollView().Key("production-history-list").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Gap(2)).TrackScroll(d.ListScroll).Label("历史批次列表").Children(func() {
		ui.Dynamic(func() {
			s.productionPresentationState().changed.Get()
			records := s.productionHistoryRecords(d)
			blocked := d.View.Busy || s.productionConfirmationVisible()

			switch {
			case d.Loading:
				label("正在读取历史批次…", 13, p.muted).Style(style.Padding(12, 0))
			case d.Error != "":
				label("历史批次读取失败："+d.Error, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
				productionButton("production-history-retry", "重试", p, false, blocked).OnClick(s.productionAction(func() {
					s.readProductionHistory(d)
				}))
			case len(records) == 0:
				label("暂无历史批次", 13, p.muted).Style(style.Padding(12, 0))
			default:
				for index, b := range records {
					if index > 0 {
						ui.Divider()
					}
					s.renderProductionHistoryRow(p, d, b, blocked)
				}
			}
		})
	})
}

func productionHistoryTitle(b production.Batch) string {
	return firstNonEmpty(b.ReleaseBranch, "初始化批次")
}

func productionHistoryCreated(b production.Batch) string {
	if b.InitialSHA == "" || b.ReleaseBranch == "" {
		return "未创建 release 分支"
	}
	created := productionReleaseCreatedTime(b)
	if created.IsZero() {
		return "创建时间未知"
	}
	return created.Local().Format("2006-01-02 15:04")
}

func productionHistoryBuild(b production.Batch) string {
	if b.Intent != nil && b.Intent.Kind == "tag" && !b.Intent.ResultConfirmed {
		return "Tag 待核对"
	}
	if len(b.Tags) == 0 {
		return "未构建"
	}
	return productionTagBuildLabel(b.Tags[len(b.Tags)-1].Status.Build)
}

func (s *app) renderProductionHistoryRow(p palette, d *productionHistoryDialog, b production.Batch, blocked bool) {
	name, timestamp := productionHistoryTitle(b), productionHistoryCreated(b)
	build, description := "", timestamp
	if !d.readOnly {
		build = productionHistoryBuild(b)
		description += "，" + build
	}
	ui.Column().Key("production-history-row-"+b.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4), style.Align(style.Center)).Children(func() {
			row := ui.ButtonBase().Key("production-history-view-"+b.ID).Style(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.MinHeight(60), style.Padding(8, 10), style.Gap(8), style.Radius(8), style.Align(style.Center)).FocusRing(true).Label(name).
				Description(description).Disabled(blocked)
			row.Style(style.Hover(style.Background(p.soft)))
			row.Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					label(name, 13, p.text).Style(style.FontWeight(600), style.SingleLine(true)).Tooltip(name)
					label(timestamp, 11, p.muted).Style(style.SingleLine(true)).Tooltip("创建时间")
				})
				if build != "" {
					compactState(build, p)
				}
			})
			row.OnClick(s.productionAction(func() {
				s.viewProductionHistory(d, b)
			}))
			if !d.readOnly {
				miniButton(p, "production-history-more-"+b.ID, "more", "更多批次操作 · "+name, false).Style(style.NoShrink(true)).Disabled(blocked).Menu(func(menu *ui.Menu) {
					deleteLabel := "删除"
					if d.RowErrors[b.ID] != "" {
						deleteLabel = "重试删除"
					}
					menu.Item(deleteLabel).Icon(menuIcon("delete")).Danger().Disabled(blocked).OnClick(s.productionAction(func() {
						s.confirmProductionDeleteRecord(d.View, b, d)
					}))
				})
			}
		})
		if message := d.RowErrors[b.ID]; message != "" {
			label("删除失败："+message, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
		}
	})
}

func (s *app) renderProductionHistoryDetail(p palette, d *productionHistoryDialog, id string) {
	ui.ScrollView().Key("production-history-detail-"+id).TrackScroll(ui.NewScrollState()).Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Gap(14)).Label("历史批次详情").Children(func() {
		ui.Dynamic(func() {
			s.productionPresentationState().changed.Get()
			current := s.productionHistoryDetail(d)
			if current == nil {
				return
			}
			b := *current
			blocked := d.View.Busy || s.productionConfirmationVisible()

			summary := productionHistoryCreated(b)
			if !productionReleaseCreatedTime(b).IsZero() {
				summary = "创建于 " + summary
			}
			status := "已结束"
			if !b.Ended {
				status = productionPhase(b.Phase)
			}
			label(status+" · "+summary, 12, p.muted).Style(style.Wrap(true))
			if d.DetailError != "" {
				label(d.DetailError, 12, p.danger).Style(style.Wrap(true)).Selectable()
			} else if d.DetailMessage != "" {
				label(d.DetailMessage, 12, p.muted).Style(style.Wrap(true))
			}
			s.renderProductionPendingHistory(p, d, b, blocked)
			s.renderProductionDeliveryStatus(p, d.State, b)
			productionCard(p, "production-ended-merges", "已合并分支", productionCardStatus{}, func() {
				s.renderProductionMergedBranches(p, b)
			}, nil)
			productionCard(p, "production-ended-tags", "生产 Tag 记录", productionCardStatus{}, func() {
				if len(b.Tags) == 0 {
					label("暂无生产 Tag", 12, p.muted)
					return
				}
				s.renderProductionHistoryTagRecords(p, d, b)
			}, func() {
				if !d.readOnly && len(b.Tags) > 0 {
					productionButton("production-ended-refresh-build", "刷新状态", p, false, blocked).OnClick(s.productionAction(func() {
						s.requestProductionHistoryDetail(d, b, "production.refresh-build")
						s.productionTagRuntimeFor(b, true)
					}))
				}
			})
			if len(b.RetainedWorktrees) > 0 {
				productionCard(p, "production-ended-worktrees", "保留的工作区", productionCardStatus{}, func() {
					for _, path := range b.RetainedWorktrees {
						label(path, 12, p.text).Style(style.Wrap(true)).Selectable()
					}
				}, nil)
			}
		})
	})
}
