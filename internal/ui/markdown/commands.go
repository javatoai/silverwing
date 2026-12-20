package markdownui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"strings"
)

type EditorCommand = md.EditorCommand
type CommandKind = md.CommandKind
type CommandStatus = md.CommandStatus

const (
	Bold        = md.CommandBold
	Italic      = md.CommandItalic
	Strike      = md.CommandStrike
	InlineCode  = md.CommandInlineCode
	Paragraph   = md.CommandParagraph
	Heading     = md.CommandHeading
	Quote       = md.CommandQuote
	BulletList  = md.CommandBulletList
	OrderedList = md.CommandOrderedList
	TaskList    = md.CommandTaskList
	InsertCode  = md.CommandInsertCode
	InsertTable = md.CommandInsertTable
	InsertLink  = md.CommandInsertLink
	InsertImage = md.CommandInsertImage
	DeleteBlock = md.CommandDeleteBlock
)

func (s *EditorState) CommandState(command EditorCommand) CommandStatus {
	if s == nil || s.closed || s.options.ReadOnly || s.Mode() != Live {
		return CommandStatus{}
	}
	return s.native.QueryCommand(command)
}
func (s *EditorState) Execute(command EditorCommand) error {
	if s.closed {
		return ErrClosed
	}
	if s.native.Composing() {
		return ErrComposing
	}
	if !s.CommandState(command).Enabled {
		return mdCommandUnavailable
	}
	s.native.MarkUserInteraction()
	if (command.Kind == InsertLink || command.Kind == InsertImage) && command.Target == "" {
		s.openInsert(command.Kind)
		return nil
	}
	if command.Kind == InsertLink || command.Kind == InsertImage {
		target, err := ResolveLink(s.document.Path, command.Target)
		if err != nil {
			return err
		}
		if command.Kind == InsertImage && target.Path != "" && s.options.OnImportResources != nil {
			s.importResources(ImportRequest{Files: []string{target.Path}, Text: command.Text})
			return nil
		}
	}
	if err := s.native.Execute(command); err != nil {
		return err
	}
	s.native.Focus()
	s.notify()
	return nil
}

func (s *EditorState) commandMenu(menu *ui.Menu) {
	if s.options.ReadOnly || s.Mode() != Live {
		return
	}
	menu.Separator()
	for _, item := range []struct {
		label   string
		command EditorCommand
	}{
		{"加粗 · Ctrl+B", EditorCommand{Kind: Bold}}, {"斜体 · Ctrl+I", EditorCommand{Kind: Italic}},
		{"删除线 · Ctrl+Shift+X", EditorCommand{Kind: Strike}}, {"行内代码 · Ctrl+`", EditorCommand{Kind: InlineCode}},
		{"正文", EditorCommand{Kind: Paragraph}}, {"引用", EditorCommand{Kind: Quote}},
		{"无序列表", EditorCommand{Kind: BulletList}}, {"有序列表", EditorCommand{Kind: OrderedList}}, {"待办列表", EditorCommand{Kind: TaskList}},
		{"插入代码块", EditorCommand{Kind: InsertCode}}, {"插入表格", EditorCommand{Kind: InsertTable}},
		{"插入链接 · Ctrl+K", EditorCommand{Kind: InsertLink}}, {"插入图片", EditorCommand{Kind: InsertImage}},
		{"删除当前块", EditorCommand{Kind: DeleteBlock}},
	} {
		state := s.CommandState(item.command)
		menu.Item(item.label).Disabled(!state.Enabled).OnClick(func() { s.report(s.Execute(item.command)) })
	}
	for level := 1; level <= 6; level++ {
		command := EditorCommand{Kind: Heading, Level: level}
		menu.Item(strings.Repeat("#", level) + " 标题").Disabled(!s.CommandState(command).Enabled).OnClick(func() { s.report(s.Execute(command)) })
	}
}

func (s *EditorState) floatingToolbar() {
	size := ui.Current().Size()
	type selection struct {
		rect ui.Rect
		show bool
	}
	location := ui.NewMemo(func() selection {
		s.native.Revision().Get()
		mode := s.presentation.mode.Get()
		insert, image := s.presentation.insert.Get(), s.presentation.image.Get()
		rect, visible := s.native.SelectionBounds()
		if !visible || s.closed || s.readOnly() || mode != Live || insert != nil || image != nil {
			return selection{}
		}
		if _, selected := s.native.SelectedImage(); selected {
			return selection{}
		}
		return selection{rect, true}
	})
	ui.Show(func() bool { return location.Get().show }, func() {
		ui.Overlay(func() {
			ui.Row().Key("markdown-selection-toolbar").Style(
				style.Position(style.Absolute),
				style.Left(func() style.Length { return style.Px(max(6, min(location.Get().rect.X, size.Get().Width-290))) }),
				style.Top(func() style.Length {
					r := location.Get().rect
					if y := r.Y - 38; y >= 6 {
						return style.Px(y)
					}
					return style.Px(min(size.Get().Height-40, r.Y+r.H+6))
				}),
				style.Padding(4), style.Gap(2), style.Radius(8), style.Background(style.Palette.Surface),
				style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			).KeepFocus().Children(func() {
				for _, item := range []struct {
					label, tip string
					kind       CommandKind
				}{{"B", "加粗 · Ctrl+B", Bold}, {"I", "斜体 · Ctrl+I", Italic},
					{"S", "删除线 · Ctrl+Shift+X", Strike}, {"代码", "行内代码 · Ctrl+`", InlineCode},
					{"链接", "插入链接 · Ctrl+K", InsertLink}} {
					command := EditorCommand{Kind: item.kind}
					status := ui.NewMemo(func() CommandStatus {
						s.native.Revision().Get()
						return s.CommandState(command)
					})
					ui.Button(item.label).Label(item.tip).Tooltip(item.tip).KeepFocus().Style(
						style.Height(28), style.MinWidth(30), style.FontSize(13),
						style.When(func() bool { return status.Get().Active }, style.Background(style.Palette.Accent), style.TextColor(style.Palette.AccentText)),
					).Disabled(func() bool { return !status.Get().Enabled }).OnClick(func() {
						s.report(s.Execute(command))
					})
				}
			})
		})
	})
}
