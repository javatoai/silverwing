package desktop

import (
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	fileTreeRowHeight = float32(24)
	fileTreeIndent    = float32(14)
	fileTreeFontSize  = float32(13)
	fileTreeIconSize  = float32(14)
	fileTreeWidth     = float32(248)
	fileTreeTipDelay  = 500 * time.Millisecond
)

// FileTreeRow is a presentation row. Hosts provide their existing order, with
// parents before children; no path is inspected or read by FileTree.
type FileTreeRow struct {
	ID, Name, Path string
	Depth          int
	Directory      bool
	ReadOnly       bool
}

type FileTreeInputKind uint8

const (
	FileTreeActivate FileTreeInputKind = iota
	FileTreeSelect
	FileTreeToggle
	FileTreeContext
	FileTreeDrop
)

// FileTreeInput describes one gesture. The host decides whether it selects,
// opens, pins, copies or imports; one gesture produces one input.
type FileTreeInput struct {
	Kind       FileTreeInputKind
	Row        FileTreeRow
	Modifiers  ui.Modifiers
	ClickCount int
	Files      []string
}

// FileTreeState keeps the expansion of the visible root and the sidebar's
// scroll position when a host navigates away and mounts again.
type FileTreeState struct {
	rootCollapsed bool
	rowHandles    map[string]ui.Element
	scroll        *ui.ScrollState
}

// FileTreeData is the changing part of a tree. Hosts can supply Read for a
// retained tree, or put the initial values on FileTreeProps for a fixed tree.
type FileTreeData struct {
	Rows            []FileTreeRow
	Prepared        *FileTreeProjection
	Expanded        map[string]bool
	Selected        map[string]bool
	Opened          string
	Empty           string
	SuppressTooltip bool
}

type FileTreeProps struct {
	Key             string
	Root            FileTreeRow
	HideRoot        bool // Hide only the presentation row; Root still owns background input.
	Rows            []FileTreeRow
	Prepared        *FileTreeProjection
	Expanded        map[string]bool
	Selected        map[string]bool
	Opened          string
	State           *FileTreeState
	Scroll          *ui.ScrollState
	Empty           string
	AcceptFiles     bool
	SuppressTooltip bool
	Read            func() FileTreeData
	OnInput         func(FileTreeInput)
	ContextMenu     func(FileTreeRow, *ui.Menu)
	Shortcuts       func(ui.Element)
	RootActions     func()
	RootActionWidth float32
	RowActions      func(FileTreeRow)
	RowActionWidth  float32
}

// FileTreeProjection is one immutable, internally consistent preparation of
// visible rows and opened ancestry. Materials reuses it across selection.
type FileTreeProjection struct {
	rows            []FileTreeRow
	expanded        map[string]bool
	opened          string
	openedAncestors map[string]bool
}

type fileTreeViewData struct {
	FileTreeData
	ancestors map[string]bool
	positions map[string]int
	parents   []int
}

func (p FileTreeProps) viewData() fileTreeViewData {
	data := FileTreeData{Rows: p.Rows, Prepared: p.Prepared, Expanded: p.Expanded, Selected: p.Selected, Opened: p.Opened, Empty: p.Empty, SuppressTooltip: p.SuppressTooltip}
	if p.Read != nil {
		data = p.Read()
	}
	var ancestors map[string]bool
	if prepared := data.Prepared; prepared != nil {
		data.Rows, data.Expanded, data.Opened = prepared.rows, prepared.expanded, prepared.opened
		ancestors = prepared.openedAncestors
	} else {
		ancestors = fileTreeOpenedAncestors(data.Rows, data.Opened)
		data.Rows = fileTreeVisibleRows(data.Rows, data.Expanded)
	}
	positions := make(map[string]int, len(data.Rows))
	parents := make([]int, len(data.Rows))
	var stack []int
	for i, row := range data.Rows {
		positions[row.ID], parents[i] = i, -1
		for len(stack) > 0 && data.Rows[stack[len(stack)-1]].Depth >= row.Depth {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			parents[i] = stack[len(stack)-1]
		}
		stack = append(stack, i)
	}
	return fileTreeViewData{data, ancestors, positions, parents}
}

// FileTree is the shared native sidebar for materials, task files and local
// Skills. It draws supplied rows and keeps filesystem actions in the host.
func FileTree(p palette, props FileTreeProps) ui.Element {
	state := props.State
	if state == nil {
		panic("FileTree requires its own view state")
	}
	if state.rowHandles == nil {
		state.rowHandles = make(map[string]ui.Element)
	}
	scroll := props.Scroll
	if scroll == nil {
		if state.scroll == nil {
			state.scroll = ui.NewScrollState()
		}
		scroll = state.scroll
	}
	ctx := ui.Current()
	collapsed := ui.NewSignal(state.rootCollapsed)
	data := ui.NewMemoFunc(props.viewData, nil)
	hover := &fileTreeHover{tip: ui.NewSignal("")}
	ui.OnCleanup(hover.dismiss)
	ui.Watch(scroll.Y, func(y, previous float32) {
		if y != previous {
			hover.dismiss()
		}
	})

	containerHovered := ui.NewSignal(false)
	container := ui.Column().Key(props.Key).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Background(p.side), style.Font("system-ui")).OnHover(containerHovered.Set)
	container.Children(func() {
		if !props.HideRoot {
			root := ui.Row().Key(props.Key+"-root").Style(style.Height(fileTreeRowHeight), style.NoShrink(true), style.Width(style.Fill), style.Padding(0, 6), style.Gap(2), style.Align(style.Center))
			root.Children(func() {
				button := ui.ButtonBase().Key(props.Key+"-root-toggle").Label(props.Root.Name).Expanded(func() bool { return !collapsed.Get() }).
					Style(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.Height(fileTreeRowHeight), style.Gap(5), style.Align(style.Center)).
					OnClick(func() {
						state.rootCollapsed = !collapsed.Peek()
						collapsed.Set(state.rootCollapsed)
						hover.dismiss()
					})
				button.Children(func() {
					ui.DynamicOn(collapsed.Get, func(closed bool) {
						if closed {
							icon("chevron-right", 12, p.muted)
							icon("folder", fileTreeIconSize, p.muted)
						} else {
							icon("chevron", 12, p.muted)
							icon("folder-open", fileTreeIconSize, p.muted)
						}
					})
					label(props.Root.Name, fileTreeFontSize, p.text).Style(style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				})
				fileTreeTooltip(ctx, p, button, data, hover, props.Root)
				if props.RootActions != nil {
					ui.Row().Style(style.Width(props.RootActionWidth), style.NoShrink(true), style.Height(fileTreeRowHeight), style.Align(style.Center)).Children(func() {
						ui.Show(func() bool { return containerHovered.Get() || container.FocusWithin() }, props.RootActions)
					})
				}
			})
			fileTreeRootInput(p, props, root, hover, .08)
		}
		tree := ui.ScrollView().Key(props.Key+"-rows").TrackScroll(scroll).
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(2, 4, 8, 4)).
			Focusable().Role(ui.RoleTree).Label(props.Root.Name + "文件树")
		if props.Shortcuts != nil {
			props.Shortcuts(tree)
		}
		fileTreeRootInput(p, props, tree, hover, .06)
		tree.Children(func() {
			ui.Show(func() bool { return props.HideRoot || !collapsed.Get() }, func() {
				ui.ForStore(func() []FileTreeRow { return data.Get().Rows }, func(row FileTreeRow) string { return row.ID }, func(row *ui.Store[FileTreeRow]) {
					fileTreeRow(ctx, p, props, data, tree, hover, row)
				})
				ui.Show(func() bool {
					d := data.Get()
					return len(d.Rows) == 0 && d.Empty != ""
				}, func() {
					ui.Text(func() string { return data.Get().Empty }).Style(style.FontSize(12), style.TextColor(p.muted), style.Width(style.Fill), style.Padding(12, 10), style.Wrap(true))
				})
			})
		})
	})
	return container
}

func fileTreeRootInput(p palette, props FileTreeProps, el ui.Element, hover *fileTreeHover, opacity float32) {
	if props.ContextMenu != nil {
		el.ContextMenu(func(menu *ui.Menu) {
			hover.dismiss()
			props.ContextMenu(props.Root, menu)
		})
	}
	if props.AcceptFiles {
		fileTreeDropTarget(el, p, hover, opacity, func(files []string) {
			fileTreeEmit(props, FileTreeInput{Kind: FileTreeDrop, Row: props.Root, Files: files})
		})
	}
}

func fileTreeDropTarget(el ui.Element, p palette, hover *fileTreeHover, opacity float32, drop func([]string)) {
	over := ui.NewSignal(false)
	el.Style(style.When(over, style.Background(p.blue.Alpha(opacity)))).OnFileDragOver(func(in bool) {
		if in {
			hover.dismiss()
		}
		over.Set(in)
	}).OnFileDrop(drop)
}

func fileTreeRow(ctx *ui.Context, p palette, props FileTreeProps, data *ui.Memo[fileTreeViewData], tree ui.Element, hover *fileTreeHover, value *ui.Store[FileTreeRow]) {
	row := value.Peek()
	id := row.ID
	expanded := func() bool { return data.Get().Expanded[id] }
	selected := func() bool { return data.Get().Selected[id] }
	selectionColor := func() style.Color {
		if !selected() {
			return style.Transparent
		}
		if ctx.WindowActive().Get() && tree.FocusWithin() {
			return p.blue.Alpha(.16)
		}
		return p.blue.Alpha(.10)
	}
	b := ui.ButtonBase().Key(props.Key+"-row-"+id).
		Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.Height(fileTreeRowHeight), style.NoShrink(true), style.Padding(0, 5), style.Gap(5), style.Radius(3), style.Align(style.Center)).
		Label(func() string { return value.Get().Name }).Description(func() string { return value.Get().Path }).Role(ui.RoleTreeItem).
		Checked(selected).Level(row.Depth + 1)
	handles := props.State.rowHandles
	handles[id] = b
	ui.OnCleanup(func() { delete(handles, id) })
	if props.Shortcuts != nil {
		props.Shortcuts(b)
	}
	if row.Directory {
		b.Expanded(expanded)
	}
	hovered := ui.NewSignal(false)
	b.Style(style.Background(func() style.Color {
		if selected() {
			return selectionColor()
		}
		if hovered.Get() {
			return p.blue.Alpha(.045)
		}
		return style.Transparent
	}))
	if props.AcceptFiles {
		fileTreeDropTarget(b, p, hover, .14, func(files []string) {
			fileTreeEmit(props, FileTreeInput{Kind: FileTreeDrop, Row: value.Peek(), Files: files})
		})
	}
	if row.Depth > 0 {
		guide := ui.NewMemoFunc(func() []string {
			d := data.Get()
			index, ok := d.positions[id]
			if !ok {
				return nil
			}
			active := make([]string, d.Rows[index].Depth)
			for parent := d.parents[index]; parent >= 0; parent = d.parents[parent] {
				row := d.Rows[parent]
				if row.Depth < len(active) && d.ancestors[row.ID] {
					active[row.Depth] = row.ID
				}
			}
			return active
		}, slices.Equal)
		b.Draw(func(pt *ui.Painter, r ui.Rect) {
			for depth, ancestor := range guide.Peek() {
				color := p.line
				if ancestor != "" {
					color = p.blue.Alpha(.30)
				}
				x := r.X + 16 + float32(depth)*fileTreeIndent
				pt.Line(x, r.Y, x, r.Y+r.H, 1, color)
			}
		})
		ui.WatchFunc(guide.Get, func(_, _ []string) { b.Repaint() }, slices.Equal)
	}
	b.Children(func() {
		ui.Box().Style(style.Width(func() float32 { return float32(value.Get().Depth) * fileTreeIndent }), style.NoShrink(true))
		if row.Directory {
			ui.ButtonBase().Key(props.Key+"-disclosure-"+id).KeepFocus().Label("展开或收起 "+row.Name).
				Style(style.Width(12), style.Height(fileTreeRowHeight), style.Align(style.Center), style.Justify(style.Center)).
				OnClick(func() {
					hover.dismiss()
					fileTreeEmit(props, FileTreeInput{Kind: FileTreeToggle, Row: value.Peek(), Modifiers: ctx.Modifiers(), ClickCount: 1})
				}).Children(func() {
				ui.DynamicOn(expanded, func(open bool) {
					image := "chevron-right"
					if open {
						image = "chevron"
					}
					icon(image, 12, p.muted)
				})
			})
		} else {
			ui.Box().Style(style.Width(12), style.NoShrink(true))
		}
		ui.DynamicOn(func() fileTreeIconLook {
			image, tint := fileTreeIcon(value.Get(), expanded(), p)
			return fileTreeIconLook{image, tint}
		}, func(look fileTreeIconLook) {
			icon(look.image, fileTreeIconSize, look.tint)
		})
		ui.Text(func() string { return value.Get().Name }).Style(
			style.FontSize(fileTreeFontSize), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.TextColor(p.text),
			style.When(func() bool { return data.Get().Opened == id }, style.TextColor(p.blue)),
			style.When(func() bool { return data.Get().ancestors[id] }, style.FontWeight(500)),
		)
		ui.Show(func() bool { v := value.Get(); return v.ReadOnly && v.Depth == 0 }, func() {
			label("只读", 10, p.muted).Style(style.SingleLine(true)).Tooltip("同事资料：可读取和复制")
		})
		if props.RowActions != nil && !row.Directory {
			ui.Row().Style(style.Width(props.RowActionWidth), style.Height(fileTreeRowHeight), style.NoShrink(true), style.Align(style.Center)).Children(func() {
				ui.Show(func() bool { return hovered.Get() || b.FocusWithin() }, func() { props.RowActions(value.Peek()) })
			})
		}
	})
	if props.ContextMenu != nil {
		b.ContextMenu(func(m *ui.Menu) {
			hover.dismiss()
			row := value.Peek()
			fileTreeEmit(props, FileTreeInput{Kind: FileTreeContext, Row: row})
			props.ContextMenu(row, m)
		})
	}
	clicks := 1
	b.OnPointer(func(event ui.PointerEvent) {
		if event.Kind == ui.PointerPress {
			hover.dismiss()
		}
		if event.Kind == ui.PointerRelease && event.Button == 0 {
			clicks = max(1, event.Clicks)
			ctx.Post(func() { clicks = 1 })
		}
	}).OnClick(func() {
		count := clicks
		clicks = 1
		fileTreeEmit(props, FileTreeInput{Kind: FileTreeActivate, Row: value.Peek(), Modifiers: ctx.Modifiers(), ClickCount: count})
	})
	fileTreeRowKeys(b, props, data, id)
	b.OnHover(func(in bool) {
		hovered.Set(in)
		hover.observe(ctx, id, row.Path, in)
	})
	fileTreePathTooltip(p, b, data, hover, row)
}

type fileTreeIconLook struct {
	image string
	tint  style.Color
}

func fileTreeEmit(props FileTreeProps, input FileTreeInput) {
	if props.OnInput != nil {
		props.OnInput(input)
	}
}

func fileTreeVisibleRows(rows []FileTreeRow, expanded map[string]bool) []FileTreeRow {
	visible := make([]FileTreeRow, 0, len(rows))
	hiddenBelow := -1
	for _, row := range rows {
		if hiddenBelow >= 0 && row.Depth > hiddenBelow {
			continue
		}
		hiddenBelow = -1
		visible = append(visible, row)
		if row.Directory && !expanded[row.ID] {
			hiddenBelow = row.Depth
		}
	}
	return visible
}

func fileTreeRowIndex(rows []FileTreeRow, id string) int {
	return slices.IndexFunc(rows, func(row FileTreeRow) bool { return row.ID == id })
}

func fileTreeRowParents(rows []FileTreeRow, index int) []FileTreeRow {
	depth := rows[index].Depth
	parents := make([]FileTreeRow, depth)
	for previous := index - 1; previous >= 0 && depth > 0; previous-- {
		if rows[previous].Depth < depth {
			depth = rows[previous].Depth
			parents[depth] = rows[previous]
		}
	}
	return parents
}

func fileTreeOpenedAncestors(rows []FileTreeRow, opened string) map[string]bool {
	ancestors := make(map[string]bool)
	if index := fileTreeRowIndex(rows, opened); index >= 0 {
		for _, parent := range fileTreeRowParents(rows, index) {
			ancestors[parent.ID] = true
		}
	}
	return ancestors
}

func fileTreeRowKeys(b ui.Element, props FileTreeProps, data *ui.Memo[fileTreeViewData], id string) {
	move := func(rows []FileTreeRow, target int, mods ui.Modifiers) {
		if target < 0 || target >= len(rows) {
			return
		}
		row := rows[target]
		if handle := props.State.rowHandles[row.ID]; handle.Valid() {
			handle.Focus()
		}
		if mods&(ui.Ctrl|ui.Super) == 0 || mods&ui.Shift != 0 {
			fileTreeEmit(props, FileTreeInput{Kind: FileTreeSelect, Row: row, Modifiers: mods})
		}
	}
	b.OnKey(func(event ui.KeyEvent) bool {
		d := data.Peek()
		rows := d.Rows
		index, ok := d.positions[id]
		if !ok || event.Mods & ^(ui.Ctrl|ui.Shift|ui.Super) != 0 {
			return false
		}
		row := rows[index]
		switch event.Key {
		case ui.KeyUp:
			move(rows, index-1, event.Mods)
		case ui.KeyDown:
			move(rows, index+1, event.Mods)
		case ui.KeyHome:
			move(rows, 0, event.Mods)
		case ui.KeyEnd:
			move(rows, len(rows)-1, event.Mods)
		case ui.KeyRight:
			if event.Mods != 0 {
				return false
			}
			if row.Directory && !d.Expanded[id] {
				fileTreeEmit(props, FileTreeInput{Kind: FileTreeToggle, Row: row})
			} else if row.Directory && index+1 < len(rows) && rows[index+1].Depth > row.Depth {
				move(rows, index+1, 0)
			}
		case ui.KeyLeft:
			if event.Mods != 0 {
				return false
			}
			if row.Directory && d.Expanded[id] {
				fileTreeEmit(props, FileTreeInput{Kind: FileTreeToggle, Row: row})
				return true
			}
			for previous := index - 1; previous >= 0; previous-- {
				if rows[previous].Depth < row.Depth {
					move(rows, previous, 0)
					break
				}
			}
		default:
			return false
		}
		return true
	})
}

type fileTreeHover struct {
	id     string
	tip    *ui.Signal[string]
	cancel func()
}

func (h *fileTreeHover) dismiss() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	h.tip.Set("")
}

func (h *fileTreeHover) observe(ctx *ui.Context, id, path string, in bool) {
	if !in {
		if h.id == id {
			h.id = ""
			h.dismiss()
		}
		return
	}
	h.dismiss()
	h.id = id
	if path != "" {
		h.cancel = ctx.After(fileTreeTipDelay, func() { h.tip.Set(id) })
	}
}

func fileTreeTooltip(ctx *ui.Context, p palette, el ui.Element, data *ui.Memo[fileTreeViewData], hover *fileTreeHover, row FileTreeRow) {
	el.OnHover(func(in bool) { hover.observe(ctx, row.ID, row.Path, in) })
	fileTreePathTooltip(p, el, data, hover, row)
}

func fileTreePathTooltip(p palette, el ui.Element, data *ui.Memo[fileTreeViewData], hover *fileTreeHover, row FileTreeRow) {
	if row.Path == "" {
		return
	}
	ui.Show(func() bool { return hover.tip.Get() == row.ID && !data.Get().SuppressTooltip }, func() {
		ui.AttachTo(el, ui.Placement{Side: ui.SideRight, Offset: 6}, func(panel ui.Element) {
			panel.PassThrough(true).Role(ui.RoleTooltip).Style(style.MaxWidth(520), style.Padding(6, 9), style.Radius(5),
				style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line),
				style.Shadow(style.BoxShadow{Y: 2, Blur: 8, Color: style.RGBA(0, 0, 0, .12)}))
			label(row.Path, 12, p.text).Style(style.Wrap(true))
		})
	})
}
