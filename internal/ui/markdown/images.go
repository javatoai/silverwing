package markdownui

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

type imageEdit struct {
	open, importing          bool
	info                     md.ImageInfo
	documentID, documentPath string
	target, alt, errorText   string
	position                 ui.Rect
	focus                    bool
	cancel                   context.CancelFunc
	view                     *ui.Signal[imageEditView]
}

type imageEditView struct {
	target, errorText string
	importing         bool
}

func (e *imageEdit) publish() {
	if e.view != nil {
		e.view.Set(imageEditView{e.target, e.errorText, e.importing})
	}
}

func pendingImageInput(edit *imageEdit) bool {
	return edit != nil && (edit.importing || edit.errorText != "" || edit.target != edit.info.Destination || edit.alt != edit.info.Alt)
}

func (s *EditorState) editImage(info md.ImageInfo, position ui.Rect) {
	if _, err := s.CaptureInput(); err != nil {
		s.report(err)
		return
	}
	if s.readOnly() || s.Mode() != Live {
		return
	}
	s.image = &imageEdit{open: true, focus: true, info: info, documentID: s.document.ID, documentPath: s.document.Path, target: info.Destination, alt: info.Alt, position: position}
	s.publish()
}

func (s *EditorState) imageMenu(menu *ui.Menu) {
	if s.readOnly() || s.Mode() != Live {
		return
	}
	info, ok := s.native.SelectedImage()
	if !ok {
		return
	}
	menu.Separator()
	menu.Item("编辑图片链接").OnClick(func() { s.editImage(info, ui.Rect{}) })
	menu.Item("查看原图").OnClick(func() { s.openImage(info) })
	menu.Item("删除图片").OnClick(func() {
		s.report(s.native.DeleteImage(info))
		s.notify()
	})
}

func (s *EditorState) openImage(info md.ImageInfo) {
	if native := s.options.Native; native != nil && native.OnImageOpen != nil {
		native.OnImageOpen(info)
		return
	}
	if target, err := ResolveLink(s.document.Path, info.Destination); err == nil && s.options.OnNavigate != nil {
		s.options.OnNavigate(target)
	}
}

func (s *EditorState) imageActions(info md.ImageInfo, anchor ui.Element) {
	ui.Show(func() bool {
		return s.presentation.image.Get() == nil && !s.closed && !s.readOnly() && s.presentation.mode.Get() == Live
	}, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 4}, func(panel ui.Element) {
			ui.Row().Key(fmt.Sprintf("image-actions-%d", info.Start)).Style(
				style.Gap(4), style.Padding(4), style.Radius(6), style.Background(style.Palette.Background),
				style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			).KeepFocus().Children(func() {
				s.native.ImageMoveHandle(info)
				ui.Button("编辑").OnClick(func() { s.editImage(info, anchor.Bounds()) })
				ui.Button("查看原图").OnClick(func() { s.openImage(info) })
				ui.PopoverMenuButton("更多", func(menu *ui.Menu) {
					menu.Item("在前面插入段落").OnClick(func() { s.native.ImageParagraph(info, false) })
					menu.Item("在后面插入段落").OnClick(func() { s.native.ImageParagraph(info, true) })
					menu.Item("上移图片 · Alt+↑").OnClick(func() {
						s.report(s.native.MoveImage(info, -1))
						s.notify()
					})
					menu.Item("下移图片 · Alt+↓").OnClick(func() {
						s.report(s.native.MoveImage(info, 1))
						s.notify()
					})
					menu.Separator()
					menu.Item("删除图片").OnClick(func() {
						s.report(s.native.DeleteImage(info))
						s.native.Focus()
						s.notify()
					})
				})
			})
		})
	})
}

func (s *EditorState) imageDialogCurrent(edit *imageEdit) bool {
	return edit != nil && s.image == edit && !s.closed && !s.readOnly() && s.Mode() == Live && s.document.ID == edit.documentID && s.document.Path == edit.documentPath && s.Snapshot().Version == edit.info.Version && !s.native.Composing()
}

func (s *EditorState) cancelImageEdit() {
	if s.image != nil && s.image.cancel != nil {
		s.image.cancel()
	}
	s.image = nil
	s.publish()
	s.native.Focus()
}

func (s *EditorState) applyImageEdit(edit *imageEdit) {
	defer edit.publish()
	if !s.imageDialogCurrent(edit) {
		edit.errorText = ErrStale.Error()
		return
	}
	target := strings.TrimSpace(edit.target)
	if target == "" {
		edit.errorText = "请输入图片地址"
		return
	}
	if target == edit.info.Destination && edit.alt == edit.info.Alt {
		s.cancelImageEdit()
		return
	}
	resolved, err := ResolveLink(s.document.Path, target)
	if err != nil {
		edit.errorText = err.Error()
		return
	}
	if target != edit.info.Destination && resolved.Path != "" && (filepath.IsAbs(target) || strings.HasPrefix(strings.ToLower(target), "file:") || len(target) > 2 && target[1] == ':') {
		if s.options.OnImportResources == nil {
			edit.errorText = "当前文档不支持导入本地图片"
			return
		}
		s.importReplacementFiles(edit, []string{resolved.Path}, true)
		return
	}
	if resolved.URL != "" {
		parsed, _ := url.Parse(resolved.URL)
		if parsed.Hostname() == "" {
			edit.errorText = "图片网址缺少主机地址"
			return
		}
		if parsed.User != nil {
			edit.errorText = "图片网址不能包含账号或密码"
			return
		}
		if !strings.HasPrefix(strings.ToLower(resolved.URL), "http://") && !strings.HasPrefix(strings.ToLower(resolved.URL), "https://") {
			edit.errorText = "图片地址仅支持 HTTP(S) 或授权的本地图片"
			return
		}
	}
	if s.options.Native != nil && s.options.Native.ValidateImage != nil {
		if err := s.options.Native.ValidateImage(target); err != nil {
			edit.errorText = err.Error()
			return
		}
	}
	if err := s.native.ReplaceImage(edit.info, target, edit.alt); err != nil {
		edit.errorText = err.Error()
		return
	}
	s.cancelImageEdit()
	s.notify()
}

func (s *EditorState) importReplacement(edit *imageEdit) { s.importReplacementFiles(edit, nil, false) }

func (s *EditorState) importReplacementFiles(edit *imageEdit, files []string, save bool) {
	defer edit.publish()
	if !s.imageDialogCurrent(edit) || s.options.OnImportResources == nil {
		edit.errorText = ErrStale.Error()
		return
	}
	edit.importing = true
	edit.errorText = ""
	request := ImportRequest{DocumentID: s.document.ID, DocumentPath: s.document.Path, Version: edit.info.Version, Anchor: edit.info.Start, Caret: edit.info.End, Text: edit.alt, Pick: len(files) == 0, Files: files}
	ctx, cancel := context.WithCancel(s.reader.Context())
	edit.cancel = cancel
	s.options.OnImportResources(ctx, request, func(result ImportResult, err error) {
		defer edit.publish()
		cancel()
		edit.importing = false
		if !s.imageDialogCurrent(edit) {
			edit.errorText = ErrStale.Error()
			return
		}
		if err != nil {
			edit.errorText = err.Error()
			return
		}
		if len(result.Resources) == 0 {
			return
		}
		if len(result.Resources) != 1 || !result.Resources[0].Image {
			edit.errorText = "请选择一张图片"
			return
		}
		edit.target = result.Resources[0].Target
		if save {
			s.applyImageEdit(edit)
		}
	})
}

func (s *EditorState) imagePopover(surface ui.Element) {
	edit := s.image
	open := ui.NewSignal(true)
	target, alt := ui.NewSignal(edit.target), ui.NewSignal(edit.alt)
	edit.view = ui.NewSignal(imageEditView{edit.target, edit.errorText, edit.importing})
	ui.Watch(edit.view.Get, func(value, _ imageEditView) {
		target.Set(value.target)
	})
	docPopover(surface, edit.position, edit.position.W > 0, open, "image-edit-anchor", func() {
		ui.Column().Key("image-editor").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("编辑图片").Style(style.FontWeight(600))
			importing := func() bool { return edit.view.Get().importing }
			address := ui.TextInput(target).Placeholder("图片网址或相对路径").Key("image-address").Label("图片地址").
				Style(style.Width(style.Fill), style.Height(34)).Disabled(importing).
				OnChange(func() { edit.target = target.Peek() })
			address.AutoFocus()
			ui.TextInput(alt).Placeholder("替代文字（可选）").Key("image-alt").Label("替代文字").
				Style(style.Width(style.Fill), style.Height(34)).Disabled(importing).
				OnChange(func() { edit.alt = alt.Peek() })
			if s.options.OnImportResources != nil {
				ui.Button("选择本地图片").Disabled(importing).OnClick(func() { s.importReplacement(edit) })
			}
			ui.Show(importing, func() { ui.Text("正在导入…").Style(style.FontSize(12)) })
			ui.Show(func() bool { return edit.view.Get().errorText != "" }, func() {
				ui.Text(func() string { return edit.view.Get().errorText }).Style(style.TextColor(style.Palette.Danger), style.FontSize(12))
			})
			ui.Row().Style(style.Gap(6)).Children(func() {
				ui.Spacer()
				cancel := ui.Button("取消").OnClick(s.cancelImageEdit).OnShortcut(0, ui.KeyEscape, s.cancelImageEdit)
				ui.Watch(importing, func(active, _ bool) {
					if active {
						cancel.Focus()
					}
				})
				ui.Button("保存").Disabled(importing).OnClick(func() { s.applyImageEdit(edit) })
			})
		}).OnShortcut(0, ui.KeyEscape, s.cancelImageEdit)
	})
	ui.Watch(open.Get, func(value, _ bool) {
		edit.open = value
		if !value {
			if pendingImageInput(edit) {
				open.Set(true)
			} else {
				s.cancelImageEdit()
			}
		}
	})
}
