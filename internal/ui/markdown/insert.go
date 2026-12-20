package markdownui

import (
	"errors"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"strings"
)

var mdCommandUnavailable = errors.New("当前选区不能执行此编辑操作")

type insertDialog struct {
	open                    bool
	kind                    CommandKind
	version                 uint64
	text, target, errorText string
	originalText            string
	position                ui.Rect
	positioned, needsFocus  bool
	point                   md.InsertionPoint
}

func (s *EditorState) openInsert(kind CommandKind) {
	if _, err := s.CaptureInput(); err != nil {
		s.report(err)
		return
	}
	a, z := s.native.Selection()
	source := s.native.Buffer().String()
	position, positioned := s.native.SelectionBounds()
	fragment := parser.Parse(source[min(a, z):max(a, z)])
	var parts []string
	for b := 1; b < fragment.Len(); b++ {
		if text := parser.PlainText(fragment.Inlines(b)); text != "" {
			parts = append(parts, text)
		}
	}
	text := strings.Join(parts, " ")
	s.insert = &insertDialog{open: true, kind: kind, version: s.Snapshot().Version, text: text, originalText: text, position: position, positioned: positioned, needsFocus: true, point: s.native.CaptureInsertionPoint()}
	s.publish()
}

func (s *EditorState) insertPopover(surface ui.Element) {
	dialog := s.insert
	open := ui.NewSignal(true)
	textInput, address := ui.NewSignal(dialog.text), ui.NewSignal(dialog.target)
	errText := ui.NewSignal(dialog.errorText)
	closeDialog := func() {
		dialog.open = false
		s.insert = nil
		s.publish()
		s.native.Focus()
	}
	restore := func() bool {
		if s.closed || s.options.ReadOnly || s.Snapshot().Version != dialog.version {
			dialog.errorText = ErrStale.Error()
		} else if err := s.native.RestoreInsertionPoint(dialog.point); err != nil {
			dialog.errorText = err.Error()
		} else {
			return true
		}
		errText.Set(dialog.errorText)
		return false
	}
	docPopover(surface, dialog.position, dialog.positioned, open, "markdown-insert-anchor", func() {
		title := "插入链接"
		if dialog.kind == InsertImage {
			title = "插入图片"
		}
		ui.Column().Key("markdown-insert").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text(title).Style(style.FontWeight(600))
			label := ui.TextInput(textInput).Placeholder("显示文字或图片说明").Key("insert-text").Label("显示文字").
				Style(style.Width(style.Fill), style.Height(34)).OnChange(func() { dialog.text = textInput.Peek() })
			target := ui.TextInput(address).Placeholder("网址或本地路径").Key("insert-target").Label("链接地址").
				Style(style.Width(style.Fill), style.Height(34)).OnChange(func() { dialog.target = address.Peek() })
			if dialog.text == "" {
				label.AutoFocus()
			} else {
				target.AutoFocus()
			}
			if dialog.kind == InsertImage && s.options.OnImportResources != nil {
				ui.Button("选择本地图片").OnClick(func() {
					if restore() {
						closeDialog()
						s.importResources(ImportRequest{Pick: true, Text: dialog.text})
					}
				})
			}
			ui.Show(func() bool { return errText.Get() != "" }, func() {
				ui.Text(errText).Style(style.TextColor(style.Palette.Danger), style.FontSize(12))
			})
			ui.Row().Style(style.Gap(6)).Children(func() {
				ui.Spacer()
				ui.Button("取消").OnClick(closeDialog)
				ui.Button("插入").OnClick(func() {
					if !restore() {
						return
					}
					text := dialog.text
					if dialog.kind == InsertLink && text == dialog.originalText {
						text = "" // Let the SDK preserve the original selected source.
					}
					if err := s.Execute(EditorCommand{Kind: dialog.kind, Text: text, Target: dialog.target}); err != nil {
						dialog.errorText = err.Error()
						errText.Set(dialog.errorText)
						return
					}
					closeDialog()
				})
			})
		})
	})
	ui.Watch(open.Get, func(value, _ bool) {
		dialog.open = value
		if !value {
			if pendingInsertInput(dialog) {
				open.Set(true)
			} else {
				closeDialog()
			}
		}
	})
}

// docPopover attaches the native panel to a selection or an image's painted
// position; the editor element supplies a stable fallback for caret commands.
func docPopover(surface ui.Element, position ui.Rect, positioned bool, open *ui.Signal[bool], key string, content func()) {
	context := ui.Current()
	size := context.Size()
	if !positioned {
		bounds := surface.Bounds()
		position = ui.Rect{X: bounds.X + 12, Y: bounds.Y + 12, W: 1, H: 1}
	}
	ui.Overlay(func() {
		width := func() float32 { return min(350, max(1, size.Get().Width-12)) }
		point := ui.Box().Key(key).Style(
			style.Position(style.Absolute),
			style.Left(func() style.Length { return style.Px(max(6, min(position.X, size.Get().Width-width()-6))) }),
			style.Top(func() style.Length { return style.Px(max(6, min(position.Y, size.Get().Height-30))) }),
			style.Width(1), style.Height(max(1, position.H)),
		)
		ui.PopoverBase(point, open, func(panel ui.Element) {
			panel.Style(style.Width(func() style.Length { return style.Px(width()) }), style.Padding(12), style.Radius(8),
				style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border),
				style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, .18)}))
			content()
		}, ui.Placement{Side: ui.SideBottom, Offset: 6})
	})
}
