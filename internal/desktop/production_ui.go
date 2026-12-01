package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

func productionPhase(phase string) string {
	switch phase {
	case "INITIALIZING", "SYNC_MAIN":
		return "同步主分支"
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
		return "进行中"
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

func productionButton(c *ui.Context, key, text string, p palette, primary, disabled bool) bool {
	b := ui.ButtonBase(c.Key(key)).AlignSelf(ui.Start).Height(34).Padding(0, 14).Radius(20).Center().Disabled(disabled).Label(text)
	bg, fg := p.surface, p.text
	if primary {
		bg, fg = ui.Hex("#356AE6"), ui.Hex("#FFFFFF")
	} else {
		b.Border(1, p.line)
	}
	if disabled {
		bg, fg = p.soft, p.muted
	} else if b.Pressed() {
		if primary {
			bg = ui.Hex("#1F4AB5")
		} else {
			bg = p.selected
		}
	} else if b.Hovered() {
		if primary {
			bg = ui.Hex("#2454C6")
		} else {
			bg = p.soft
		}
	}
	if b.Focused() {
		b.Border(2, p.blue)
	}
	b.Background(bg).Children(func() { label(c, text, 13, fg).NoWrap() })
	return b.Clicked()
}

func (s *app) renderProductionPage(c *ui.Context, p palette) {
	if !s.productionAvailable() {
		return
	}
	state := s.releaseUnit.state.production
	if state == nil {
		label(c, "正在载入生产发布…", 14, p.muted).Padding(24)
		return
	}
	ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Padding(20).Gap(16).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			label(c, "生产发布", 22, p.text).FontWeight(650).Grow(1)
		})
		ui.Row(c).Grow(1).MinHeight(0).Gap(20).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(220).Shrink(0).MinHeight(0).Gap(10).Children(func() {
				ui.TextInput(c.Key("production-service-query"), s.input("production-service-query", "")).FillWidth().Height(36).Placeholder("搜索服务").Label("搜索生产发布服务")
				query := strings.ToLower(strings.TrimSpace(*s.input("production-service-query", "")))

				nameCounts := make(map[string]int, len(state.choices))
				for _, service := range state.choices {
					nameCounts[service.Name]++
				}
				ui.Scroll(c).Grow(1).MinHeight(0).Gap(4).Children(func() {
					for _, service := range state.choices {
						if !service.matches(query) {
							continue
						}
						selection := production.Selection{ServiceID: service.ID}
						key := productionKey(selection)
						name := service.Name
						if nameCounts[name] > 1 {
							name += " · " + firstNonEmpty(service.RepositoryName, service.ID)
						}
						identity := service.Name + "\n" + service.RepositoryName + "\n" + service.MasterBranch + "\n" + service.RepositoryPath
						b := ui.ButtonBase(c.Key("production-service-"+key)).Row().AlignItems(ui.Center).FillWidth().Height(44).Padding(0, 12).Radius(12).Label(name).Tooltip(identity)
						if state.selected == key {
							b.Background(p.selected)
						} else if b.Hovered() {
							b.Background(p.soft)
						}
						b.Children(func() {
							label(c, name, 13, p.text).FontWeight(550).Grow(1).MinWidth(0).SingleLine()
						})
						if b.Clicked() {
							state.selected = key
							s.observeProductionBuildNavigation()
							s.inspectProductionOnSelection(state.views[key])
						}
					}
				})
			})
			ui.Box(c).Width(1).Background(p.line)
			ui.Scroll(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
				ui.Column(c.Key("production-content")).FillWidth().MaxWidth(1080).AlignSelf(ui.Start).MinWidth(0).Gap(16).Label("生产发布操作区").Children(func() { s.renderProductionDetail(c, p) })
			})
		})
	})
}

func (s *app) renderProductionDetail(c *ui.Context, p palette) {
	state := s.ensureProduction()
	v := s.productionView()
	if v == nil || v.Selection.ServiceID == "" {
		label(c, "请在服务页添加仓库服务并开启 Genbu 探测。", 14, p.muted).Wrap()
		return
	}
	probeDisabled := s.productionGenbuProbeDisabled(v.Selection.ServiceID)
	b := s.productionBatch(v)
	s.productionDisclosures(v, b)
	waiting := s.productionWaitingToStart(v, b)
	canManageBatch := !probeDisabled && !waiting && b != nil
	historical := false
	for _, choice := range s.releaseUnit.state.production.choices {
		if choice.ID == v.Selection.ServiceID && choice.Historical {
			historical = true
			if !probeDisabled {
				label(c, "原服务已停用或移除。可查看历史、保留工作区或结束批次；继续发布前请恢复并核对服务配置。", 12, p.amber).Wrap()
			}
			break
		}
	}
	ui.Row(c).FillWidth().MinWidth(0).Padding(0, 16).Gap(10).AlignItems(ui.Center).Children(func() {
		name := "选择服务后检查生产基线"
		for _, choice := range s.releaseUnit.state.production.choices {
			if choice.ID == v.Selection.ServiceID {
				name = choice.Name
				break
			}
		}
		label(c, name, 18, p.text).FontWeight(600).MinWidth(0).SingleLine().Tooltip(name)
		if b != nil && !b.Ended {
			label(c, firstNonEmpty(b.ReleaseBranch, "等待创建 release"), 12, p.muted).MinWidth(0).SingleLine().Tooltip(b.ReleaseBranch)
			phase := productionPhase(b.Phase)
			if b.InitialSHA == "" && b.Phase != "PAUSED" && b.Phase != "CONFLICT" {
				phase = "准备中"
			}
			compactState(c, phase, p)
		} else if !probeDisabled && v.ReleaseStarted && b == nil {
			compactState(c, "准备中", p)
		}
		ui.Box(c).Grow(1)
		ui.Row(c).Shrink(0).Gap(10).AlignItems(ui.Center).Children(func() {
			if canManageBatch && len(b.RetainedWorktrees) > 0 {
				name := fmt.Sprintf("保留的工作区 · %d 个", len(b.RetainedWorktrees))
				if iconButtonDisabled(c, "production-worktrees-open", "folder", name, p, v.Busy).Clicked() {
					s.openProductionWorktrees(v, *b)
				}
			}
			count := state.productionHistoryCount(v.Selection, probeDisabled)
			if productionButton(c, "production-history-open", fmt.Sprintf("历史批次：%d", count), p, false, v.Busy || count == 0) {
				s.openProductionHistory(v)
			}
			if canManageBatch && productionButton(c, "production-end", "结束批次", p, false, v.Busy) {
				s.confirmProductionEnd(v, *b)
			}
		})
	})
	if probeDisabled {
		return
	}
	if state.entryError != "" {
		productionCard(c, p, "production-entry-read-error", "读取发布批次失败", productionCardStatus{}, func() {
			label(c, state.entryError, 12, p.danger).Wrap().Selectable()
		}, func() {
			if productionButton(c, "production-entry-read-retry", "重试读取批次", p, true, v.Busy) {
				s.inspectProductionOnSelection(v)
			}
		})
		if waiting {
			return
		}
	}
	if v.ActiveStep == 0 {
		s.renderProductionSectionFeedback(c, p, s.productionSection(v, b, 0))
	}
	if waiting || historical && b == nil {
		if state.entryRead != nil {
			label(c, "正在读取发布批次…", 12, p.muted).Wrap()
			return
		}
		if !historical {
			productionCard(c, p, "production-waiting-to-start", "待发布", productionCardStatus{}, nil, func() {
				if productionButton(c, "production-start-release", "开始新发布", p, true, v.Busy) {
					s.startProductionRelease(v)
				}
			})
		}
		return
	}
	s.renderProductionInitialization(c, p, v, b)
	if b == nil || b.InitialSHA == "" {
		s.renderProductionWaitingRelease(c, p, v, b)
	}
	if b != nil {
		s.renderProductionActive(c, p, v, *b)
	}
}

func (s *app) renderProductionBaselineSummary(c *ui.Context, p palette, preview *production.Preview, completed *production.Batch) {
	ui.Column(c).FillWidth().MaxWidth(600).MinWidth(0).AlignSelf(ui.Start).Gap(8).Label("生产基线摘要").Children(func() {
		if completed != nil {
			productionInfoRow(c, p, "production-baseline-tag", "基线生产 Tag", firstNonEmpty(completed.ProductionTag, "未记录"), "")
			productionInfoRow(c, p, "production-baseline-main", "主分支", completed.Target.Remote+"/"+completed.Target.MainBranch, completed.MainSHA)
			return
		}
		productionInfoRow(c, p, "production-baseline-tag", "线上生产 Tag", firstNonEmpty(preview.ProductionTag, "未识别"), "")
		productionInfoRow(c, p, "production-baseline-main", "主分支", preview.Target.Remote+"/"+preview.Target.MainBranch, preview.MainSHA)
		if len(preview.ProductionCandidates) > 1 {
			label(c, "线上存在多个版本："+strings.Join(preview.ProductionCandidates, "、"), 12, p.amber).Wrap()
		}
		if preview.Warning != "" {
			label(c, preview.Warning, 12, p.amber).Wrap()
		}
	})
}

func (s *app) renderProductionActive(c *ui.Context, p palette, v *productionView, b production.Batch) {
	if b.InitialSHA == "" {
		return
	}
	pending := productionIntentStep(&b)
	blocked := v.Busy || b.Intent != nil
	m := s.productionReleaseModel(v, &b)
	conflict := productionHasConflict(b)
	remoteChanged := b.Intent == nil && v.Preview != nil && v.Preview.ReleaseSHA != "" && v.Preview.ReleaseSHA != b.ReleaseSHA
	var mergeActions func()
	if pending == 4 {
		mergeActions = func() { s.renderProductionRecoveryActions(c, p, v, b) }
	} else if !conflict {
		mergeActions = func() {
			if productionButton(c, "production-release-branches", "刷新分支", p, false, blocked) {
				s.requestProductionReleaseBranches(v, &b)
			}
			if remoteChanged && !m.NeedsAdoption && productionButton(c, "production-adopt", "查看并采纳远端", p, false, v.Busy) {
				s.confirmProductionAdopt(v, b)
			}
			s.renderProductionFeatureActions(c, p, v, b, blocked)
		}
	}
	productionCard(c, p, "production-merge-card", "合并分支", s.productionMergeStatus(v, &b), func() {
		if !conflict {
			s.renderProductionFeaturePicker(c, p, v, &b, blocked)
		} else if pending != 4 {
			label(c, "请先处理当前合并冲突。", 12, p.muted).Wrap()
		}
		s.renderProductionSectionFeedback(c, p, s.productionSection(v, &b, 4))
		if pending == 4 {
			s.renderProductionRecoveryDetails(c, p, v, b)
		}
		if remoteChanged && !m.NeedsAdoption {
			label(c, "远端 release 有批次之外的新提交，请核对差异。", 12, p.amber).Wrap()
		}
		s.renderProductionMergedBranches(c, p, b)
	}, mergeActions)
	productionCard(c, p, "production-build-card", "构建生产 Tag", s.productionBuildStatus(v, &b, m), func() {
		if m.Ready {
			label(c, b.TagPlan.Tag, 13, p.blue).FontWeight(550).Wrap().Tooltip(b.TagPlan.Commit)
		} else if !m.CanBuild {
			label(c, m.BuildReason, 12, p.muted).Wrap()
		}
		s.renderProductionSectionFeedback(c, p, m.Build)
		if m.ShowSync && !conflict {
			s.renderProductionRelations(c, p, v, b, blocked)
		}
		if pending == 5 || pending == 6 {
			s.renderProductionRecoveryDetails(c, p, v, b)
		}
		s.renderProductionTagRecords(c, p, v, b)
	}, func() {
		if pending == 5 || pending == 6 {
			s.renderProductionRecoveryActions(c, p, v, b)
			s.renderProductionBuildRefresh(c, p, v, b)
			return
		}
		if m.Ready {
			diffLabel := "查看本次构建差异"
			if strings.TrimSpace(b.TagPlan.Diff) == "" {
				diffLabel = "无差异"
			}
			if productionButton(c, "production-tag-diff", diffLabel, p, false, false) {
				baseline := "release 初始提交"
				if b.ReleaseReused {
					baseline = "主分支提交"
				}
				s.openProductionDiff(v, "本次构建差异", b.ReleaseBranch, firstNonEmpty(lastProductionTagName(b), baseline), b.TagPlan.Commit, b.LastTagCommit(), false)
			}
		}
		s.renderProductionBuildRefresh(c, p, v, b)
		if !conflict && (m.ShowSync || m.NeedsAdoption) {
			if productionButton(c, "production-recheck-build", "重新检查", p, false, blocked) {
				s.productionInspect(productionBuildRecheck)
			}
			if m.NeedsAdoption && productionButton(c, "production-adopt", "查看并采纳远端", p, true, blocked) {
				s.confirmProductionAdopt(v, b)
			}
			return
		}
		if productionButton(c, "production-publish", "构建 Tag", p, true, blocked || !m.CanBuild) {
			s.productionInspect("build-preview")
		}
	})
}

// A service without a created release still shows the full workflow. These
// controls have no operation callbacks and never fabricate a batch identity.
func (s *app) renderProductionWaitingRelease(c *ui.Context, p palette, v *productionView, b *production.Batch) {
	waiting := productionCardStatus{Text: "待创建 release", State: "pending"}
	productionCard(c, p, "production-merge-card", "合并分支", waiting, func() {
		if b != nil && productionHasConflict(*b) {
			label(c, "请先处理当前合并冲突。", 12, p.muted).Wrap()
		} else {
			s.renderProductionFeaturePicker(c, p, v, b, true)
		}
		s.renderProductionMergedBranches(c, p, production.Batch{})
	}, func() {
		productionButton(c, "production-feature-diff", "查看差异", p, false, true)
		productionButton(c, "production-merge", "合并到 release", p, true, true)
	})
	productionCard(c, p, "production-build-card", "构建生产 Tag", waiting, nil, func() {
		productionButton(c, "production-publish", "构建 Tag", p, true, true)
	})
}

func (s *app) renderProductionFeaturePicker(c *ui.Context, p palette, v *productionView, b *production.Batch, disabled bool) {
	releaseBranch, mainBranch := "", ""
	if b != nil && b.InitialSHA != "" {
		releaseBranch, mainBranch = b.ReleaseBranch, b.Target.MainBranch
	} else {
		disabled = true
	}
	ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		previous := v.Branch
		combo := ui.ComboboxBase(c.Key("production-feature"), &v.Branch)
		combo.Input.Width(560).MaxWidthPercent(100).MinWidth(0).Height(38).Padding(0, 34, 0, 12).Radius(8).Background(p.surface).Border(1, p.line).Placeholder("搜索或填写远端分支").ReadOnly(disabled).Disabled(disabled).Label("待合并的单个远端分支").Tooltip(v.Branch).OnChange(v.productionBranchChanged)
		if disabled {
			combo.Input.Background(p.soft)
		} else if combo.Input.Focused() {
			combo.Input.Border(2, p.blue)
		} else if combo.Input.Hovered() {
			combo.Input.Border(1, p.blue)
		}
		drawTaskComboboxChevron(combo.Input, p)
		combo.Popup(func(panel ui.Element) {
			if disabled {
				return
			}
			panel.Padding(4).MaxHeight(260).Background(p.surface).Border(1, p.line).Radius(9)
			ui.Scroll(c).FillWidth().MaxHeight(252).Children(func() {
				if v.Preview == nil {
					return
				}
				for _, branch := range v.Preview.Branches {
					if branch == releaseBranch || branch == mainBranch {
						continue
					}
					if combo.Filtering() && !strings.Contains(strings.ToLower(branch), strings.ToLower(v.Branch)) {
						continue
					}
					item := combo.Item(branch).FillWidth().Height(30).Padding(0, 10).Radius(6)
					if item.Highlighted() {
						item.Background(p.selected)
					}
					item.Tooltip(branch).Children(func() { label(c, branch, 12, p.text).SingleLine() })
				}
			})
		})
		if branch, chosen := combo.Chosen(); chosen && !disabled {
			v.Branch = branch
		}
		if previous != v.Branch {
			v.productionBranchChanged()
		}
	})
}

// The saved successful merges are the authority. Selecting, previewing or
// failing to merge a branch never adds a record here. The full history remains
// intact; only the display is deduplicated, latest successful occurrence first.
func productionMergedBranchNames(branches []production.MergedBranch) []string {
	var names []string
	seen := map[string]bool{}
	for i := len(branches) - 1; i >= 0; i-- {
		name := branches[i].Branch
		if name != "" && !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	return names
}

func (s *app) renderProductionMergedBranches(c *ui.Context, p palette, b production.Batch) {
	names := productionMergedBranchNames(b.Branches)
	if len(names) == 0 {
		label(c, "暂无已合并分支", 12, p.muted).Wrap()
		return
	}
	ui.Column(c.Key("production-merged-branches-" + b.ID)).FillWidth().MinWidth(0).Gap(6).Label("已合并分支记录").Children(func() {
		for _, name := range names {
			label(c, "已合并："+name, 12, p.text).FillWidth().MinWidth(0).Wrap().Selectable().Tooltip(name)
		}
	})
}

func (s *app) renderProductionFeatureActions(c *ui.Context, p palette, v *productionView, b production.Batch, disabled bool) {
	if productionButton(c, "production-feature-diff", "查看差异", p, false, disabled || strings.TrimSpace(v.Branch) == "") {
		s.productionRequestFor(v, application.Action{Kind: "production.feature-preview", Payload: map[string]any{"batchId": b.ID, "branch": v.Branch}}, "feature-diff")
	}
	if productionButton(c, "production-merge", "合并到 release", p, true, disabled || strings.TrimSpace(v.Branch) == "") {
		s.productionRequestFor(v, application.Action{Kind: "production.feature-preview", Payload: map[string]any{"batchId": b.ID, "branch": v.Branch}}, "feature-preview")
	}
}

func (s *app) renderProductionRecoveryDetails(c *ui.Context, p palette, v *productionView, b production.Batch) {
	if merge := b.Intent.Merge; merge != nil {
		if productionHasConflict(b) {
			s.renderProductionConflict(c, p, v, b)
		} else {
			productionInfoRow(c, p, "production-recovery-target", "目标", b.Target.Remote+"/"+merge.TargetBranch, "源提交："+merge.SourceSHA+"\n原目标："+merge.BeforeSHA)
			productionInfoRow(c, p, "production-recovery-worktree", "隔离工作区", merge.Worktree, "")
		}
	}
}

func (s *app) renderProductionRecoveryActions(c *ui.Context, p palette, v *productionView, b production.Batch) {
	if b.Intent.Merge != nil && productionButton(c, "production-open-ide", "打开 IDE", p, false, v.Busy) {
		s.productionRequestFor(v, application.Action{Kind: "production.open-ide", Payload: map[string]any{"batchId": b.ID}}, "")
	}
	if productionButton(c, "production-resume", "校验并继续", p, !productionHasConflict(b), v.Busy || b.Phase == "ABORTING") {
		s.confirmProductionResume(v, b)
	}
	if b.Intent.Merge != nil && productionButton(c, "production-pending-preview", "核对远端变化", p, false, v.Busy || b.Phase == "ABORTING") {
		s.productionRequestFor(v, application.Action{Kind: "production.pending-preview", Payload: map[string]any{"batchId": b.ID}}, "pending-preview")
	}
	if productionCanAbort(b) && productionButton(c, "production-abort-merge", "撤回合并", p, false, v.Busy) {
		s.confirmProductionAbort(v, b)
	}
	if b.Intent.Kind == "tag" && productionButton(c, "production-reprepare-tag", "重新检查编号与基线", p, false, v.Busy) {
		s.confirmProductionReprepare(v, b)
	}
	if b.Intent.Step == "main" && v.Preview != nil && v.Preview.ProductionSHA != "" && productionButton(c, "production-reconfirm-main", "重新确认生产基线并合并主分支", p, false, v.Busy || b.Phase == "ABORTING") {
		s.confirmProductionMain(v)
	}
}

func (s *app) renderProductionPendingHistory(c *ui.Context, p palette, d *productionHistoryDialog, b production.Batch, blocked bool) {
	i := b.Intent
	if i == nil {
		return
	}
	label(c, "保留的操作记录 · "+i.Step, 13, p.text).FontWeight(600)
	if i.Kind == "tag" {
		label(c, "未确认 Tag："+i.Tag, 13, p.amber)
		label(c, "提交："+i.TagCommit+"\n对象："+i.TagObject, 11, p.muted).Wrap().Selectable()
	}
	if m := i.Merge; m != nil {
		label(c, "目标："+b.Target.Remote+"/"+m.TargetBranch+"\n源提交："+m.SourceSHA+"\n原目标："+m.BeforeSHA, 11, p.muted).Wrap().Selectable()
		label(c, m.Worktree, 11, p.muted).Wrap().Selectable()
		if len(m.Conflicts) > 0 {
			label(c, strings.Join(m.Conflicts, "\n"), 11, p.amber).Wrap()
		}
		if !d.readOnly && productionButton(c, "production-ended-open-ide", "打开保留工作区", p, false, blocked) {
			s.requestProductionHistoryDetail(d, b, "production.open-ide")
		}
	}
	if i.ResultConfirmed {
		label(c, "原步骤已确认；后续阶段未继续。", 12, p.muted).Wrap()
	} else if !d.readOnly && productionButton(c, "production-ended-reconcile", "核对远端结果", p, false, blocked) {
		s.requestProductionHistoryDetail(d, b, "production.reconcile-ended")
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

// Only a foreground build's fresh preparation reaches this continuation.
// Refreshing, restoring a saved plan, and background probes never publish.
func (s *app) publishProductionTag(v *productionView, b production.Batch) {
	if !s.productionDisplayedBatchCurrent(v, b) || v.Busy || b.Ended || b.Intent != nil || !productionTagPlanCurrent(v, &b) {
		return
	}
	plan := *b.TagPlan
	current := s.productionBatch(v)
	if current.Ended || current.Intent != nil || current.InitialSHA == "" || current.TagPlan == nil || plan.Token == "" ||
		plan.Preview.Target != b.Target || plan.Commit != b.ReleaseSHA || plan.Commit != current.ReleaseSHA ||
		current.TagPlan.Token != plan.Token || current.TagPlan.Tag != plan.Tag || !productionTagPlanCurrent(v, current) {
		return
	}
	s.productionRequestFor(v, application.Action{Kind: "production.publish", Payload: map[string]any{"batchId": b.ID, "token": plan.Token, "confirmed": true}}, "")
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
	notices := []string{"保留主分支已有全部代码；合并成功后推送。"}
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
