package desktop

import (
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

type productionConfirmationContent struct {
	Title, Source, Destination, Detail string
	ConfirmLabel                       string
	Notices                            []string
	Current                            func() bool
}

// The summary shows ref names. Full commit identities remain captured in the
// caller's continuation and the collapsed details.
func (s *app) confirmProduction(v *productionView, target production.Target, content productionConfirmationContent, confirmed func()) {
	if !s.productionAvailable() || v == nil || s.releaseUnit.state.production == nil || s.productionView() != v {
		return
	}
	if !s.showConfirmationDialog(content.Title, "", content.Detail, []confirmationDialogButton{
		{label: firstNonEmpty(content.ConfirmLabel, "继续"), primary: true}, {label: "取消"},
	}, 1, 1, func(button int) {
		if button == 0 && confirmed != nil {
			confirmed()
		}
	}) {
		return
	}
	dialog := s.confirmationDialog
	dialog.Summary = []confirmationDialogField{{Label: "服务", Value: target.ServiceName}}
	if content.Source != "" {
		dialog.Summary = append(dialog.Summary, confirmationDialogField{Label: "来源", Value: content.Source})
	}
	if content.Destination != "" {
		dialog.Summary = append(dialog.Summary, confirmationDialogField{Label: "目标", Value: content.Destination})
	}
	dialog.Summary = append(dialog.Summary, confirmationDialogField{Label: "仓库", Value: target.Repository}, confirmationDialogField{Label: "远端", Value: target.Remote})
	dialog.Summary = append(dialog.Summary, confirmationDialogField{Label: "功能分支合并", Value: firstNonEmpty(target.MergeMode, "merge")})
	dialog.Notices = append([]string(nil), content.Notices...)
	dialog.FoldDetail = true
	current := s.productionConfirmationCurrent(v)
	dialog.Current = func() bool {
		return current() && (content.Current == nil || content.Current())
	}
}

func (s *app) productionConfirmationCurrent(v *productionView) func() bool {

	home, batch, selection, state := s.snapshot.Home, v.BatchID, v.Selection, s.releaseUnit.state.production
	generation := v.Generation
	baselineKnown := v.Preview != nil && v.Preview.ProductionSHA != ""
	checkedConfig, scope, configCurrent := s.settingsUnit.state.configJSON, productionConfigScope(s.settingsUnit.state.configJSON), true
	return func() bool {
		// Configuration parsing happens only when its immutable JSON changes,
		// never on every frame while the dialog is displayed.
		if checkedConfig != s.settingsUnit.state.configJSON {
			checkedConfig = s.settingsUnit.state.configJSON
			configCurrent = productionConfigScope(checkedConfig) == scope
		}
		if baselineKnown && (v.Preview == nil || v.Preview.ProductionSHA == "") {
			return false
		}
		return s.productionAvailable() && s.releaseUnit.state.production == state && s.page == "production" && state.views[state.selected] == v &&
			s.snapshot.Home == home && v.BatchID == batch && v.Selection == selection && v.Generation == generation && configCurrent
	}
}

func (s *app) confirmProductionEnd(v *productionView, b production.Batch) {
	id := b.ID
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title:  "结束生产批次",
		Source: firstNonEmpty(b.ReleaseBranch, "初始化批次"), Destination: "结束批次",
		Detail:  productionTargetDetail(b.Target) + "\n批次：" + b.ReleaseBranch + "\nrelease 提交：" + b.ReleaseSHA,
		Notices: []string{"保留远端分支、Tag、历史和未完成工作区。"},
	}, func() {
		s.requestProductionEnd(v, id, "")
	})
}

func (s *app) requestProductionEnd(v *productionView, id, follow string) {
	s.productionRequestFor(v, application.Action{Kind: "production.end", Payload: map[string]any{"batchId": id, "confirmed": true}}, follow)
}

func (s *app) confirmProductionAdopt(v *productionView, b production.Batch) {
	if v.Preview == nil {
		return
	}
	id, sha, diff := b.ID, v.Preview.ReleaseSHA, v.Preview.Diff
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title:  "采纳远端 release",
		Source: b.Target.Remote + "/" + b.ReleaseBranch, Destination: "当前批次 · " + b.ReleaseBranch,
		Detail:  productionTargetDetail(b.Target) + "\n当前批次提交：" + b.ReleaseSHA + "\n远端提交：" + sha + "\n" + diff,
		Notices: []string{"仅允许保留原批次历史的新增提交。"},
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.accept-remote", Payload: map[string]any{"batchId": id, "releaseSha": sha, "confirmed": true}}, "")
	})
}

func productionResumeLabel(intent *production.Intent) string {
	if intent != nil && intent.Kind == "tag" {
		return "校验并继续推送"
	}
	return "校验并继续"
}

func (s *app) confirmProductionResume(v *productionView, b production.Batch) {
	if b.Intent == nil {
		return
	}
	if m := b.PendingMainReview(); m != nil {
		if m.ReviewURL != "" {
			s.requestProductionReview(v, b, *m)
			return
		}
		review := *m
		s.confirmProduction(v, b.Target, productionConfirmationContent{
			Title: "创建主分支 MR", ConfirmLabel: "创建 MR",
			Source: "生产 Tag " + b.Intent.Preview.ProductionTag, Destination: b.Target.Remote + "/" + m.TargetBranch,
			Notices: []string{"将已保存的合并结果推送到独立分支，由有权限的同事在 GitLab 合并。"},
			Detail:  productionTargetDetail(b.Target) + "\nMR 源分支：" + m.Branch + "\n合并提交：" + m.AfterSHA,
			Current: func() bool { return !v.Busy && s.productionReviewCurrent(v, b, review) },
		}, func() { s.requestProductionReview(v, b, review) })
		return
	}
	id, intent := b.ID, *b.Intent
	source, destination := b.ReleaseBranch, "Tag "+intent.Tag
	var notices []string
	detail := productionTargetDetail(b.Target)
	if merge := intent.Merge; merge != nil {
		source = firstNonEmpty(intent.SourceBranch, "已确认源提交")
		destination = b.Target.Remote + "/" + merge.TargetBranch
		notices = append(notices, "先在 IDE 解决冲突并完成合并提交，原工作区会保留。")
		detail += "\n源提交：" + merge.SourceSHA + "\n目标提交：" + merge.BeforeSHA + "\n工作区：" + merge.Worktree
	} else if intent.Kind == "tag" {
		notices = append(notices, "先核对远端 Tag，确认尚未收到且校验通过后再推送。")
		detail += "\nTag：" + intent.Tag + "\nTag 提交：" + intent.TagCommit + "\nTag 对象：" + intent.TagObject
	} else {
		source, destination = b.Target.Remote+"/"+b.Target.MainBranch, b.ReleaseBranch
		detail += "\n主分支提交：" + intent.Preview.MainSHA + "\nrelease：" + b.ReleaseBranch
	}
	detail += "\n" + intent.Preview.Commits + "\n" + intent.Preview.Diff
	s.confirmProduction(v, b.Target, productionConfirmationContent{Title: productionResumeLabel(&intent), Source: source, Destination: destination, Detail: detail, Notices: notices}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.resume", Payload: map[string]any{"batchId": id, "confirmed": true}}, "")
	})
}

func (s *app) confirmProductionReprepare(v *productionView, b production.Batch) {
	if b.Intent == nil || b.Intent.Kind != "tag" {
		return
	}
	id := b.ID
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title:  "重新准备 Tag",
		Source: "Tag " + b.Intent.Tag, Destination: "重新检查编号与生产基线",
		Detail:  productionTargetDetail(b.Target) + "\n原 Tag：" + b.Intent.Tag + "\n提交：" + b.Intent.TagCommit + "\nTag 对象：" + b.Intent.TagObject,
		Notices: []string{"已存在的远端 Tag 不会覆盖。"},
	}, func() {
		s.productionRequestFor(v, application.Action{Kind: "production.reprepare-tag", Payload: map[string]any{"batchId": id, "confirmed": true}}, "")
	})
}
