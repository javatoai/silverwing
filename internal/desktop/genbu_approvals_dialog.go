package desktop

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type genbuApprovalsDialogState struct {
	open, listed, detailed     bool
	source                     genbuServiceReadScope
	openedAt                   time.Time
	list                       production.GenbuApprovalPage
	listPage                   int
	detail                     production.GenbuApprovalDetail
	detailID                   int64
	listError, detailError     string
	listRequest, detailRequest *genbuReadRequest
	listScroll, detailScroll   *ui.ScrollState
	comparisonFile             string
	comparison                 *editor.DiffState
	metadataOpen               bool
	metadataVisible            *ui.Signal[bool]
	approvalError              string
}

func (s *app) openTaskServiceApprovals(v *taskServicesView, row *taskServiceRow, approvalID int64) {
	s.openTaskServiceApprovalsAt(v, row, approvalID, time.Time{})
}

func (s *app) openTaskServiceApprovalsAt(v *taskServicesView, row *taskServiceRow, approvalID int64, attemptedAt time.Time) {
	if v == nil || row == nil || (row.environment != "uat" && row.environment != "prod") {
		return
	}
	source := genbuServiceReadScope{view: v, row: row, epoch: v.epoch}
	if !s.genbuServiceReadCurrent(source) {
		return
	}
	s.closeTaskServiceDialog(v, v.dialog)
	s.closeGenbuReadDialogs()
	d := &genbuApprovalsDialogState{open: true, source: source, openedAt: genbuApprovalRangeEnd(attemptedAt, time.Now())}
	s.genbuApprovals = d
	if approvalID > 0 {
		s.readGenbuApprovalDetail(d, approvalID)
		return
	}
	s.readGenbuApprovals(d, 1)
}

func genbuApprovalRangeEnd(attemptedAt, now time.Time) time.Time {
	if attemptedAt.IsZero() {
		return now
	}
	// Approval creation can cross midnight after a local submit begins.
	followingDay := domain.SilverWingLocalDate(attemptedAt).AddDate(0, 0, 1)
	today := domain.SilverWingLocalDate(now)
	if followingDay.After(today) {
		return today
	}
	return followingDay
}

func (s *app) genbuApprovalsCurrent(d *genbuApprovalsDialogState) bool {
	return d != nil && d.open && s.genbuApprovals == d && s.genbuServiceReadCurrent(d.source)
}

func (s *app) readGenbuApprovals(d *genbuApprovalsDialogState, page int) {
	if !s.genbuApprovalsCurrent(d) || d.detailID != 0 {
		return
	}
	d.listError, d.listed = "", false
	d.listPage = page
	d.list = production.GenbuApprovalPage{}
	d.listScroll = ui.NewScrollState()
	request := s.taskServiceAction(d.source.view, d.source.row, "task.services.approvals")
	request.Payload["openedAt"] = d.openedAt
	request.Payload["page"] = page
	s.runGenbuRead(&d.listRequest, func() bool { return s.genbuApprovalsCurrent(d) && d.detailID == 0 }, request, func(result application.ActionResult, err error) {
		data, err := genbuReadData[production.GenbuApprovalPage](result, err)
		if err != nil {
			d.listError = err.Error()
			return
		}
		if slices.ContainsFunc(data.Items, func(item production.GenbuApprovalItem) bool { return item.Environment != d.source.row.environment }) {
			d.listError = "Genbu 审批列表与当前环境不匹配"
			return
		}
		d.listed, d.list = true, data
	})
}

func (s *app) readGenbuApprovalDetail(d *genbuApprovalsDialogState, id int64) {
	if !s.genbuApprovalsCurrent(d) || id <= 0 {
		return
	}
	cancelGenbuRead(&d.listRequest)
	d.setMetadataOpen(false)
	if d.detailID != id {
		d.comparisonFile = ""
	}
	d.detailID, d.detailError, d.detailed = id, "", false
	d.detail, d.comparison, d.approvalError = production.GenbuApprovalDetail{}, nil, ""
	d.detailScroll = ui.NewScrollState()
	request := s.taskServiceAction(d.source.view, d.source.row, "task.services.approval-detail")
	request.Payload["approvalId"] = strconv.FormatInt(id, 10)
	s.runGenbuRead(&d.detailRequest, func() bool { return s.genbuApprovalsCurrent(d) && d.detailID == id }, request, func(result application.ActionResult, err error) {
		data, err := genbuReadData[production.GenbuApprovalDetail](result, err)
		if err != nil {
			d.detailError = err.Error()
			return
		}
		if data.ID != id || data.Environment != d.source.row.environment {
			d.detailError = "Genbu 审批详情与当前审批编号或环境不匹配"
			return
		}
		s.setGenbuApprovalDetail(d, data)
	})
}

func (s *app) setGenbuApprovalDetail(d *genbuApprovalsDialogState, data production.GenbuApprovalDetail) {
	defer s.publishGenbuReadDialogs()
	d.detailed, d.detail, d.comparison = true, data, nil
	if d.source.row.environment == "uat" && genbuApprovalTerminal(data.Status) && s.taskServicesUnit.approvalWrites[data.ID] != genbuApprovalSubmitting {
		delete(s.taskServicesUnit.approvalWrites, data.ID)
	}
}

func (s *app) backToGenbuApprovals(d *genbuApprovalsDialogState) {
	defer s.publishGenbuReadDialogs()
	if !s.genbuApprovalsCurrent(d) {
		return
	}
	cancelGenbuRead(&d.detailRequest)
	d.detailID, d.detailError, d.detailed = 0, "", false
	d.detail, d.comparison = production.GenbuApprovalDetail{}, nil
	d.comparisonFile, d.approvalError = "", ""
	d.setMetadataOpen(false)
	if !d.listed {
		s.readGenbuApprovals(d, max(1, d.listPage))
	}
}

func (d *genbuApprovalsDialogState) setMetadataOpen(open bool) {
	d.metadataOpen = open
	if d.metadataVisible != nil {
		d.metadataVisible.Set(open)
	}
}

func (s *app) renderGenbuApprovalsDialog(p palette, d *genbuApprovalsDialogState) {
	if d.metadataVisible == nil {
		d.metadataVisible = ui.NewSignal(d.metadataOpen)
	}
	if d.listScroll == nil {
		d.listScroll = ui.NewScrollState()
	}
	if d.detailScroll == nil {
		d.detailScroll = ui.NewScrollState()
	}
	changed := s.genbuReadChanges()
	title := func() string {
		changed.Get()
		if d.detailID > 0 {
			return "审批详情 #" + strconv.FormatInt(d.detailID, 10)
		}
		return "配置审批"
	}
	closeDialog := func() {
		if s.genbuApprovals == d {
			s.closeGenbuReadDialogs()
		}
	}
	genbuReadDialog(p, "genbu-approvals", title, d.source.view.dialogScope(d.source.row), closeDialog, func(panel ui.Element) {
		panel.OnShortcut(0, ui.KeyEscape, closeDialog)
		ui.Dynamic(func() {
			changed.Get()
			if d.detailID > 0 {
				s.renderGenbuApprovalDetail(p, d)
			} else {
				s.renderGenbuApprovalList(p, d)
			}
		})
	})
	ui.DynamicOn(func() int64 {
		changed.Get()
		if d.metadataVisible.Get() && d.detailed && d.detailID == d.detail.ID {
			return d.detailID
		}
		return 0
	}, func(id int64) {
		if id != 0 {
			s.renderGenbuApprovalMetadataDialog(p, d)
		}
	})
}

func (s *app) renderGenbuApprovalMetadataDialog(p palette, d *genbuApprovalsDialogState) {
	c := ui.Current()
	data := d.detail
	title := "审批信息 #" + strconv.FormatInt(data.ID, 10)
	scope := d.source.view.dialogScope(d.source.row)
	closeDialog := func() { d.setMetadataOpen(false) }
	ui.DialogBaseDismiss(d.metadataVisible, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
		panel.Key("genbu-approval-metadata-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(1, min(560, c.Size().Get().Width-32))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(1, c.Size().Get().Height-32)) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16)).
			Label(title).Description(scope).OnShortcut(0, ui.KeyEscape, closeDialog).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					label(title, 17, p.text).Style(style.FontWeight(600))
					label(scope, 12, p.muted).Style(style.SingleLine(true)).Tooltip(scope)
				})
				iconButton("genbu-approval-metadata-close", "close", "关闭", p).OnClick(closeDialog)
			})
			ui.Divider()
			ui.ScrollView().Key("genbu-approval-metadata-body").Style(style.Width(style.Fill), style.MinHeight(0), style.Shrink(1), style.Gap(9)).Children(func() {
				renderGenbuApprovalField(p, "审批状态", genbuApprovalStatusLabel(data.Status))
				renderGenbuApprovalField(p, "执行结果", data.Result)
				ui.Divider()
				renderGenbuApprovalMetadata(p, data)
			})
		})
	}, closeDialog)
}

func (s *app) renderGenbuApprovalList(p palette, d *genbuApprovalsDialogState) {
	if d.listRequest != nil {
		label("正在查询审批…", 12, p.muted).Style(style.Wrap(true))
	}
	if d.listError != "" {
		label(d.listError, 12, p.danger).Style(style.Wrap(true)).Selectable()
		ui.Button("重试本页").Key("genbu-approval-retry-page").Style(style.AlignSelf(style.Start)).OnClick(func() {
			s.readGenbuApprovals(d, d.listPage)
		})
	}
	if !d.listed {
		return
	}
	ui.ScrollView().Key("genbu-approval-list").TrackScroll(d.listScroll).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Gap(0)).Children(func() {
		for index, item := range d.list.Items {
			if index > 0 {
				ui.Divider()
			}
			s.renderGenbuApprovalRow(p, d, item)
		}
	})
	if d.list.Page > 1 || d.list.Total > 0 {
		genbuReadPagination(p, d.list.Page, d.list.PageSize, d.list.Total, false, false,
			func(page int) { s.readGenbuApprovals(d, page) })
	}
}

func genbuApprovalStatusLabel(status string) string {
	switch strings.ToLower(status) {
	case "pending", "待处理":
		return "待审批"
	case "approved":
		return "已通过"
	case "rejected":
		return "已驳回"
	case "revoked":
		return "已撤销"
	default:
		return firstNonEmpty(status, "未返回")
	}
}

func (s *app) renderGenbuApprovalRow(p palette, d *genbuApprovalsDialogState, item production.GenbuApprovalItem) {
	id := "#" + strconv.FormatInt(item.ID, 10)
	ui.Row().Style(style.Width(style.Fill), style.Padding(9, 6), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				label(id, 13, p.text).Style(style.FontWeight(600), style.NoWrap(true))
				label(genbuApprovalStatusLabel(item.Status), 12, p.text).Style(style.NoWrap(true))
				if item.Result != "" {
					label("执行结果  "+item.Result, 11, p.muted).Style(style.Wrap(true))
				}
			})
			if metadata := strings.Join(nonemptyGenbuApprovalFields(item.Creator, item.CreatedAt), " · "); metadata != "" {
				label(metadata, 11, p.muted).Style(style.Wrap(true))
			}
		})
		ui.Button("查看详情").Key("details").Label("查看审批 " + id).Style(style.NoShrink(true)).OnClick(func() {
			s.readGenbuApprovalDetail(d, item.ID)
		})
	})
}

func nonemptyGenbuApprovalFields(fields ...string) []string {
	return slices.DeleteFunc(fields, func(field string) bool { return strings.TrimSpace(field) == "" })
}

func renderGenbuApprovalField(p palette, field, value string) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
		label(field, 12, p.muted).Style(style.Width(84), style.NoShrink(true), style.Wrap(true))
		label(firstNonEmpty(value, "未返回"), 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
	})
}

func (s *app) renderGenbuApprovalDetail(p palette, d *genbuApprovalsDialogState) {
	writeState := s.taskServicesUnit.approvalWrites[d.detailID]
	ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
		ui.Button("返回审批列表").Key("genbu-approval-back").OnClick(func() {
			s.backToGenbuApprovals(d)
		})
		ui.Button("刷新详情").Key("genbu-approval-reload").Disabled(d.detailRequest != nil || d.detailID == 0 || writeState == genbuApprovalSubmitting).OnClick(func() {
			s.readGenbuApprovalDetail(d, d.detailID)
		})
		if d.detailed && len(d.detail.Changes) > 0 {
			ui.Spacer()
			ui.Button("审批信息").Key("genbu-approval-metadata").OnClick(func() {
				d.setMetadataOpen(true)
			})
		}
	})
	if d.detailRequest != nil {
		label("正在读取审批详情…", 12, p.muted).Style(style.Wrap(true))
	}
	if d.detailError != "" {
		label(d.detailError, 12, p.danger).Style(style.Wrap(true)).Selectable()
	}
	if !d.detailed {
		renderGenbuApprovalWriteStatus(p, d, writeState)
		return
	}
	data := d.detail
	note := data.ComparisonNote
	if note == "" && len(data.Changes) == 0 {
		note = "没有可显示的配置差异。"
	}
	if note != "" {
		label(note, 12, p.muted).Style(style.Wrap(true), style.NoShrink(true))
	}
	if len(data.Changes) == 0 {
		ui.ScrollView().Key("genbu-approval-detail").TrackScroll(d.detailScroll).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(8, 0), style.Gap(9)).Children(func() {
			renderGenbuApprovalField(p, "审批状态", genbuApprovalStatusLabel(data.Status))
			renderGenbuApprovalField(p, "执行结果", data.Result)
			ui.Divider()
			renderGenbuApprovalMetadata(p, data)
		})
	} else {
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(16), style.Align(style.Center), style.Wrap(true)).Children(func() {
			label("审批状态", 12, p.muted).Style(style.NoWrap(true))
			label(genbuApprovalStatusLabel(data.Status), 12, p.text).Style(style.FontWeight(600), style.NoWrap(true))
			label("执行结果", 12, p.muted).Style(style.NoWrap(true))
			label(firstNonEmpty(data.Result, "未返回"), 12, p.text).Style(style.Wrap(true))
		})
		renderGenbuApprovalComparison(p, d)
	}
	renderGenbuApprovalWriteStatus(p, d, writeState)
	if data.CanApprove && genbuApprovalPending(data.Status) && canEditTaskServiceConfig(d.source.view, d.source.row) {
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Justify(style.End)).Children(func() {
			canApprove := s.canApproveGenbuDetail(d, data.ID, data.Revision)
			productionButton("genbu-approval-accept", "同意审批", p, true, !canApprove).OnClick(func() {

				s.confirmGenbuApproval(d)
				s.publishConfirmationDialog()
				s.refreshDesktop()
			})
		})
	}
}

func renderGenbuApprovalMetadata(p palette, data production.GenbuApprovalDetail) {
	renderGenbuApprovalField(p, "服务", data.Service)
	renderGenbuApprovalField(p, "创建人", data.Creator)
	renderGenbuApprovalField(p, "创建时间", data.CreatedAt)
	renderGenbuApprovalField(p, "审批人", data.Approver)
	renderGenbuApprovalField(p, "审批时间", data.ApprovedAt)
	for _, field := range slices.Sorted(maps.Keys(data.Details)) {
		renderGenbuApprovalField(p, field, data.Details[field])
	}
	if len(data.FileNames) > 0 {
		renderGenbuApprovalField(p, "配置文件", strings.Join(data.FileNames, "\n"))
	}
}

func renderGenbuApprovalComparison(p palette, d *genbuApprovalsDialogState) {
	changes := d.detail.Changes
	index := slices.IndexFunc(changes, func(change production.GenbuApprovalConfigChange) bool { return change.File == d.comparisonFile })
	if index < 0 {
		index = 0
	}
	file := ui.NewSignal(changes[index].File)
	if len(changes) > 1 {
		files := make([]string, len(changes))
		for index, change := range changes {
			files[index] = change.File
		}
		ui.Select(file, files).Key("genbu-approval-file").
			Style(style.AlignSelf(style.Start), style.Width(350), style.MaxWidth(style.Percent(100)), style.Height(32), style.NoShrink(true)).
			Label("选择审批配置文件").Tooltip(file)
	} else {
		label(file.Peek(), 12, p.text).Style(style.FontWeight(600), style.SingleLine(true), style.NoShrink(true)).Tooltip(file)
	}
	ui.DynamicOn(file.Get, func(selected string) {
		index := slices.IndexFunc(changes, func(change production.GenbuApprovalConfigChange) bool { return change.File == selected })
		if index < 0 {
			return
		}
		change := changes[index]
		if d.comparison == nil || d.comparisonFile != change.File {
			d.comparisonFile = change.File
			d.comparison = &editor.DiffState{
				Old: taskServiceConfigEditorBuffer(change.File, change.Before), New: taskServiceConfigEditorBuffer(change.File, change.After),
				Layout: editor.DiffSplit, ExpandUnchanged: true, Inline: editor.DiffInlineWordAlt,
				Indicators: editor.DiffClassic, SyncHorizontal: true,
				Font: editor.Font{Family: "monospace", Size: textEditorFontSize}, LineHeight: textEditorLineHeight,
			}
		}
		d.comparison.Theme = textEditorTheme(p)
		before, after := "当前配置（读取时）", "审批变更"
		if !change.BeforeExists {
			before = "当前配置（文件不存在）"
		}
		if !change.AfterExists {
			after += "（已删除）"
		}
		if change.BeforeExists && change.AfterExists && change.Before == change.After {
			label("脱敏后两侧的可见内容一致。", 12, p.muted).Style(style.Wrap(true), style.NoShrink(true))
		}
		ui.Column().Key("genbu-approval-compare").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(30), style.NoShrink(true), style.Background(p.soft), style.Align(style.Center)).Children(func() {
				for _, title := range []string{before, after} {
					ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(0, 10)).Children(func() {
						label(title, 12, p.muted).Style(style.SingleLine(true))
					})
				}
			})
			editor.DiffView(d.comparison).Key(fmt.Sprintf("%d:%s", d.detailID, change.File)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
		})
	})
}
