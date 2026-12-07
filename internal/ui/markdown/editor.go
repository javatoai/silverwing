package markdownui

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type linkEdit struct {
	open                                bool
	position                            ui.Rect
	version                             uint64
	start, end                          int
	label, url, originalLabel, rawLabel string
	originalURL                         string
	errorText                           string
}

// MarkdownEditor uses one native Buffer for live editing and source editing.
// Preview reads that same version through the shared reader.
func MarkdownEditor(s *EditorState, options EditorOptions) ui.Element {
	if s == nil || s.closed {
		return ui.Text("Markdown 编辑暂不可用。")
	}
	s.options = options
	s.reader.propertiesInteraction = s.native.MarkUserInteraction
	s.reader.onModeChanged = func(mode Mode) { s.report(s.SetMode(mode)) }
	s.reader.SetDocument(Document{ID: s.document.ID, Path: s.document.Path, Source: s.native.Buffer().OriginalText()})
	if s.Mode() == Preview {
		s.reader.SetMode(Preview)
	} else {
		s.reader.SetMode(Source)
	}
	if s.reader.presentation == nil {
		r := s.reader
		r.presentation = ui.NewSignal(readerPresentation{r.document, r.mode, r.zoom, r.closed, r.errorText, 0})
	}
	if s.presentation == nil {
		s.presentation = &editorPresentation{
			closed: ui.NewSignal(s.closed), mode: ui.NewSignal(s.Mode()), link: ui.NewSignal(s.link),
			insert: ui.NewSignal(s.insert), image: ui.NewSignal(s.image),
		}
	}
	find := s.reader.find.view()
	context := ui.Current()
	root := ui.Column().Key("markdown-editor-"+s.document.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
	if options.OnScroll != nil {
		root.OnScroll(options.OnScroll)
	}
	ui.Watch(root.Size().Get, func(size, _ ui.Size) {
		if size.Width > 0 {
			s.reader.properties.setViewportWidth(size.Width)
		}
	})
	if options.OnImportResources != nil {
		root.OnFileDrop(func(files []string) {
			if !s.options.ReadOnly && s.Mode() == Live && len(files) > 0 {
				s.importResources(ImportRequest{Files: files})
			}
		})
	}
	root.OnShortcut(ui.Cmd, ui.KeyH, func() {
		if !s.options.ReadOnly && s.Mode() != Preview {
			s.native.MarkUserInteraction()
			s.reader.find.Open, s.reader.find.ReplaceOpen = true, true
			s.reader.find.Refresh()
		}
	})
	root.OnShortcut(ui.Cmd, ui.KeyK, func() { s.report(s.Execute(EditorCommand{Kind: InsertLink})) })
	root.OnShortcut(ui.Cmd, ui.KeyBackquote, func() { s.report(s.Execute(EditorCommand{Kind: InlineCode})) })
	if !options.ContentOnly {
		root.Style(style.AlignSelf(style.Stretch))
	}
	save := func() {
		if s.closed || s.options.ReadOnly {
			return
		}
		if snapshot, err := s.CaptureInput(); err != nil {
			s.report(err)
		} else if s.options.OnSave != nil {
			s.options.OnSave(snapshot)
		}
	}
	root.OnShortcut(ui.Cmd, ui.KeyS, save)
	if options.Native == nil || options.Native.ContextMenu == nil {
		root.OnShortcut(ui.Cmd, ui.KeyF, func() { s.native.MarkUserInteraction(); s.reader.openFind() })
		root.OnShortcut(0, ui.KeyF3, func() { s.reader.moveFind(1) })
		root.OnShortcut(ui.Shift, ui.KeyF3, func() { s.reader.moveFind(-1) })
	}

	root.Children(func() {
		ui.Show(func() bool { return !s.presentation.closed.Get() }, func() {
			ui.Show(func() bool { return s.presentation.mode.Get() == Preview }, func() {
				readerOptions := options.ReaderOptions
				baseMenu := readerOptions.ContextMenu
				readerOptions.ContextMenu = func(c *ui.Context, menu *ui.Menu) {
					if baseMenu != nil {
						baseMenu(c, menu)
					}
					s.modeMenu(menu)
				}
				MarkdownReader(s.reader, readerOptions).Style(style.Grow(1))
			}, func() {
				readerOptions := options.ReaderOptions
				readerOptions.ContentOnly = true
				native := s.reader.prepare(readerOptions)
				fontSize := native.Theme.FontSize / s.reader.zoom
				if fontSize == 0 {
					fontSize = md.DefaultTheme(context.Theme()).FontSize
				}
				if !s.options.ReadOnly || options.ReadOnlyWhen != nil {
					editTag := func(change TagChange) error {
						if err := s.ApplyTagChange(change); err != nil {
							return err
						}
						context.Post(s.native.Focus)
						return nil
					}
					s.reader.configureProperties(native, editTag, func() uint64 { return s.Snapshot().Version }, readerOptions.CopyProperty, s.readOnly)
				}
				if native.OnImageOpen == nil {
					native.OnImageOpen = s.openImage
				}
				baseMenu := native.ContextMenu
				native.ContextMenu = func(menu *ui.Menu) {
					if baseMenu != nil {
						baseMenu(menu)
					}
					s.commandMenu(menu)
					s.imageMenu(menu)
					menu.Separator()
					if options.Native == nil || options.Native.ContextMenu == nil {
						menu.Item("查找正文 · Ctrl+F").OnClick(s.reader.openFind)
					}
					s.modeMenu(menu)
				}
				nativeOptions := md.EditorOptions{
					Options: native, Label: options.Label, ReadOnly: s.options.ReadOnly,
					InPlaceTables: true, RenderedLinks: true, InPlaceCode: true, InPlaceImages: true,
					ImageActions: s.imageActions, ContinueBlocks: true, InteractiveTasks: true,
					SmartEditing: true, ConfirmCodeFenceOnEnter: true,
					OnChange: s.notify, OnError: s.report, OnCompositionChanged: options.OnCompositionChanged,
					OnPaste: func(plain bool) bool { return s.pasteContent(context, plain) },
					OnSave:  save,
					OnLinkClick: func(in parser.Inline, modifiers ui.Modifiers, anchor ui.Element) bool {
						return s.editLink(in, modifiers, anchor, native)
					},
				}
				ui.Show(find.open, func() {
					s.reader.renderFind()
					ui.Show(find.replaceOpen, s.renderReplace)
				})
				surface := md.Editor(s.native, nativeOptions).Key("native-editor").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
				type editorOptionsView struct {
					find     findPosition
					readOnly bool
					mode     Mode
					source   string
					zoom     float32
				}
				ui.Watch(func() editorOptionsView {
					reader := s.reader.presentation.Get()
					v := editorOptionsView{find: find.position.Get(), readOnly: options.ReadOnly, mode: s.presentation.mode.Get(),
						source: reader.document.Source, zoom: reader.zoom}
					if options.ReadOnlyWhen != nil {
						v.readOnly = options.ReadOnlyWhen()
					}
					return v
				}, func(v, previous editorOptionsView) {
					s.options.ReadOnly = v.readOnly
					if v.zoom != previous.zoom {
						theme := *native.Theme
						theme.FontSize = fontSize * v.zoom
						native.Theme = &theme
					}
					nativeOptions.ReadOnly = v.readOnly
					nativeOptions.SourceHighlights = s.sourceFindHighlights(v.source)
					s.native.UpdateOptions(nativeOptions)
				})
				s.floatingToolbar()
				ui.DynamicOn(s.presentation.link.Get, func(dialog *linkEdit) {
					if dialog != nil {
						s.linkPopover(surface, dialog, native)
					}
				})
				ui.DynamicOn(s.presentation.insert.Get, func(dialog *insertDialog) {
					if dialog != nil {
						s.insertPopover(surface)
					}
				})
				ui.DynamicOn(s.presentation.image.Get, func(dialog *imageEdit) {
					if dialog != nil {
						s.imagePopover(surface)
					}
				})
			})
		}, func() { ui.Text("Markdown 编辑暂不可用。") })
	})
	return root
}

// SetZoom updates the editor and preview without replacing the shared Buffer
// or moving the selection.
func (s *EditorState) SetZoom(zoom float32) {
	if s == nil || s.closed {
		return
	}
	zoom = max(.5, min(3, zoom))
	if s.reader.zoom != zoom {
		s.reader.zoom = zoom
		s.reader.publish()
	}
}

// CaptureInput settles input before the host submits, replaces or closes a
// draft. Source comes directly from the shared Buffer, including original line
// endings. Unconfirmed popover edits stay with this owner until explicitly
// applied or cancelled by the user.
func (s *EditorState) CaptureInput() (Snapshot, error) {
	if s == nil || s.closed {
		return Snapshot{}, ErrClosed
	}
	if !s.native.EndComposition() || s.native.Composing() {
		return s.Snapshot(), ErrComposing
	}
	s.notify()
	if pendingLinkInput(s.link) {
		return s.Snapshot(), fmt.Errorf("请先保存或取消当前链接编辑，再继续")
	}
	if pendingImageInput(s.image) {
		return s.Snapshot(), fmt.Errorf("请先保存或取消当前图片编辑，再继续")
	}
	if pendingInsertInput(s.insert) {
		return s.Snapshot(), fmt.Errorf("请先插入或取消当前链接或图片，再继续")
	}
	if pendingPropertyTagInput(s.reader.properties.dialog) {
		return s.Snapshot(), fmt.Errorf("请先保存或取消当前标签编辑，再继续")
	}
	return s.Snapshot(), nil
}

func pendingLinkInput(dialog *linkEdit) bool {
	return dialog != nil && (dialog.errorText != "" || dialog.label != dialog.originalLabel || dialog.url != dialog.originalURL)
}

func pendingInsertInput(dialog *insertDialog) bool {
	return dialog != nil && (dialog.errorText != "" || dialog.text != dialog.originalText || strings.TrimSpace(dialog.target) != "")
}

// ImportResources lets a host's explicit image action use the same insertion
// point, history and stale-completion checks as paste and the insert popover.
func (s *EditorState) ImportResources(request ImportRequest) {
	if s == nil || s.closed || s.options.ReadOnly || s.options.OnImportResources == nil {
		return
	}
	if s.Mode() != Live {
		s.report(fmt.Errorf("请先切换到实时编辑再插入图片"))
		return
	}
	if _, err := s.CaptureInput(); err != nil {
		s.report(err)
		return
	}
	s.importResources(request)
}

func (s *EditorState) modeMenu(menu *ui.Menu) {
	for _, item := range []struct {
		label string
		mode  Mode
	}{{"实时编辑", Live}, {"只读预览", Preview}, {"查看 Markdown 源码", Source}} {
		menu.Item(item.label).Disabled(s.Mode() == item.mode || s.options.ReadOnly && item.mode == Live).OnClick(func() {
			s.report(s.SetMode(item.mode))
		})
	}
}

func (s *EditorState) editLink(in parser.Inline, modifiers ui.Modifiers, anchor ui.Element, native *md.Options) bool {
	if modifiers&(ui.Ctrl|ui.Super) != 0 {
		if native.OnLink != nil {
			native.OnLink(in.Dest)
		}
		return true
	}
	if s.options.ReadOnly {
		return false
	}
	if pendingLinkInput(s.link) {
		s.report(fmt.Errorf("请先保存或取消当前链接编辑，再继续"))
		return true
	}
	if !s.native.EndComposition() {
		return true
	}
	snapshot := s.native.Buffer().Snapshot()
	source := snapshot.String()
	label := PlainLinkLabel(source, in)
	rawLabel := escapeLabel(label)
	if raw, ok := parser.LinkLabelSource(source, in); ok {
		rawLabel = snapshot.OriginalSlice(in.Start+1, in.Start+1+len(raw))
	}
	s.link = &linkEdit{open: true, position: anchor.Bounds(), version: s.native.Buffer().Version(), start: in.Start, end: in.End,
		label: label, originalLabel: label, rawLabel: rawLabel, url: in.Dest, originalURL: in.Dest}
	s.publish()
	return true
}

func (s *EditorState) linkPopover(surface ui.Element, dialog *linkEdit, native *md.Options) {
	open := ui.NewSignal(true)
	label := ui.NewSignal(dialog.label)
	address := ui.NewSignal(dialog.url)
	errText := ui.NewSignal(dialog.errorText)
	dismiss := func() {
		s.link = nil
		s.publish()
	}
	docPopover(surface, dialog.position, dialog.position.W > 0, open, "markdown-link-anchor", func() {
		ui.Column().Key("link-editor").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("编辑链接").Style(style.FontWeight(600))
			ui.TextInput(label).Placeholder("显示文字").Key("label").Label("显示文字").
				Style(style.Width(style.Fill), style.Height(34)).OnChange(func() { dialog.label = label.Peek() })
			ui.TextInput(address).Placeholder("网址或文件路径").Key("url").Label("链接地址").
				Style(style.Width(style.Fill), style.Height(34)).OnChange(func() { dialog.url = address.Peek() })
			ui.Show(func() bool { return errText.Get() != "" }, func() {
				ui.Text(errText).Style(style.TextColor(style.Hex("#c43d3d")), style.FontSize(12))
			})
			apply := func(remove bool) {
				s.applyLink(dialog, remove)
				if s.link == dialog {
					errText.Set(dialog.errorText)
				}
			}
			ui.Row().Style(style.Gap(6)).Children(func() {
				ui.Button("打开").OnClick(func() {
					if native.OnLink != nil {
						native.OnLink(dialog.url)
					}
				})
				ui.Button("移除链接").OnClick(func() { apply(true) })
				ui.Spacer()
				ui.Button("取消").OnClick(dismiss)
				ui.Button("保存").OnClick(func() { apply(false) })
			})
		})
	})
	ui.Watch(open.Get, func(value, _ bool) {
		dialog.open = value
		if value {
			return
		}
		if pendingLinkInput(dialog) {
			open.Set(true)
		} else {
			dismiss()
		}
	})
}

func (s *EditorState) applyLink(dialog *linkEdit, remove bool) {
	if s.closed || s.options.ReadOnly {
		dialog.errorText = "当前文档只读"
		return
	}
	if s.native.Buffer().Version() != dialog.version {
		dialog.errorText = ErrStale.Error()
		return
	}
	label := dialog.rawLabel
	if !remove && dialog.label == dialog.originalLabel && dialog.url == dialog.originalURL {
		dialog.open = false
		s.link = nil
		s.publish()
		s.native.Focus()
		return
	}
	if dialog.label != dialog.originalLabel {
		label = escapeLabel(dialog.label)
	}
	replacement := label
	start, end := dialog.start, dialog.end
	if remove {
		edit, err := unlinkInContext(s.native.Buffer().Snapshot(), start, end, label)
		if err != nil {
			dialog.errorText = err.Error()
			return
		}
		start, end, replacement = edit.start, edit.end, edit.text
	} else {
		if _, err := ResolveLink(s.document.Path, dialog.url); err != nil {
			dialog.errorText = err.Error()
			return
		}
		replacement = "[" + label + "](<" + parser.EscapeLinkDestination(strings.ReplaceAll(strings.TrimSpace(dialog.url), "|", "%7C")) + ">)"
	}
	if err := s.native.ReplaceRange(start, end, replacement, dialog.version); err != nil {
		dialog.errorText = fmt.Sprint(err)
		return
	}
	dialog.open = false
	s.link = nil
	s.publish()
	s.native.Focus()
	s.notify()
}

// A removed link may have a URL, email or www label. Empty inline tags split
// only the auto-linked text nodes, preserving the visible label and its
// Markdown emphasis/code styling without letting GFM create another link.
func unlinkLabel(label string) string {
	const prefix = "x " // keep leading label punctuation inside a paragraph
	d := parser.Parse(prefix + label)
	var breaks []int
	for block := 1; block < d.Len(); block++ {
		for _, in := range d.Inlines(block) {
			if in.Kind != parser.Link || !in.Auto || in.Start < len(prefix) || in.End > len(prefix)+len(label) {
				continue
			}
			start, end := in.Start-len(prefix), in.End-len(prefix)
			raw := label[start:end]
			before := len(breaks)
			addBreak := func(at int) {
				for at > 0 && raw[at-1] == '\\' {
					at--
				}
				if at > 0 && at < len(raw) {
					breaks = append(breaks, start+at)
				}
			}
			for i := 0; i < len(raw); i++ {
				if raw[i] == '@' || raw[i] == ':' {
					addBreak(i)
				}
				if strings.HasPrefix(raw[i:], "www.") {
					addBreak(i + 1)
				}
				if raw[i] == '&' {
					if n, value := parser.Entity(raw[i:]); n > 0 {
						if value == "@" {
							addBreak(i)
						}
						i += n - 1
					}
				}
			}
			if len(breaks) == before {
				_, at := utf8.DecodeRuneInString(raw)
				addBreak(at)
			}
		}
	}
	sort.Ints(breaks)
	for i := len(breaks) - 1; i >= 0; i-- {
		if i == len(breaks)-1 || breaks[i] != breaks[i+1] {
			at := breaks[i]
			label = label[:at] + "<i></i>" + label[at:]
		}
	}
	return label
}
