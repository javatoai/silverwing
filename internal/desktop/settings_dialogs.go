package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var configBackupZIPFilters = []mygo.FileFilter{{Name: "配置备份 ZIP", Extensions: []string{"zip"}}}

func configBackupStartDirectory(home string) string {
	directory := filepath.Join(home, "backups")
	if info, err := os.Stat(directory); err == nil && info.IsDir() {
		return directory
	}
	return home
}

func (s *app) backupConfig() {
	home := s.snapshot.Home
	filename := time.Now().Format("silverwing-config-20060102-150405.zip")
	s.chooseSavePath("保存配置备份", filepath.Join(configBackupStartDirectory(home), filename), configBackupZIPFilters, func(path string) {
		if s.snapshot.Home == home && s.settingsConfigRecoveryVisible() {
			s.act("config.export", "", "", "", path, "", nil)
		}
	})
}

func (s *app) restoreConfig() {
	home := s.snapshot.Home
	s.pickNativePath("选择要恢复的配置备份", configBackupStartDirectory(home), false, configBackupZIPFilters, func(path string) {
		if s.snapshot.Home == home && s.settingsConfigRecoveryVisible() {
			s.act("config.import-preview", "", "", "", path, "", nil)
		}
	})
}

func (s *app) pickNativePath(title, start string, directory bool, filters []mygo.FileFilter, selected func(string)) {
	if s.settingsUnit.state.settingsPickerBusy || s.win == nil {
		return
	}
	s.settingsUnit.state.settingsPickerBusy = true
	win := s.win
	s.refreshDesktop()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, DefaultPath: start, Directory: directory, Filters: filters})
		s.postDesktop(win, func() {
			s.settingsUnit.state.settingsPickerBusy = false
			if err != nil {
				s.lastError = err.Error()
				return
			}
			if len(paths) > 0 && selected != nil {
				selected(paths[0])
			}
		})
	}()
}

func (s *app) chooseSavePath(title, start string, filters []mygo.FileFilter, selected func(string)) {
	if s.settingsUnit.state.settingsPickerBusy || s.win == nil {
		return
	}
	s.settingsUnit.state.settingsPickerBusy = true
	win := s.win
	s.refreshDesktop()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: start, Filters: filters})
		s.postDesktop(win, func() {
			s.settingsUnit.state.settingsPickerBusy = false
			if err != nil {
				s.lastError = err.Error()
				return
			}
			if path != "" && selected != nil {
				selected(path)
			}
		})
	}()
}

func (s *app) confirmNative(title, message, detail string, confirmed func()) {
	s.showConfirmationDialog(title, message, detail, []confirmationDialogButton{
		{label: "继续", primary: true},
		{label: "取消"},
	}, 1, 1, func(button int) {
		if button == 0 && confirmed != nil {
			confirmed()
		}
	})
}

func (s *app) settingsImportDialog(p palette) {
	c := ui.Current()
	state := s.settingsUnit.state.settingsConfigRecovery
	if state == nil || state.preview == nil || !state.previewOpen {
		return
	}
	open := ui.NewSignal(state.previewOpen)
	ui.Watch(open.Get, func(visible, _ bool) {
		if !visible && state.previewOpen {
			state.previewOpen = false
			s.refreshDesktop()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		size := c.Size()
		panel.Key("settings-import-preview").Style(
			style.Width(func() style.Length { return style.Length(min(720, max(1, size.Get().Width-80))) }),
			style.Height(func() style.Length { return style.Length(min(640, max(1, size.Get().Height-32))) }),
			style.Padding(20), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16))
		panel.Children(func() {
			label("配置恢复预览", 17, p.text).Style(style.FontWeight(600), style.NoShrink(true))
			label(state.preview.Path, 10, p.muted).Style(style.SingleLine(true), style.NoShrink(true))
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(12), style.Background(p.soft), style.Radius(8)).Children(func() {
				label(state.previewText, 11, p.text).Style(style.LineHeight(1.45), style.Wrap(true)).Selectable()
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
				actionButton("settings-import-cancel", "close", "取消", p, false).OnClick(func() { open.Set(false) })
				actionButton("settings-import-apply", "arrow", "确认恢复", p, true).OnClick(func() {
					s.confirmSettingsConfigImport()
				})
			})
		})
	})

}

func (s *app) settingsSkillPreviewDialog(p palette) {
	c := ui.Current()
	if !s.settingsUnit.state.settingsSkillPreviewOpen {
		return
	}
	previewReader := func() *markdownEditorState {
		s.observeSettingsView()
		if state := s.settingsUnit.state.settingsExtensionRequests; state != nil {
			return state.previewMarkdown
		}
		return nil
	}
	open := ui.NewSignal(s.settingsUnit.state.settingsSkillPreviewOpen)
	ui.Watch(open.Get, func(visible, _ bool) {
		if !visible && s.settingsUnit.state.settingsSkillPreviewOpen {
			s.settingsUnit.state.settingsSkillPreviewOpen = false
			s.refreshDesktop()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		size := c.Size()
		panel.Key("settings-skill-preview").Style(
			style.Width(func() style.Length { return style.Length(min(900, max(1, size.Get().Width-80))) }),
			style.Height(func() style.Length { return style.Length(min(760, max(1, size.Get().Height-32))) }),
			style.Padding(20), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16))
		panel.Children(func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Text(func() string {
					s.observeSettingsView()
					return firstNonEmpty(s.settingsUnit.state.settingsSkillPreviewName, "Skill 预览")
				}).Style(style.FontSize(16), style.TextColor(p.text), style.FontWeight(600), style.Grow(1))
				ui.DynamicOn(previewReader, func(markdownPreview *markdownEditorState) {
					state := s.settingsUnit.state.settingsExtensionRequests
					if markdownPreview != nil {
						s.renderReadonlyMarkdownReaderActions(p, markdownPreview, func(menu *overflowMenuBuilder) {
							menu.Item("copy-preview", "复制预览内容").Icon("copy").OnChoose(func() {
								s.copyTextToClipboard(c, s.settingsUnit.state.settingsSkillPreviewText, "预览内容已复制")
							})
							if copyAction, ok := s.settingsExtensionPreviewFileAction(); ok {
								menu.Item("copy-preview-path", "复制文件路径").Icon("file").OnChoose(func() {
									s.copyTextToClipboard(c, state.previewPath, "文件路径已复制")
								})
								menu.Item("copy-preview-file", "复制文件引用").Icon("copy").OnChoose(func() {
									s.dispatch(copyAction)
								})
							}
						})
					} else {
						iconButton("settings-skill-preview-copy", "copy", "复制预览内容", p).OnClick(func() {
							s.copyTextToClipboard(c, s.settingsUnit.state.settingsSkillPreviewText, "预览内容已复制")
						})
						if copyAction, ok := s.settingsExtensionPreviewFileAction(); ok {
							iconButton("settings-skill-preview-copy-path", "file", "复制文件路径", p).OnClick(func() {
								s.copyTextToClipboard(c, state.previewPath, "文件路径已复制")
							})
							iconButton("settings-skill-preview-copy-file", "copy", "复制文件引用", p).OnClick(func() {
								s.dispatch(copyAction)
							})
						}
					}
				})
				actionButton("settings-skill-preview-close", "close", "关闭", p, false).OnClick(func() { open.Set(false) })
			})
			ui.Column().Style(style.Grow(1), style.MinHeight(260), style.Padding(14), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
				type previewState struct {
					editor    *markdownEditorState
					loading   bool
					err, text string
				}
				ui.DynamicOn(func() previewState {
					v := previewState{editor: previewReader(), text: s.settingsUnit.state.settingsSkillPreviewText}
					if state := s.settingsUnit.state.settingsExtensionRequests; state != nil {
						v.loading, v.err = state.previewLoading, state.previewError
					}
					return v
				}, func(view previewState) {
					switch {
					case view.loading:
						label("正在读取预览…", 12, p.muted)
					case view.err != "":
						label("预览读取失败："+view.err, 12, p.danger).Style(style.Wrap(true)).Selectable()
						if retry, ok := s.settingsExtensionPreviewRetryAction(); ok {
							actionButton("settings-skill-preview-retry", "refresh", "重新读取", p, false).OnClick(func() { s.dispatch(retry) })
						}
					case view.editor != nil:
						s.renderReadonlyMarkdownReaderContent(p, view.editor)
					case view.text == "":
						label("没有可显示的预览内容。", 12, p.muted)
					default:
						ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
							label(view.text, 12, p.text).Style(style.LineHeight(1.55)).Selectable()
						})
					}
				})
			})
		})
	})

}

func settingsOutputPanel(p palette, value string) {
	ui.ScrollView().Style(style.Width(style.Fill), style.Height(110), style.Padding(11), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
		label(value, 10, p.text).Style(style.Font("Consolas"), style.LineHeight(1.45)).Selectable()
	})
}

func (s *app) settingsActionForm(form actionForm, payload map[string]any) bool {
	switch form.kind {
	case "settings.meegle-project.add":
		s.lastError = "请从 Meegle 项目目录中选择项目空间后添加。"
		return true
	case "skills.sources/save":
		name, repository := strings.TrimSpace(payloadString(payload, "name")), strings.TrimSpace(payloadString(payload, "repositoryUrl"))
		if name == "" || repository == "" {
			s.lastError = "Skill 来源名称和 Git 仓库地址不能为空。"
			return true
		}
		ref := strings.TrimSpace(payloadString(payload, "ref"))
		root := strings.TrimSpace(payloadString(payload, "skillRoot"))
		var refValue, rootValue any
		if ref != "" {
			refValue = ref
		}
		if root != "" {
			rootValue = root
		}
		source := map[string]any{"id": newSettingsSourceID(), "name": name, "repositoryUrl": repository, "ref": refValue, "skillRoot": rootValue}
		s.dialogOpen = false
		s.confirmNative("添加 Skill 来源", "将克隆此 Git 仓库并读取其中的 SKILL.md。", repository, func() {
			s.act("skills.sources/save", "", "", "", "", "", map[string]any{"source": source, "confirmed": true})
		})
		return true
	}
	return false
}
