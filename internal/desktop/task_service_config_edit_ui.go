package desktop

import (
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (s *app) renderTaskServiceConfigEdit(p palette, v *taskServicesView, dialog *taskServiceDialog) {
	c := ui.Current()
	changed := s.desktopState().changes
	edit, row := &dialog.edit, dialog.row
	key := taskServiceConfigEditKey(v, row)
	submitting := func() bool { changed.Get(); return s.taskServicesUnit.configSubmissions[key] }
	locked := func() bool { return submitting() || edit.busy() }
	files := ui.NewMemoFunc(func() []string { changed.Get(); return edit.files }, slices.Equal)
	selected := ui.NewSignal(firstNonEmpty(edit.pendingRead.file, edit.file, "选择配置文件"))
	presentSelection := func() string { return firstNonEmpty(edit.pendingRead.file, edit.file, "选择配置文件") }
	ui.Watch(func() string {
		changed.Get()
		return presentSelection()
	}, func(file, _ string) { selected.Set(file) })
	ui.Show(func() bool { return len(files.Get()) > 1 }, func() {
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
			ui.Select(selected, files).Key("config-edit-file").
				Style(style.Grow(1), style.MinWidth(90), style.MaxWidth(350), style.Height(32)).
				Disabled(locked).Label("选择配置文件").Tooltip(selected).OnChange(func() {
				s.chooseTaskServiceConfigFile(v, dialog, selected.Peek())
				selected.Set(presentSelection())
				s.refreshDesktop()
			})
		})
	})

	ui.DynamicOn(func() *editor.DiffState { changed.Get(); return edit.diff }, func(diff *editor.DiffState) {
		if diff == nil {
			s.renderTaskServiceConfigEditWaiting(p, v, dialog, changed, locked)
			return
		}
		editable := func() bool { return !submitting() && (edit.pendingRead.file == "" || edit.pendingRead.keepDraft) }
		diff.Editable, diff.Theme = editable(), textEditorTheme(p)
		ui.Column().Key("config-edit-compare").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0),
			style.MinWidth(0), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(30), style.NoShrink(true), style.Background(p.soft), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 10)).Children(func() {
					label("原配置（只读）", 12, p.muted).Style(style.SingleLine(true))
				})
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 10), style.Justify(style.End)).Children(func() {
					label("修改后配置", 12, p.text).Style(style.SingleLine(true))
				})
			})
			editor.DiffView(diff).Key(edit.file).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
		})
		ui.Watch(editable, func(enabled, _ bool) {
			if enabled != diff.Editable {
				diff.Editable = enabled
				diff.Refresh()
			}
		})
		ui.Watch(func() uint64 {
			diff.Comparing()
			return diff.New.Version()
		}, func(version, _ uint64) {
			if version != edit.draftVersion {
				c.Post(func() {
					if s.taskServiceConfigEditCurrent(v, dialog) && edit.diff == diff {
						s.syncTaskServiceConfigDraft(v, dialog)
						s.refreshDesktop()
					}
				})
			}
		})
	})

	ui.DynamicOn(func() taskServiceConfigEditFeedback {
		changed.Get()
		return taskServiceConfigEditFeedback{edit.pendingApprovalAt, edit.readFailure, edit.failure, edit.notice, locked()}
	}, func(feedback taskServiceConfigEditFeedback) {
		if !feedback.pendingAt.IsZero() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Wrap(true)).Children(func() {
				label("此变更的审批提交结果待确认。", 12, p.amber).Style(style.Wrap(true))
				productionButton("config-check-approvals", "查看配置审批", p, false, feedback.locked).OnClick(func() {
					s.openTaskServiceApprovalsAt(v, row, 0, feedback.pendingAt)
					s.refreshDesktop()
				})
			})
		}
		if failed := feedback.readFailure; failed != nil {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Wrap(true)).Children(func() {
				message, retryText := "读取配置文件列表失败。", "重试读取文件列表"
				if failed.source.file != "" {
					message, retryText = "读取 "+failed.source.file+" 失败。", "重试读取配置"
				}
				label(message+failed.message, 12, p.danger).Style(style.Wrap(true))
				productionButton("config-edit-retry-read", retryText, p, false, feedback.locked).OnClick(func() {
					s.retryTaskServiceConfigRead(v, dialog, failed.source)
					s.refreshDesktop()
				})
			})
		}
		failedReload := feedback.readFailure != nil && feedback.readFailure.source.keepDraft
		if feedback.failure != "" && !failedReload {
			label(feedback.failure, 12, p.danger).Style(style.Wrap(true), style.NoShrink(true))
		} else if feedback.notice != "" {
			label(feedback.notice, 12, p.muted).Style(style.Wrap(true), style.NoShrink(true))
		}
	})
	ui.Divider().Style(style.NoShrink(true))
	footer := ui.NewMemo(func() taskServiceConfigEditFooter {
		changed.Get()
		pending := !edit.pendingApprovalAt.IsZero()
		dirty := edit.draftDirty()
		value := taskServiceConfigEditFooter{
			reload: edit.stale && edit.diff != nil && (edit.readFailure == nil || !edit.readFailure.source.keepDraft),
			locked: locked(),
		}
		switch {
		case submitting():
			value.status = "正在提交配置审批…"
		case edit.previewing:
			value.status = "正在校验配置变更…"
		case edit.diff != nil && edit.pendingRead.file != "":
			value.status = "正在读取配置…"
		case edit.diff != nil && edit.listLoading:
			value.status = "正在读取配置文件列表…"
		case !pending && !edit.noChange && dirty:
			value.status = "有未提交的修改"
		}
		value.canSubmit = !value.locked && !pending && !edit.stale && !edit.noChange && edit.sourceToken != "" && dirty
		return value
	})
	ui.DynamicOn(footer.Get, func(value taskServiceConfigEditFooter) {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.NoShrink(true), style.Wrap(true)).Children(func() {
			if value.status != "" {
				label(value.status, 12, p.muted)
			}
			ui.Spacer()
			if value.reload {
				productionButton("config-edit-reload", "重新读取原配置", p, false, value.locked).
					OnClick(func() {
						s.requestTaskServiceConfigSource(v, dialog, edit.file, true)
						s.refreshDesktop()
					})
			}
			productionButton("config-edit-submit", "提交配置审批", p, true, !value.canSubmit).OnClick(func() {
				if !value.canSubmit {
					return
				}
				if edit.previewCurrent(edit.preview, time.Now()) {
					s.submitTaskServiceConfig(v, dialog, edit.preview)
				} else {
					s.requestTaskServiceConfigPreview(v, dialog)
				}
				s.refreshDesktop()
			})
		})
	})
}

type taskServiceConfigEditFeedback struct {
	pendingAt       time.Time
	readFailure     *taskServiceConfigReadFailure
	failure, notice string
	locked          bool
}

type taskServiceConfigEditFooter struct {
	status                    string
	reload, locked, canSubmit bool
}

func (s *app) renderTaskServiceConfigEditWaiting(p palette, v *taskServicesView, dialog *taskServiceDialog, changed ui.Reader[uint64], locked func() bool) {
	edit := &dialog.edit
	ui.Box().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.DynamicOn(func() string {
			changed.Get()
			switch {
			case edit.listLoading:
				return "list"
			case edit.pendingRead.file != "":
				return "file"
			case edit.catalog.SnapshotID != "" && len(edit.files) == 0 && edit.readFailure == nil:
				return "empty"
			default:
				return ""
			}
		}, func(state string) {
			switch state {
			case "list":
				label("正在读取配置文件列表…", 12, p.muted)
			case "file":
				label("正在读取配置…", 12, p.muted)
			case "empty":
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					label("当前 ConfigMap 没有可编辑的配置文件。", 12, p.muted).Style(style.Wrap(true))
					productionButton("config-edit-read-empty", "重新读取文件列表", p, false, false).Disabled(locked).OnClick(func() {
						s.requestTaskServiceConfigFiles(v, dialog)
						s.refreshDesktop()
					})
				})
			}
		})
	})
}

func (s *app) retryTaskServiceConfigRead(v *taskServicesView, dialog *taskServiceDialog, failed taskServiceConfigSourceRead) {
	switch {
	case failed.file == "":
		s.requestTaskServiceConfigFiles(v, dialog)
	case failed.keepDraft:
		s.requestTaskServiceConfigSource(v, dialog, failed.file, true)
	default:
		s.chooseTaskServiceConfigFile(v, dialog, failed.file)
	}
}

func (s *app) chooseTaskServiceConfigFile(v *taskServicesView, dialog *taskServiceDialog, file string) {
	if !s.taskServiceConfigEditCurrent(v, dialog) || s.taskServiceConfigEditBlocked(v, dialog) {
		return
	}
	edit := &dialog.edit
	if edit.busy() || file == edit.file || !slices.Contains(edit.files, file) {
		return
	}
	choose := func() {
		s.requestTaskServiceConfigSource(v, dialog, file, false)
		s.refreshDesktop()
	}
	if edit.draftDirty() {
		s.confirmTaskServiceConfigDiscard(v, dialog, "切换配置文件", "切换后将放弃当前文件的未提交修改。", "放弃并切换", choose)
		return
	}
	choose()
}

func (s *app) requestTaskServiceConfigEditClose(v *taskServicesView, dialog *taskServiceDialog) {
	if !s.taskServiceConfigEditCurrent(v, dialog) {
		return
	}
	closeEdit := func() {
		s.closeTaskServiceDialog(v, dialog)
		s.refreshDesktop()
	}
	if dialog.edit.draftDirty() && !s.taskServiceConfigEditBlocked(v, dialog) {
		s.confirmTaskServiceConfigDiscard(v, dialog, "关闭配置编辑", "关闭后将放弃当前文件的未提交修改。", "放弃并关闭", closeEdit)
		return
	}
	closeEdit()
}

func (s *app) confirmTaskServiceConfigDiscard(v *taskServicesView, dialog *taskServiceDialog, title, message, accept string, apply func()) {
	buttons := []confirmationDialogButton{{label: "继续编辑"}, {label: accept, primary: true}}
	if s.showConfirmationDialog(title, message, "", buttons, 0, 0, func(choice int) {
		if choice == 1 {
			apply()
		}
	}) {
		s.confirmationDialog.Current = func() bool {
			return s.taskServiceConfigEditCurrent(v, dialog)
		}
		s.publishConfirmationDialog()
	}
}

func taskServiceConfigEditorBuffer(file, body string) *editor.Buffer {
	buffer := editor.NewBufferPreservingLineEndings(body)
	buffer.SetLanguage(textEditorBackgroundLanguage(textEditorLanguage(file)))
	return buffer
}

func newTaskServiceConfigDiff(file, body, bom string) *editor.DiffState {
	draft := taskServiceConfigEditorBuffer(file, body)
	draft.SetMaxSourceBytes(production.GenbuConfigMaxBytes - len(bom))
	return &editor.DiffState{
		Old: taskServiceConfigEditorBuffer(file, body), New: draft,
		Layout: editor.DiffSplit, Editable: true, ExpandUnchanged: true,
		Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, SyncHorizontal: true,
		Font: editor.Font{Family: "monospace", Size: textEditorFontSize}, LineHeight: textEditorLineHeight,
	}
}

func splitTaskServiceConfigBOM(source string) (body, bom string) {
	const utf8BOM = "\ufeff"
	if body, ok := strings.CutPrefix(source, utf8BOM); ok {
		return body, utf8BOM
	}
	return source, ""
}
