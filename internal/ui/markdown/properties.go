package markdownui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"silverwing-go/internal/markdowntext"
)

type TagAction = markdowntext.TagAction

const (
	AddTag    = markdowntext.AddTag
	RenameTag = markdowntext.RenameTag
	RemoveTag = markdowntext.RemoveTag
)

type TagChange struct {
	DocumentID string
	Version    uint64
	Action     TagAction
	Index      int
	Value      string
}

// PropertiesState owns presentation only. The document owner applies edits.
type PropertiesState struct {
	documentID, source string
	model              *markdowntext.Properties
	dialog             *propertyTagDialog
	viewportWidth      float32
	widthView          *ui.Signal[float32]
	dialogView         *ui.Signal[*propertyTagDialog]
}
type propertyTagDialog struct {
	open, focus                     bool
	change                          TagChange
	anchor                          ui.Element
	value, originalValue, errorText string
}

func pendingPropertyTagInput(dialog *propertyTagDialog) bool {
	return dialog != nil && (dialog.value != dialog.originalValue || dialog.errorText != "")
}

type PropertiesOptions struct {
	DocumentID, Source string
	Version            uint64
	ReadOnly           bool
	OnTagChange        func(TagChange) error
	OnViewSource       func()
	OnInteraction      func()
	CopyProperty       func(*ui.Context, string)
}

func NewPropertiesState(document Document) *PropertiesState {
	s := &PropertiesState{}
	s.setDocument(document.ID, document.Source)
	return s
}
func (s *PropertiesState) setDocument(id, source string) {
	if s.documentID == id && s.source == source {
		return
	}
	if s.documentID != id {
		s.dialog = nil
	}
	s.documentID, s.source = id, source
	s.model = markdowntext.ParseProperties(source)
}

func (s *PropertiesState) setViewportWidth(width float32) {
	s.viewportWidth = width
	if s.widthView != nil {
		s.widthView.Set(width)
	}
}

// MarkdownProperties is shared by reading/editing and can be embedded by hosts.
// It never reads/writes files, changes dates, or serializes the document.
func MarkdownProperties(s *PropertiesState, o PropertiesOptions) ui.Element {
	if s == nil {
		return ui.Box().Style(style.Height(0))
	}
	s.setDocument(o.DocumentID, o.Source)
	if s.widthView == nil {
		s.widthView = ui.NewSignal(s.viewportWidth)
	}
	if s.dialogView == nil {
		s.dialogView = ui.NewSignal(s.dialog)
	}
	m := s.model
	if m == nil {
		return ui.Box().Style(style.Height(0))
	}
	c := ui.Current()
	windowSize := c.Size()
	root := ui.Column().Key("properties-"+o.DocumentID).Style(
		style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Padding(10, 12), style.Margin(0, 0, 12, 0),
		style.Radius(8), style.Background(style.Palette.SurfaceHover),
		style.MaxWidth(func() style.Length {
			if width := s.widthView.Get(); width > 0 {
				return style.Px(width)
			}
			return style.Auto
		}),
	)
	if o.OnInteraction != nil {
		root.OnPointer(func(event ui.PointerEvent) {
			if event.Kind == ui.PointerPress {
				o.OnInteraction()
			}
		}).OnKey(func(ui.KeyEvent) bool { o.OnInteraction(); return false })
	}
	available := func() float32 {
		width := root.Size().Get().Width
		if width <= 0 {
			width = windowSize.Get().Width
		}
		if host := s.widthView.Get(); host > 0 {
			width = min(width, host)
		}
		return width
	}
	editable := !o.ReadOnly && o.OnTagChange != nil && m.TagsEditable
	openTag := func(anchor ui.Element, action TagAction, index int, value, errorText string) {
		if pendingPropertyTagInput(s.dialog) {
			return
		}
		if o.OnInteraction != nil {
			o.OnInteraction()
		}
		s.dialog = &propertyTagDialog{open: true, anchor: anchor, value: value, originalValue: value, errorText: errorText,
			change: TagChange{DocumentID: o.DocumentID, Version: o.Version, Action: action, Index: index}}
		s.dialogView.Set(s.dialog)
	}
	bg := style.LightDark(style.Hex("#f3efff"), style.Hex("#352b49"))
	ink := style.LightDark(style.Hex("#7047c7"), style.Hex("#d2bcff"))
	root.Children(func() {
		ui.Text("文档属性").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(style.Palette.Text))
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Border))
		if len(m.Tags) > 0 || editable {
			ui.Row().Key("properties-tags").Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true),
				style.GapX(6), style.GapY(6), style.Align(style.Center)).Children(func() {
				for i, tag := range m.Tags {
					chip := ui.Row().Key(fmt.Sprintf("property-tag-%d", i)).Style(
						style.Radius(999), style.Background(bg), style.MinWidth(0), style.Shrink(1), style.Align(style.Center),
						style.MaxWidth(func() style.Length { return style.Px(max(40, min(480, available()-24))) }),
					)
					edit := func() { openTag(chip, RenameTag, i, tag, "") }
					remove := func() {
						if pendingPropertyTagInput(s.dialog) {
							return
						}
						if o.OnInteraction != nil {
							o.OnInteraction()
						}
						if err := o.OnTagChange(TagChange{DocumentID: o.DocumentID, Version: o.Version, Action: RemoveTag, Index: i}); err != nil {
							openTag(chip, RenameTag, i, tag, err.Error())
						}
					}
					chip.Children(func() {
						body := ui.ButtonBase().Key("tag-text").Style(style.Padding(3, 8), style.MinWidth(0), style.Shrink(1)).
							Label("标签：" + tag).Tooltip(tag).Children(func() {
							ui.Text(strings.ReplaceAll(tag, "/", " / ")).Style(style.FontSize(12), style.TextColor(ink), style.MinWidth(0))
						})
						if editable {
							body.OnClick(edit).OnShortcut(0, ui.KeyEnter, edit).OnShortcut(0, ui.KeySpace, edit)
							ui.ButtonBase().Key("tag-remove").Style(style.Padding(4, 5), style.MinHeight(22), style.Radius(999)).
								Label("删除标签："+tag).Tooltip("删除标签").OnClick(remove).
								OnShortcut(0, ui.KeyEnter, remove).OnShortcut(0, ui.KeySpace, remove).Children(func() {
								ui.Icon(propertyIcons["x"]).Style(style.Width(10), style.Height(10), style.TextColor(ink))
							})
						}
					})
					chip.ContextMenu(func(menu *ui.Menu) {
						menu.Item("复制标签").OnClick(func() { c.WriteClipboard(tag) })
						if editable {
							menu.Item("编辑标签").OnClick(edit)
							menu.Item("删除标签").OnClick(remove)
						}
					})
				}
				if editable {
					b := ui.ButtonBase().Key("property-add-tag").Style(style.Padding(4, 7), style.Radius(5)).Label("添加标签")
					add := func() { openTag(b, AddTag, len(m.Tags), "", "") }
					b.OnClick(add).OnShortcut(0, ui.KeyEnter, add).OnShortcut(0, ui.KeySpace, add).Children(func() {
						ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
							ui.Icon(propertyIcons["plus"]).Style(style.Width(12), style.Height(12), style.TextColor(style.Palette.TextMuted))
							ui.Text("添加标签").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						})
					})
				}
			})
		}
		for _, field := range m.Fields {
			if field.Name != "tags" {
				renderPropertyField(field, func() bool { return available() >= 420 }, o.CopyProperty)
			}
		}
		if !m.TagsEditable && o.OnViewSource != nil {
			label := "通过源码编辑属性"
			if o.ReadOnly {
				label = "查看属性源码"
			}
			ui.Button(label).OnClick(o.OnViewSource)
		}
	})
	if editable {
		ui.DynamicOn(s.dialogView.Get, func(d *propertyTagDialog) {
			if d == nil || d.change.DocumentID != o.DocumentID {
				return
			}
			anchor := d.anchor
			if !anchor.Valid() {
				anchor = root
			}
			s.renderTagPopover(anchor, d, o)
		})
	}
	return root
}

func (s *PropertiesState) renderTagPopover(anchor ui.Element, d *propertyTagDialog, o PropertiesOptions) {
	size := ui.Current().Size()
	open, value, errorText := ui.NewSignal(true), ui.NewSignal(d.value), ui.NewSignal(d.errorText)
	dismiss := func() {
		d.open = false
		s.dialog = nil
		s.dialogView.Set(nil)
	}
	apply := func(action TagAction) {
		change := d.change
		change.Action, change.Value = action, d.value
		if err := o.OnTagChange(change); err != nil {
			d.errorText = err.Error()
			errorText.Set(d.errorText)
			return
		}
		dismiss()
	}
	ui.Popover(anchor, open, func(panel ui.Element) {
		panel.Style(style.Padding(12))
		ui.Column().Key("property-tag-editor").Style(
			style.Width(func() style.Length { return style.Px(min(320, max(140, size.Get().Width-24))) }), style.Gap(8),
		).Children(func() {
			title := "编辑标签"
			if d.change.Action == AddTag {
				title = "添加标签"
			}
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(600))
			input := ui.TextInput(value).Placeholder("例如：业务/订单支付").Key("property-tag-value").
				Label("标签名称").Style(style.Width(style.Fill), style.Height(32)).
				OnChange(func() { d.value = value.Peek() })
			input.AutoFocus()
			input.OnShortcut(0, ui.KeyEnter, func() { apply(d.change.Action) }).OnShortcut(0, ui.KeyEscape, dismiss)
			ui.Show(func() bool { return errorText.Get() != "" }, func() {
				ui.Text(errorText).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
			})
			ui.Row().Style(style.Gap(6), style.Width(style.Fill)).Children(func() {
				if d.change.Action != AddTag {
					ui.Button("删除").OnClick(func() { apply(RemoveTag) })
				}
				ui.Spacer()
				ui.Button("取消").OnClick(dismiss)
				ui.Button("保存").OnClick(func() { apply(d.change.Action) })
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 4})
	ui.Watch(open.Get, func(value, _ bool) {
		d.open = value
		if !value {
			if pendingPropertyTagInput(d) {
				open.Set(true)
			} else {
				dismiss()
			}
		}
	})
}

func renderPropertyField(field markdowntext.PropertyField, wide func() bool, copyProperty func(*ui.Context, string)) {
	c := ui.Current()
	ui.Column().Key("property-field-"+field.Name).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(2),
		style.When(wide, style.Direction(style.Horizontal), style.Align(style.Start), style.Gap(12)),
	).Children(func() {
		ui.Text(propertyFieldName(field.Name)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.MinWidth(0),
			style.When(wide, style.Width(120), style.NoShrink(true), style.Padding(3, 0)))
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Start)).Children(func() {
			ui.Text(field.Value).Style(style.FontSize(13), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.Padding(3, 0)).Selectable()
			ui.ButtonBase().Key("copy").Style(style.NoShrink(true), style.Radius(4), style.Align(style.Center),
				style.Justify(style.Center), style.Width(24), style.Height(24)).
				Label("复制属性 " + field.Name).Tooltip("复制属性值").OnClick(func() {
				if copyProperty != nil {
					copyProperty(c, field.Value)
				} else {
					c.WriteClipboard(field.Value)
				}
			}).Children(func() {
				ui.Icon(propertyIcons["copy"]).Style(style.Width(13), style.Height(13), style.TextColor(style.Palette.TextMuted))
			})
		})
	})
}

func propertyFieldName(key string) string {
	switch key {
	case "created_at":
		return "创建时间"
	case "updated_at":
		return "更新时间"
	case "ai_thread_id":
		return "AI 会话 ID"
	}
	return key
}

func (s *ReaderState) configureProperties(native *md.Options, edit func(TagChange) error, version func() uint64, copyProperty func(*ui.Context, string), readOnlyWhen ...func() bool) {
	state := &s.properties
	state.setDocument(s.document.ID, s.document.Source)
	native.SourcePrefix = func(source string) int {
		state.setDocument(s.document.ID, source)
		if state.model == nil {
			return 0
		}
		return state.model.End
	}
	base := native.Block
	native.Block = func(doc *parser.Document, i int) bool {
		if doc.Block(i).Kind != parser.SourcePrefix {
			if base != nil {
				return base(doc, i)
			}
			return false
		}
		v := s.version
		if version != nil {
			v = version()
		}
		readOnly := edit == nil
		if len(readOnlyWhen) > 0 {
			readOnly = readOnly || readOnlyWhen[0]()
		}
		MarkdownProperties(state, PropertiesOptions{DocumentID: s.document.ID, Source: doc.Source(), Version: v, ReadOnly: readOnly, OnTagChange: edit, OnInteraction: s.propertiesInteraction, CopyProperty: copyProperty, OnViewSource: func() {
			if s.onModeChanged != nil {
				s.onModeChanged(Source)
			} else {
				s.SetMode(Source)
			}
		}})
		return true
	}
}

// ApplyTagChange is the single guarded mutation path used by every property UI.
func (s *EditorState) ApplyTagChange(change TagChange) error {
	if s == nil || s.closed {
		return ErrClosed
	}
	if s.options.ReadOnly || s.Mode() != Live {
		return mdCommandUnavailable
	}
	if s.native.Composing() {
		return ErrComposing
	}
	if change.DocumentID != s.document.ID || change.Version != s.Snapshot().Version {
		return ErrStale
	}
	model := markdowntext.ParseProperties(s.native.Buffer().String())
	if model == nil {
		return ErrStale
	}
	deltas, err := model.TagEdits(change.Action, change.Index, change.Value)
	if err != nil || len(deltas) == 0 {
		return err
	}
	slices.SortFunc(deltas, func(a, b markdowntext.PropertySourceEdit) int { return a.Start - b.Start })
	edits := make([]code.Edit, 0, len(deltas))
	eol := s.native.Buffer().LineEnding()
	for _, e := range deltas {
		text := e.Text
		if eol != "\n" {
			text = strings.ReplaceAll(text, "\n", eol)
		}
		edits = append(edits, code.Edit{Start: e.Start, End: e.End, Text: text})
	}
	mapAt := func(at int) int {
		shift := 0
		for _, e := range deltas {
			if at < e.Start {
				break
			}
			if at < e.End {
				return e.Start + shift + len(e.Text)
			}
			shift += len(e.Text) - (e.End - e.Start)
		}
		return at + shift
	}
	a, z := s.native.Selection()
	s.native.MarkUserInteraction()
	if err := s.native.ApplyMetadataEdits(edits, mapAt(a), mapAt(z), change.Version); err != nil {
		return err
	}
	s.notify()
	return nil
}
