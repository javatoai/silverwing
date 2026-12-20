package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const productionPhaseInProgress = "进行中"

func productionPhase(phase string) string {
	switch phase {
	case "INITIALIZING", "SYNC_MAIN":
		return "同步主分支"
	case "MR_REQUIRED":
		return "待创建 MR"
	case "WAITING_MR":
		return "等待 MR 合并"
	case "MAIN_READY":
		return "等待创建 release"
	case "CREATE_RELEASE":
		return "创建 release"
	case "MERGE_FEATURE":
		return "合并分支"
	case "SYNC_RELEASE":
		return "同步 release"
	case "CONFLICT":
		return "等待解决冲突"
	case "ABORTING":
		return "等待完成撤回"
	case "PAUSED":
		return "已暂停"
	case "TAG_READY":
		return "准备就绪"
	case "PUSH_TAG":
		return "推送 Tag"
	case "ENDED":
		return "已结束"
	default:
		return productionPhaseInProgress
	}
}

func productionStage(stage domain.GenbuStageStatus) string {
	switch stage {
	case domain.GenbuSuccess:
		return "成功"
	case domain.GenbuFailed:
		return "失败"
	case domain.GenbuBuilding:
		return "构建中"
	case domain.GenbuInitial:
		return "等待构建"
	default:
		return "待查询"
	}
}

func shortProductionSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func productionButton(key, text string, p palette, primary bool, disabled bool) ui.Element {
	bg, fg, hover, pressed := p.surface, p.text, p.soft, p.selected
	attrs := []style.Attr{
		style.AlignSelf(style.Start), style.Height(34), style.Padding(0, 14), style.Radius(20),
		style.Align(style.Center), style.Justify(style.Center),
	}
	if primary {
		bg, fg = desktopPrimaryButton, style.Hex("#FFFFFF")
		hover = style.LightDark(desktopPrimaryHover, desktopPrimaryPressed)
		pressed = style.LightDark(desktopPrimaryPressed, style.Hex("#1F4AB5"))
		if p.classicWhite {
			hover, pressed = style.Hex("#2454C6"), style.Hex("#1F4AB5")
		}
	} else {
		attrs = append(attrs, style.BorderWidth(1), style.BorderColor(p.line))
	}
	if disabled {
		bg, fg = p.soft, p.muted
	} else {
		attrs = append(attrs, style.Hover(style.Background(hover)), style.Pressed(style.Background(pressed)),
			style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue)))
	}
	attrs = append(attrs, style.Background(bg))
	return ui.ButtonBase().Key(key).Style(attrs...).Disabled(disabled).Label(text).Children(func() {
		label(text, 13, fg).Style(style.NoWrap(true))
	})
}

func (s *app) renderProductionPage(p palette) {
	if !s.productionAvailable() {
		return
	}
	state := s.ensureProduction()
	presentation := s.productionPresentationState()
	s.watchProductionTagRuntime(state)
	s.watchProductionDelivery(state)
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(20), style.Gap(16), style.Align(style.Stretch)).Children(func() {
		s.renderProductionServiceNavigation(p, state)
		ui.Box().Style(style.Width(1), style.Background(p.line))
		ui.ScrollView().Key("production-detail-scroll").TrackScroll(presentation.scroll).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			ui.Column().Key("production-content").Style(style.Width(style.Fill), style.MaxWidth(1080), style.AlignSelf(style.Start), style.MinWidth(0), style.Gap(16)).Label("生产发布操作区").Children(func() { s.renderProductionDetail(p) })
		})
	})
	s.renderProductionBatchSelection(p, state)
	s.renderProductionDeliveryInbox(p, state)
}

type productionDetailRoute struct {
	view                                            *productionView
	batchID                                         string
	waiting, historical, initialized, probeDisabled bool
}

func (s *app) renderProductionDetail(p palette) {
	state := s.ensureProduction()
	presentation := s.productionPresentationState()
	ui.DynamicOn(func() productionDetailRoute {
		presentation.changed.Get()
		v := s.productionView()
		route := productionDetailRoute{view: v}
		if v == nil || v.Selection.ServiceID == "" {
			return route
		}
		b := s.productionBatch(v)
		route.probeDisabled = s.productionGenbuProbeDisabled(v.Selection.ServiceID)
		route.waiting = s.productionWaitingToStart(v, b)
		if b != nil {
			route.batchID = b.ID
			route.initialized = b.InitialSHA != ""
		}
		for _, choice := range state.choices {
			if choice.ID == v.Selection.ServiceID {
				route.historical = choice.Historical
				break
			}
		}
		return route
	}, func(route productionDetailRoute) {
		v := route.view
		if v == nil || v.Selection.ServiceID == "" {
			label("请在服务页添加仓库服务并开启 Genbu 探测。", 14, p.muted).Style(style.Wrap(true))
			return
		}
		if route.historical && !route.probeDisabled {
			label("原服务已停用或移除。可查看历史、保留工作区或结束批次；继续发布前请恢复并核对服务配置。", 12, p.amber).Style(style.Wrap(true))
		}
		ui.Dynamic(func() {
			presentation.changed.Get()
			s.renderProductionDetailHeader(p, v, state, s.productionBatch(v), route.probeDisabled, route.waiting)
			if b := s.productionBatch(v); b != nil {
				s.renderProductionDeliveryStatus(p, state, *b)
			}
		})
		if route.probeDisabled {
			return
		}
		if !route.historical {
			s.renderProductionPodOverview(p, state, v)
		}
		ui.Dynamic(func() {
			presentation.changed.Get()
			if state.entryError != "" {
				productionCard(p, "production-entry-read-error", "读取发布批次失败", productionCardStatus{}, func() {
					label(state.entryError, 12, p.danger).Style(style.Wrap(true)).Selectable()
				}, func() {
					productionButton("production-entry-read-retry", "重试读取批次", p, true, v.Busy).OnClick(s.productionAction(func() {
						s.inspectProductionOnSelection(v)
					}))
				})
			}
			if v.ActiveStep == 0 {
				s.renderProductionSectionFeedback(p, s.productionSection(v, s.productionBatch(v), 0))
			}
		})
		if route.waiting || route.historical && route.batchID == "" {
			ui.Dynamic(func() {
				presentation.changed.Get()
				switch {
				case state.entryRead != nil:
					label("正在读取发布批次…", 12, p.muted).Style(style.Wrap(true))
				case state.entryError == "" && !route.historical:
					productionCard(p, "production-waiting-to-start", "待发布", productionCardStatus{}, nil, func() {
						productionButton("production-start-release", "开始新发布", p, true, v.Busy).OnClick(s.productionAction(func() {
							s.startProductionRelease(v)
						}))
					})
				}
			})
			return
		}
		s.renderProductionInitialization(p, v, route.initialized)
		if route.initialized {
			s.renderProductionActive(p, v)
			return
		}
		ui.Dynamic(func() {
			presentation.changed.Get()
			s.renderProductionWaitingRelease(p, v, s.productionBatch(v))
		})
	})
}

func (s *app) renderProductionDetailHeader(p palette, v *productionView, state *productionUIState, b *production.Batch, probeDisabled, waiting bool) {
	canManageBatch := !probeDisabled && !waiting && b != nil
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(0, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
		name := "选择服务后检查生产基线"
		for _, choice := range s.releaseUnit.state.production.choices {
			if choice.ID == v.Selection.ServiceID {
				name = choice.Name
				break
			}
		}
		label(name, 18, p.text).Style(style.FontWeight(600), style.MinWidth(0), style.SingleLine(true)).Tooltip(name)
		if b != nil && !b.Ended {
			if b.ReleaseBranch != "" || b.PendingMainReview() == nil {
				label(firstNonEmpty(b.ReleaseBranch, "等待创建 release"), 12, p.muted).Style(style.MinWidth(0), style.SingleLine(true)).Tooltip(b.ReleaseBranch)
			}
			phase := productionPhase(b.Phase)
			if b.PendingMainReview() == nil && b.InitialSHA == "" && b.Phase != "PAUSED" && b.Phase != "CONFLICT" {
				phase = "准备中"
			}
			compactState(phase, p)
		} else if !probeDisabled && v.ReleaseStarted && b == nil {
			compactState("准备中", p)
		}
		ui.Box().Style(style.Grow(1))
		ui.Row().Style(style.NoShrink(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			if canManageBatch && len(b.RetainedWorktrees) > 0 {
				name := fmt.Sprintf("保留的工作区 · %d 个", len(b.RetainedWorktrees))
				iconButtonDisabled("production-worktrees-open", "folder", name, p, v.Busy).OnClick(s.productionAction(func() {
					s.openProductionWorktrees(v, *b)
				}))
			}
			count := state.productionHistoryCount(v.Selection, probeDisabled)
			productionButton("production-history-open", fmt.Sprintf("历史批次：%d", count), p, false, v.Busy || count == 0).OnClick(s.productionAction(func() {
				s.openProductionHistory(v)
			}))
			if canManageBatch {
				productionButton("production-end", "结束批次", p, false, v.Busy).OnClick(s.productionAction(func() {
					s.confirmProductionEnd(v, *b)
				}))
			}
		})
	})
}

func (v *productionView) mainBranchLabel(target production.Target) string {
	remote := ""
	if v.ShortMainBranchTarget != nil && *v.ShortMainBranchTarget == target {
		remote = target.Remote
	}
	return displayGitBranch(target.Remote+"/"+target.MainBranch, remote)
}

func (s *app) renderProductionBaselineSummary(p palette, v *productionView, completed *production.Batch) {
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(600), style.MinWidth(0), style.AlignSelf(style.Start), style.Gap(8)).Label("生产基线摘要").Children(func() {
		if completed != nil {
			productionInfoRow(p, "production-baseline-tag", "基线生产 Tag", firstNonEmpty(completed.ProductionTag, "未记录"), "")
			productionInfoRow(p, "production-baseline-main", "主分支", v.mainBranchLabel(completed.Target), completed.MainSHA)
			return
		}
		preview := v.Preview
		productionInfoRow(p, "production-baseline-tag", "线上生产 Tag", firstNonEmpty(preview.ProductionTag, "未识别"), "")
		productionInfoRow(p, "production-baseline-main", "主分支", v.mainBranchLabel(preview.Target), preview.MainSHA)
		if len(preview.ProductionCandidates) > 1 {
			label("线上存在多个版本："+strings.Join(preview.ProductionCandidates, "、"), 12, p.amber).Style(style.Wrap(true))
		}
		if preview.Warning != "" {
			label(preview.Warning, 12, p.amber).Style(style.Wrap(true))
		}
	})
}

func (s *app) renderProductionActive(p palette, v *productionView) {
	presentation := s.productionPresentationState()
	getBatch := func() *production.Batch {
		presentation.changed.Get()
		b := s.productionBatch(v)
		if b == nil || b.InitialSHA == "" {
			return nil
		}
		return b
	}
	branch := v.productionBranchInput()
	productionLiveCard(p, "production-merge-card", "合并分支", func() productionCardStatus {
		branch.Get()
		if b := getBatch(); b != nil {
			return s.productionMergeStatus(v, b)
		}
		return productionCardStatus{}
	}, func() {
		ui.Show(func() bool {
			b := getBatch()
			return b != nil && !productionHasConflict(*b)
		}, func() {
			s.renderProductionFeaturePicker(p, v, func() (release, main string, disabled bool) {
				b := getBatch()
				if b == nil {
					return "", "", true
				}
				return b.ReleaseBranch, b.Target.MainBranch, v.Busy || b.Intent != nil
			})
		}, func() {
			ui.Show(func() bool { return productionIntentStep(getBatch()) != 4 }, func() {
				label("请先处理当前合并冲突。", 12, p.muted).Style(style.Wrap(true))
			})
		})
		ui.Dynamic(func() {
			branch.Get()
			current := getBatch()
			if current == nil {
				return
			}
			b := *current
			pending := productionIntentStep(&b)
			m := s.productionReleaseModel(v, &b)
			remoteChanged := b.Intent == nil && v.Preview != nil && v.Preview.ReleaseSHA != "" && v.Preview.ReleaseSHA != b.ReleaseSHA
			s.renderProductionSectionFeedback(p, s.productionSection(v, &b, 4))
			if pending == 4 {
				s.renderProductionRecoveryDetails(p, v, b)
			}
			if remoteChanged && !m.NeedsAdoption {
				label("远端 release 有批次之外的新提交，请核对差异。", 12, p.amber).Style(style.Wrap(true))
			}
			s.renderProductionMergedBranches(p, b)
		})
	}, func() {
		ui.Dynamic(func() {
			branch.Get()
			current := getBatch()
			if current == nil {
				return
			}
			b := *current
			pending := productionIntentStep(&b)
			blocked := v.Busy || b.Intent != nil
			m := s.productionReleaseModel(v, &b)
			conflict := productionHasConflict(b)
			remoteChanged := b.Intent == nil && v.Preview != nil && v.Preview.ReleaseSHA != "" && v.Preview.ReleaseSHA != b.ReleaseSHA
			var mergeActions func()
			if pending == 4 {
				mergeActions = func() { s.renderProductionRecoveryActions(p, v, b) }
			} else if !conflict {
				mergeActions = func() {
					productionButton("production-release-branches", "刷新分支", p, false, blocked).OnClick(s.productionAction(func() {
						s.requestProductionReleaseBranches(v, &b)
					}))
					if remoteChanged && !m.NeedsAdoption {
						productionButton("production-adopt", "查看并采纳远端", p, false, v.Busy).OnClick(s.productionAction(func() {
							s.confirmProductionAdopt(v, b)
						}))
					}
					s.renderProductionFeatureActions(p, v, b, blocked)
				}
			}

			if mergeActions != nil {
				mergeActions()
			}
		})
	}, func() bool {
		b := getBatch()
		return b != nil && (productionIntentStep(b) == 4 || !productionHasConflict(*b))
	})

	productionLiveCard(p, "production-build-card", "构建生产 Tag", func() productionCardStatus {
		if b := getBatch(); b != nil {
			return s.productionBuildStatus(v, b, s.productionReleaseModel(v, b))
		}
		return productionCardStatus{}
	}, func() {
		ui.Dynamic(func() {
			current := getBatch()
			if current == nil {
				return
			}
			if s.productionActivePendingTag(v, *current) == nil && s.productionReleaseModel(v, current).Ready {
				label(current.TagPlan.Tag, 13, p.blue).Style(style.FontWeight(550), style.Wrap(true)).Tooltip(current.TagPlan.Commit)
			}
		})
		s.renderProductionTagRecords(p, v, getBatch)
		ui.Dynamic(func() {
			current := getBatch()
			if current == nil {
				return
			}
			b := *current
			m := s.productionReleaseModel(v, &b)
			blocked := v.Busy || b.Intent != nil
			pending := productionIntentStep(&b)
			conflict := productionHasConflict(b)

			if s.productionActivePendingTag(v, b) == nil && !m.Ready && !m.CanBuild {
				label(m.BuildReason, 12, p.muted).Style(style.Wrap(true))
			}
			if message := productionBuildNavigationText(v, b); message != "" {
				label(message, 12, p.muted).Key("production-build-navigation").Style(style.Wrap(true))
			}
			s.renderProductionSectionFeedback(p, m.Build)
			if m.ShowSync && !conflict {
				s.renderProductionRelations(p, v, b, blocked)
			}
			if pending == 5 || pending == 6 {
				s.renderProductionRecoveryDetails(p, v, b)
			}
		})
	}, func() {
		ui.Dynamic(func() {
			current := getBatch()
			if current == nil {
				return
			}
			b := *current
			m := s.productionReleaseModel(v, &b)
			blocked := v.Busy || b.Intent != nil
			pending := productionIntentStep(&b)
			conflict := productionHasConflict(b)

			if pending == 5 || pending == 6 {
				s.renderProductionRecoveryActions(p, v, b)
				s.renderProductionBuildRefresh(p, v, b)
				return
			}
			if m.Ready {
				diffLabel := "查看本次构建差异"
				if strings.TrimSpace(b.TagPlan.Diff) == "" {
					diffLabel = "无差异"
				}
				productionButton("production-tag-diff", diffLabel, p, false, false).OnClick(s.productionAction(func() {
					baseline := "release 初始提交"
					if b.ReleaseReused {
						baseline = "主分支提交"
					}
					s.openProductionDiff(v, "本次构建差异", b.ReleaseBranch, firstNonEmpty(lastProductionTagName(b), baseline), b.TagPlan.Commit, b.LastTagCommit(), false)
				}))
			}
			s.renderProductionBuildRefresh(p, v, b)
			if !conflict && (m.ShowSync || m.NeedsAdoption) {
				productionButton("production-recheck-build", "重新检查", p, false, blocked).OnClick(s.productionAction(func() {
					s.productionInspect(productionBuildRecheck)
				}))
				if m.NeedsAdoption {
					productionButton("production-adopt", "查看并采纳远端", p, true, blocked).OnClick(s.productionAction(func() {
						s.confirmProductionAdopt(v, b)
					}))
				}
				return
			}
			productionButton("production-publish", "构建 Tag", p, true, blocked || !m.CanBuild).OnClick(s.productionAction(func() {
				if s.productionDisplayedBatchCurrent(v, b) {
					s.startProductionBuild(v, true, nil)
				}
			}))
		})
	}, nil)
}

// A service without a created release still shows the full workflow. These
// controls have no operation callbacks and never fabricate a batch identity.
func (s *app) renderProductionWaitingRelease(p palette, v *productionView, b *production.Batch) {
	waiting := productionCardStatus{Text: "待创建 release", State: "pending"}
	productionCard(p, "production-merge-card", "合并分支", waiting, func() {
		if b != nil && productionHasConflict(*b) {
			label("请先处理当前合并冲突。", 12, p.muted).Style(style.Wrap(true))
		} else {
			s.renderProductionFeaturePicker(p, v, func() (string, string, bool) { return "", "", true })
		}
		s.renderProductionMergedBranches(p, production.Batch{})
	}, func() {
		productionButton("production-feature-diff", "查看差异", p, false, true)
		productionButton("production-merge", "合并到 release", p, true, true)
	})
	productionCard(p, "production-build-card", "构建生产 Tag", waiting, nil, func() {
		productionButton("production-publish", "构建 Tag", p, true, true)
	})
}

func (v *productionView) productionBranchInput() *ui.Signal[string] {
	if v.branchInput == nil {
		v.branchInput = ui.NewSignal(v.Branch)
	}
	return v.branchInput
}

func (s *app) renderProductionFeaturePicker(p palette, v *productionView, target func() (release, main string, disabled bool)) {
	branch := v.productionBranchInput()
	disabled := func() bool { _, _, disabled := target(); return disabled }
	ui.Watch(branch.Get, func(value, _ string) {
		if v.Branch != value {
			v.Branch = value
			v.productionBranchChanged()
			s.publishProductionPresentation()
		}
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		combo := ui.ComboboxBase(branch)
		combo.Input.Placeholder("搜索或填写远端分支").ReadOnly(disabled).Key("production-feature").
			Disabled(disabled).Label("待合并的单个远端分支").Tooltip(branch).
			Style(style.Width(560), style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Height(38),
				style.Padding(0, 34, 0, 12), style.Radius(8), style.Background(p.surface),
				style.BorderWidth(1), style.BorderColor(p.line),
				style.Disabled(style.Background(p.soft)), style.Focused(style.BorderWidth(2), style.BorderColor(p.blue)),
				style.Hover(style.BorderColor(p.blue)))
		drawTaskComboboxChevron(combo.Input.Element, p)
		combo.Popup(func(panel ui.Element) {
			panel.Style(style.Padding(4), style.MaxHeight(260), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9))
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(252)).Children(func() {
				ui.For(func() []productionFeatureChoice {
					release, main, locked := target()
					if locked || v.Preview == nil {
						return nil
					}
					return productionFeatureChoices(*v.Preview, s.taskUnit.state.tasks, release, main, combo.Filter())
				}, func(choice productionFeatureChoice) string { return choice.branch }, func(choice productionFeatureChoice) {
					combo.Item(choice.branch).Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 10), style.Radius(6),
						style.Checked(style.Background(p.selected))).Tooltip(choice.branch).
						Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
								label(choice.branch, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
								if choice.task {
									label("活跃任务", 11, p.blue).Style(style.NoShrink(true))
								}
							})
						})
				})
			})
		})
	})
}

type productionFeatureChoice struct {
	branch string
	task   bool
}

func productionFeatureChoices(preview production.Preview, tasks []task, release, main, query string) []productionFeatureChoice {
	target := preview.Target
	filter := strings.ToLower(strings.TrimSpace(query))
	active := make(map[string]bool)
	for _, t := range tasks {
		if t.archived {
			continue
		}
		for _, w := range t.workspaces {
			record := w.Record
			if record.RepositoryID == target.RepositoryID && target.RepositoryID != "" &&
				sameTaskRepositoryPath(record.RepositoryPath, target.Repository) &&
				record.PushRemote != "" && record.PushRemote == target.Remote &&
				(record.Health == domain.WorkspaceReady || record.Health == domain.WorkspaceReadyWithWarnings) &&
				productionFullSHA(preview.BranchHeads[record.Branch]) {
				active[record.Branch] = true
			}
		}
	}
	var pinned, others []productionFeatureChoice
	for _, name := range preview.Branches {
		if name == release || name == main || !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		choice := productionFeatureChoice{branch: name, task: active[name]}
		if choice.task {
			pinned = append(pinned, choice)
		} else {
			others = append(others, choice)
		}
	}
	return append(pinned, others...)
}

// Display each saved merge, newest first. A branch can appear more than once.
func productionMergedBranchNames(branches []production.MergedBranch) []string {
	var names []string
	for i := len(branches) - 1; i >= 0; i-- {
		name := branches[i].Branch
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (s *app) renderProductionMergedBranches(p palette, b production.Batch) {
	names := productionMergedBranchNames(b.Branches)
	if len(names) == 0 {
		label("暂无已合并分支", 12, p.muted).Style(style.Wrap(true))
		return
	}
	ui.Column().Key("production-merged-branches-"+b.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Label("已合并分支记录").Children(func() {
		for _, name := range names {
			label("已合并："+name, 12, p.text).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable().Tooltip(name)
		}
	})
}

func (s *app) renderProductionFeatureActions(p palette, v *productionView, b production.Batch, disabled bool) {
	productionButton("production-feature-diff", "查看差异", p, false, disabled || strings.TrimSpace(v.Branch) == "").OnClick(s.productionAction(func() {
		s.productionRequestFor(v, application.Action{Kind: "production.feature-preview", Payload: map[string]any{"batchId": b.ID, "branch": v.Branch}}, "feature-diff")
	}))
	productionButton("production-merge", "合并到 release", p, true, disabled || strings.TrimSpace(v.Branch) == "").OnClick(s.productionAction(func() {
		s.productionRequestFor(v, application.Action{Kind: "production.feature-preview", Payload: map[string]any{"batchId": b.ID, "branch": v.Branch}}, "feature-preview")
	}))
}

func (s *app) renderProductionRecoveryDetails(p palette, v *productionView, b production.Batch) {
	if m := b.PendingMainReview(); m != nil {
		if m.ReviewURL != "" {
			if b.InitialSHA != "" || v.Preview == nil || v.Preview.ProductionSHA != m.SourceSHA {
				productionInfoRow(p, "production-mr-origin", "本次合并", "Tag "+b.Intent.Preview.ProductionTag+" → "+b.Target.Remote+"/"+m.TargetBranch, "合并提交："+m.AfterSHA)
			}
			productionInfoRow(p, "production-mr-link", "合并请求", m.ReviewURL, "")
		} else {
			productionInfoRow(p, "production-mr-source", "本次合并", "Tag "+b.Intent.Preview.ProductionTag+" → "+b.Target.Remote+"/"+m.TargetBranch, "源分支："+m.Branch+"\n合并提交："+m.AfterSHA)
		}
		return
	}
	if merge := b.Intent.Merge; merge != nil {
		if productionHasConflict(b) {
			s.renderProductionConflict(p, v, b)
		} else {
			productionInfoRow(p, "production-recovery-target", "目标", b.Target.Remote+"/"+merge.TargetBranch, "源提交："+merge.SourceSHA+"\n原目标："+merge.BeforeSHA)
			productionInfoRow(p, "production-recovery-worktree", "隔离工作区", merge.Worktree, "")
		}
	}
}

func (s *app) renderProductionRecoveryActions(p palette, v *productionView, b production.Batch) {
	if m := b.PendingMainReview(); m != nil {
		s.renderProductionReviewActions(p, v, b, *m)
		return
	}
	if b.Intent.Merge != nil {
		productionButton("production-open-ide", "打开 IDE", p, false, v.Busy).OnClick(s.productionAction(func() {
			s.productionRequestFor(v, application.Action{Kind: "production.open-ide", Payload: map[string]any{"batchId": b.ID}}, "")
		}))
	}
	productionButton("production-resume", productionResumeLabel(b.Intent), p, !productionHasConflict(b), v.Busy || b.Phase == "ABORTING").OnClick(s.productionAction(func() {
		s.confirmProductionResume(v, b)
	}))
	if b.Intent.Merge != nil {
		productionButton("production-pending-preview", "核对远端变化", p, false, v.Busy || b.Phase == "ABORTING").OnClick(s.productionAction(func() {
			s.productionRequestFor(v, application.Action{Kind: "production.pending-preview", Payload: map[string]any{"batchId": b.ID}}, "pending-preview")
		}))
	}
	if productionCanAbort(b) {
		productionButton("production-abort-merge", "撤回合并", p, false, v.Busy).OnClick(s.productionAction(func() {
			s.confirmProductionAbort(v, b)
		}))
	}
	if b.Intent.Kind == "tag" {
		productionButton("production-reprepare-tag", "重新检查编号与基线", p, false, v.Busy).OnClick(s.productionAction(func() {
			s.confirmProductionReprepare(v, b)
		}))
	}
	if b.Intent.Step == "main" && v.Preview != nil && v.Preview.ProductionSHA != "" {
		productionButton("production-reconfirm-main", "重新确认生产基线并合并主分支", p, false, v.Busy || b.Phase == "ABORTING").OnClick(s.productionAction(func() {
			s.confirmProductionMain(v)
		}))
	}
}

func (s *app) renderProductionPendingHistory(p palette, d *productionHistoryDialog, b production.Batch, blocked bool) {
	i := b.Intent
	if i == nil {
		return
	}
	label("保留的操作记录 · "+i.Step, 13, p.text).Style(style.FontWeight(600))
	if i.Kind == "tag" {
		label("未确认 Tag："+i.Tag, 13, p.amber)
		label("提交："+i.TagCommit+"\n对象："+i.TagObject, 11, p.muted).Style(style.Wrap(true)).Selectable()
	}
	if m := i.Merge; m != nil {
		if m.ReviewURL != "" {
			productionInfoRow(p, "production-history-mr", "合并请求", m.ReviewURL, "")
		}
		label("目标："+b.Target.Remote+"/"+m.TargetBranch+"\n源提交："+m.SourceSHA+"\n原目标："+m.BeforeSHA, 11, p.muted).Style(style.Wrap(true)).Selectable()
		label(m.Worktree, 11, p.muted).Style(style.Wrap(true)).Selectable()
		if len(m.Conflicts) > 0 {
			label(strings.Join(m.Conflicts, "\n"), 11, p.amber).Style(style.Wrap(true))
		}
		if !d.readOnly {
			productionButton("production-ended-open-ide", "打开保留工作区", p, false, blocked).OnClick(s.productionAction(func() {
				s.requestProductionHistoryDetail(d, b, "production.open-ide")
			}))
		}
	}
	if i.ResultConfirmed {
		label("原步骤已确认；后续阶段未继续。", 12, p.muted).Style(style.Wrap(true))
	} else if !d.readOnly {
		productionButton("production-ended-reconcile", "核对远端结果", p, false, blocked).OnClick(s.productionAction(func() {
			s.requestProductionHistoryDetail(d, b, "production.reconcile-ended")
		}))
	}
}

func productionTargetDetail(t production.Target) string {
	return fmt.Sprintf("服务：%s\n服务标识：%s\n仓库标识：%s\n仓库路径：%s\n远端：%s/%s", t.ServiceName, t.ServiceID, t.RepositoryID, t.Repository, t.Remote, t.MainBranch)
}

func (s *app) confirmProductionCreate(v *productionView) {
	if v.Preview == nil || v.Preview.ProductionSHA == "" {
		v.Error = "请先重新检查生产基线。"
		return
	}
	p := *v.Preview
	version, err := production.ReleaseVersion(v.Version, p)
	if err != nil {
		v.Error = err.Error()
		return
	}
	s.confirmProductionNewRelease(v, p, version, nil)
}

func (s *app) confirmProductionNewRelease(v *productionView, p production.Preview, version string, current func() bool) {
	id := v.BatchID
	detail := productionTargetDetail(p.Target) + fmt.Sprintf("\n生产 Tag：%s (%s)\n主分支提交：%s\n新分支：release/%s\n主分支已有提交会全部保留。\n\n%s\n%s", p.ProductionTag, p.ProductionSHA, p.MainSHA, version, p.Commits, p.Diff)
	s.confirmProduction(v, p.Target, productionConfirmationContent{
		Title: "创建 release 分支", ConfirmLabel: "创建并推送", Detail: detail,
		Source: p.Target.Remote + "/" + p.Target.MainBranch, Destination: p.Target.Remote + "/release/" + version,
		Notices: []string{"本次仅创建并推送新分支。"},
		Current: current,
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.create", Payload: map[string]any{"batchId": id, "preview": p, "version": version, "confirmed": true}}, "")
	})
}

func (s *app) confirmProductionFeature(v *productionView, p production.Preview, branch string) {
	b := s.productionBatch(v)
	if b == nil {
		return
	}
	id, source, target := b.ID, p.BranchHeads[branch], p.ReleaseSHA
	detail := productionTargetDetail(b.Target) + fmt.Sprintf("\n%s/%s → %s\n源提交：%s\n目标提交：%s\n\n%s\n%s", b.Target.Remote, branch, b.ReleaseBranch, source, target, p.Commits, p.Diff)
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title: "合并功能分支", ConfirmLabel: "合并并推送", Detail: detail,
		Source: b.Target.Remote + "/" + branch, Destination: b.Target.Remote + "/" + b.ReleaseBranch,
		Notices: []string{"保留 merge commit，合并成功后推送 release。"},
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.merge", Payload: map[string]any{"batchId": id, "branch": branch, "sourceSha": source, "releaseSha": target, "confirmed": true}}, "")
	})
}

func (s *app) confirmProductionSync(v *productionView, p production.Preview) {
	b := s.productionBatch(v)
	if b == nil || b.Ended || !b.ProductionBaselineReady(p) {
		return
	}
	id := b.ID
	detail := productionTargetDetail(b.Target) + fmt.Sprintf("\n生产 Tag：%s (%s)\n主分支提交：%s\nrelease：%s (%s)\n\n%s\n%s", p.ProductionTag, p.ProductionSHA, p.MainSHA, b.ReleaseBranch, p.ReleaseSHA, p.Commits, p.Diff)
	notices := []string{"合并成功后推送当前 release。"}
	if b.Intent != nil {
		detail += "\n未完成的旧工作区将保留；使用本次确认的基线重新同步，不复用旧合并结果。"
		notices = append(notices, "未完成的旧工作区将保留；使用本次确认的基线重新同步。")
	}
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title: "合并主分支到 release", ConfirmLabel: "合并并推送", Detail: detail, Notices: notices,
		Source: b.Target.Remote + "/" + b.Target.MainBranch, Destination: b.Target.Remote + "/" + b.ReleaseBranch,
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.merge-release", Payload: map[string]any{"batchId": id, "preview": p, "confirmed": true}}, "")
	})
}

func (s *app) confirmProductionPending(v *productionView, b production.Batch, p production.Preview) {
	if b.Intent == nil || b.Intent.Merge == nil {
		return
	}
	id, sha := b.ID, p.MainSHA
	detail := productionTargetDetail(b.Target) + fmt.Sprintf("\n目标：%s/%s\n原目标：%s\n当前远端：%s\n原工作区会保留。\n\n%s\n%s", b.Target.Remote, b.Intent.Merge.TargetBranch, b.Intent.Merge.BeforeSHA, sha, p.Commits, p.Diff)
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title: "核对远端并继续", Detail: detail,
		Source: b.Target.Remote + "/" + b.Intent.Merge.TargetBranch, Destination: "当前合并 · " + b.Intent.Merge.TargetBranch,
		Notices: []string{"保留原工作区，仅继续已确认的合并。"},
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.rebase-pending", Payload: map[string]any{"batchId": id, "remoteSha": sha, "confirmed": true}}, "")
	})
}

func lastProductionTagName(b production.Batch) string {
	if len(b.Tags) == 0 {
		return ""
	}
	return b.Tags[len(b.Tags)-1].Name
}

func (s *app) confirmProductionMain(v *productionView) {
	if v == nil || v.Preview == nil || v.Preview.ProductionSHA == "" {
		return
	}
	p, id := *v.Preview, v.BatchID
	detail := productionTargetDetail(p.Target) + fmt.Sprintf("\n生产 Tag：%s (%s)\n目标：%s/%s (%s)\n主分支已有提交全部保留。\n\n%s\n%s", p.ProductionTag, p.ProductionSHA, p.Target.Remote, p.Target.MainBranch, p.MainSHA, p.Commits, p.Diff)
	notices := []string{"保留主分支已有提交。若 GitLab 禁止直接推送，将推送独立分支并创建 MR，等待人工合并。"}
	if b := s.productionBatch(v); b != nil && b.Intent != nil {
		detail += "\n重新确认后保留原合并工作区，只执行本次生产 Tag 到主分支的合并。"
		notices = append(notices, "保留原合并工作区，只执行本次生产 Tag 到主分支的合并。")
	}
	s.confirmProduction(v, p.Target, productionConfirmationContent{
		Title: "合并生产 Tag 到 " + p.Target.MainBranch, ConfirmLabel: "合并并推送", Detail: detail, Notices: notices,
		Source: "Tag " + p.ProductionTag, Destination: p.Target.Remote + "/" + p.Target.MainBranch,
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.merge-main", Payload: map[string]any{"batchId": id, "preview": p, "confirmed": true}}, "")
	})
}
