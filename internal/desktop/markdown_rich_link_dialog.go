package desktop

import (
	"silverwing-go/internal/editor"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type markdownRichLinkDialogState struct {
	open      bool
	partID    uint64
	rich      *markdownRichFieldState
	version   uint64
	selection ui.TextInputSelection
	url       string
}

func (s *app) openMarkdownRichLink(state *markdownEditorState, rich *markdownRichFieldState) {
	if !s.markdownRichFieldCurrent(state, rich) || state.doc.Composing() {
		return
	}
	selection := rich.input.getSelection()
	if selection.Range.Start == selection.Range.End {
		s.lastError = "先选择要设置链接的文字。"
		return
	}
	state.richLink = &markdownRichLinkDialogState{open: true, partID: rich.partID, rich: rich, version: state.doc.Snapshot().Version, selection: selection, url: rich.model.SelectedLink(selection.Range.Start, selection.Range.End)}
	s.refreshDesktop()
}

func (s *app) renderMarkdownRichLinkDialog(p palette) {
	state := s.activeMarkdownEditorForDialog()
	if state == nil || state.richLink == nil || !state.richLink.open {
		return
	}
	dialog := state.richLink
	open, url := ui.NewSignal(true), ui.NewSignal(dialog.url)
	size := ui.Current().Size()
	save := func() {
		dialog.url = url.Peek()
		s.applyMarkdownRichLink(state)
		open.Set(dialog.open)
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .32)))
		panel.Key(markdownEditorControlKey(state, "markdown-rich-link-dialog")).Style(
			style.Width(func() style.Length { return style.Px(max(1, min(520, size.Get().Width-60))) }),
			style.Padding(22), style.Gap(14), style.Background(p.surface), style.Radius(12),
		)
		label("编辑链接", 18, p.text).Style(style.FontWeight(600))
		input := ui.TextInput(url).Placeholder("输入链接地址；留空可移除链接").OnSubmit(save)
		input.Element.Key(markdownEditorControlKey(state, "markdown-rich-link-url")).
			Style(style.Width(style.Fill), style.Height(40)).AutoFocus()
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			action(markdownEditorControlKey(state, "markdown-rich-link-cancel"), "close", "取消", p, false).OnClick(func() { open.Set(false) })
			action(markdownEditorControlKey(state, "markdown-rich-link-apply"), "check", "保存链接", p, true).OnClick(save)
		})
	})
	ui.Watch(open.Get, func(show, _ bool) {
		if !show {
			dialog.open = false
			s.refreshDesktop()
		}
	})
}

func (s *app) applyMarkdownRichLink(state *markdownEditorState) {
	dialog := state.richLink
	if dialog == nil {
		return
	}
	rich := dialog.rich
	if rich == nil {
		rich = state.richFields[dialog.partID]
	}
	if rich == nil || !s.markdownRichFieldCurrent(state, rich) || state.doc.Snapshot().Version != dialog.version {
		s.lastError = "文档已变化，请重新选择链接文字。"
		dialog.open = false
		return
	}
	rich.input.setSelection(dialog.selection)
	s.formatMarkdownRichSelection(state, rich, editor.FormatLink, 0, dialog.url)
	dialog.open = false
}
