package desktop

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderRequirementURLLink(p palette, taskID, value string, size float32) {
	link := ui.RichText(func() { ui.Text(value).Style(style.TextColor(p.blue)) }).Style(style.FontSize(size), style.MinWidth(40), style.Shrink(1), style.SingleLine(true)).Tooltip(value)
	link.Style(style.Cursor(style.CursorPointer)).OnClick(func() {
		s.act("system.open", taskID, "", "", value, "", nil)
		s.refreshRequirementDesktop()
	})
}

const requirementReaderInactiveFindBlock = "\x00requirement-reader-inactive"

var requirementCommentsIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H9l-6 4V6a2 2 0 0 1 2-2Z"/><path d="M7 9h10M7 13h7"/></svg>`))

func ensureRequirementReaderController(reader *requirementReaderState) *readonlyMarkdownReaderState {
	if reader.sharedReader == nil {
		reader.sharedReader = &readonlyMarkdownReaderState{zoom: 1}
	}
	if reader.sharedReader.zoom == 0 {
		reader.sharedReader.zoom = 1
	}
	return reader.sharedReader
}

func requirementReaderControlKey(reader *requirementReaderState) string {
	identity := requirementReaderKey(reader.taskID, reader.url)
	return fmt.Sprintf("requirement-reader-%x", sha256.Sum256([]byte(identity)))
}

func requirementReaderFindIdentity(reader *requirementReaderState, sourceMode bool) string {
	mode := "rendered"
	if sourceMode {
		mode = "source"
	}
	return "requirement-reader\x00" + requirementReaderKey(reader.taskID, reader.url) + "\x00" + mode
}

func requirementMarkdownFindBlocks(state *markdownEditorState, sourceMode bool) []documentFindBlock {
	if state == nil || state.doc == nil || state.closed {
		return nil
	}
	if sourceMode {
		return readonlyMarkdownSourceFindBlocks(state.doc.Source())
	}
	return frameworkMarkdownFindBlocks(state)
}

func namespacedRequirementFindBlocks(section string, blocks []documentFindBlock) []documentFindBlock {
	result := make([]documentFindBlock, 0, len(blocks))
	for _, block := range blocks {
		block.key = section + "\x00" + block.key
		result = append(result, block)
	}
	return result
}

func requirementFindBlocksForReader(reader *requirementReaderState, sourceMode bool) []documentFindBlock {
	if reader == nil {
		return nil
	}
	blocks := namespacedRequirementFindBlocks("body", requirementMarkdownFindBlocks(reader.bodyMarkdown, sourceMode))
	if sourceMode {
		return append(blocks, namespacedRequirementFindBlocks("comments", requirementMarkdownFindBlocks(reader.commentsMarkdown, true))...)
	}
	if reader.comments != nil {
		for index, comment := range reader.comments.Comments {
			key := requirementCommentStateKey(comment, index)
			section := requirementCommentFindSection(key)
			blocks = append(blocks, namespacedRequirementFindBlocks(section, requirementMarkdownFindBlocks(reader.commentMarkdown[key], false))...)
		}
	}
	return blocks
}

func (s *app) syncRequirementMarkdownDocument(reader *requirementReaderState, controller *readonlyMarkdownReaderState, section string, state *markdownEditorState) {
	if state == nil {
		return
	}
	local := ensureReadonlyMarkdownReader(state)
	if local == nil {
		return
	}
	state.contextMenu = reader.contextMenu
	state.sourceMode, state.zoom = controller.sourceMode, controller.zoom
	local.sourceMode, local.zoom, local.findOpen = controller.sourceMode, controller.zoom, controller.findOpen
	local.externalScroll = readonlyMarkdownReaderScroll(controller, controller.sourceMode)
	identity := requirementReaderFindIdentity(reader, controller.sourceMode) + "\x00" + section
	blocks := requirementMarkdownFindBlocks(state, controller.sourceMode)
	local.find.hits = withoutRequirementInactiveFindBlock(local.find.hits)
	local.find.set(identity, controller.find.query, blocks)
	local.find.viewport = controller.find.viewport
	defer local.find.setNavigation(controller.find.navigation)
	local.find.active = 0

	active, ok := controller.find.current()
	prefix := section + "\x00"
	if !ok || !strings.HasPrefix(active.block, prefix) || len(local.find.hits) == 0 {
		if controller.find.query != "" && len(local.find.hits) > 0 {
			local.find.hits = append(local.find.hits, documentFindHit{block: requirementReaderInactiveFindBlock})
			local.find.active = len(local.find.hits) - 1
		}
		return
	}
	key := strings.TrimPrefix(active.block, prefix)
	for index, hit := range local.find.hits {
		if hit.block == key && hit.start == active.start && hit.end == active.end {
			local.find.active = index
			return
		}
	}
	local.find.hits = append(local.find.hits, documentFindHit{block: requirementReaderInactiveFindBlock})
	local.find.active = len(local.find.hits) - 1
}

func withoutRequirementInactiveFindBlock(hits []documentFindHit) []documentFindHit {
	if len(hits) > 0 && hits[len(hits)-1].block == requirementReaderInactiveFindBlock {
		return hits[:len(hits)-1]
	}
	return hits
}

func (s *app) prepareRequirementMarkdownReader(reader *requirementReaderState) *readonlyMarkdownReaderState {
	if reader == nil {
		return nil
	}
	controller := ensureRequirementReaderController(reader)
	// The unified reader reuses the requirement's previously persisted body
	// scroll slot; comments now flow through that same vertical position.
	controller.externalScroll = s.requirementReaderScroll(reader, false)
	identity := requirementReaderFindIdentity(reader, controller.sourceMode)
	controller.find.set(identity, controller.find.query, requirementFindBlocksForReader(reader, controller.sourceMode))
	s.syncRequirementMarkdownDocument(reader, controller, "body", reader.bodyMarkdown)
	// Keep the aggregated source document bound to the shared position so
	// source mode and existing reader state continue to round-trip. Rendered
	// mode only draws the per-comment documents below.
	s.syncRequirementMarkdownDocument(reader, controller, "comments", reader.commentsMarkdown)
	if !controller.sourceMode && reader.comments != nil {
		for index, comment := range reader.comments.Comments {
			key := requirementCommentStateKey(comment, index)
			s.syncRequirementMarkdownDocument(reader, controller, requirementCommentFindSection(key), reader.commentMarkdown[key])
		}
	}
	return controller
}

type requirementReaderSectionPresentation[T comparable] struct {
	data            T
	loading         bool
	errorText       string
	resourceLoading string
	resourceErrors  map[string]string
}

type requirementReaderPresentation struct {
	body                          requirementReaderSectionPresentation[*application.RequirementContent]
	comments                      requirementReaderSectionPresentation[*application.RequirementComments]
	bodyResources                 []application.RequirementResource
	commentResources              []application.RequirementCommentResource
	mode, findOpen, findTruncated bool
	zoom                          float32
	findNavigation                uint64
	findQuery, findDescription    string
	findCount                     int
}

func (s *app) requirementReaderPresentation(reader *requirementReaderState) requirementReaderPresentation {
	controller := ensureRequirementReaderController(reader)
	var bodyResources []application.RequirementResource
	if reader.body != nil {
		bodyResources = slices.Clone(reader.body.Resources)
	}
	var commentResources []application.RequirementCommentResource
	if reader.comments != nil {
		commentResources = slices.Clone(reader.comments.CommentResources)
	}
	return requirementReaderPresentation{
		body: requirementReaderSectionPresentation[*application.RequirementContent]{
			data: reader.body, loading: reader.bodyLoading, errorText: reader.bodyError,
			resourceLoading: reader.resourceLoading, resourceErrors: maps.Clone(reader.resourceErrors),
		},
		comments: requirementReaderSectionPresentation[*application.RequirementComments]{
			data: reader.comments, loading: reader.commentsLoading, errorText: reader.commentsError,
			resourceLoading: reader.commentResourceLoading, resourceErrors: maps.Clone(reader.commentResourceErrors),
		},
		bodyResources: bodyResources, commentResources: commentResources, mode: controller.sourceMode, zoom: controller.zoom,
		findOpen: controller.findOpen, findCount: len(controller.find.hits), findTruncated: controller.find.truncated,
		findQuery: controller.find.query, findDescription: documentFindStatus(&controller.find), findNavigation: controller.find.navigation,
	}
}

func (s *app) syncActiveRequirementReader() {
	jobs := s.requirementUnit.state.requirementContentJobs
	if jobs == nil || jobs.visible == "" {
		return
	}
	reader := s.requirementUnit.state.requirementReaders[jobs.visible]
	if reader == nil {
		return
	}
	s.observeActiveRequirementReader(reader)
	s.publishRequirementReader(reader)
}

func (s *app) publishRequirementReader(reader *requirementReaderState) {
	if reader.presentation == nil {
		s.prepareRequirementMarkdownReader(reader)
		return
	}
	if !reflect.DeepEqual(reader.presentation.Peek(), s.requirementReaderPresentation(reader)) {
		s.prepareRequirementMarkdownReader(reader)
		reader.presentation.Set(s.requirementReaderPresentation(reader))
	}
}

func (s *app) openRequirementMarkdownFind(reader *requirementReaderState) {
	controller := s.prepareRequirementMarkdownReader(reader)
	if controller == nil {
		return
	}
	controller.findOpen = true
	controller.findDraft = controller.find.query
	controller.findFocusPending = true
	if reader.findInput.Valid() {
		reader.findInput.Focus()
	}
	controller.find.navigate()
	s.publishRequirementReader(reader)
	s.refreshRequirementDesktop()
}

func (s *app) moveRequirementMarkdownFind(reader *requirementReaderState, delta int) {
	controller := s.prepareRequirementMarkdownReader(reader)
	if controller == nil || !controller.findOpen {
		return
	}
	controller.find.move(delta)
	s.publishRequirementReader(reader)
	s.refreshRequirementDesktop()
}

func (s *app) closeRequirementMarkdownFind(reader *requirementReaderState) {
	controller := ensureRequirementReaderController(reader)
	controller.findOpen = false
	controller.findDraft = ""
	controller.findFocusPending = false
	controller.find.close()
	s.publishRequirementReader(reader)
	s.refreshRequirementDesktop()
}

func bindRequirementReaderShortcuts(s *app, reader *requirementReaderState) {
	ui.Shortcut(ui.Ctrl, ui.KeyF, func() { s.openRequirementMarkdownFind(reader) })
	ui.Shortcut(ui.Super, ui.KeyF, func() { s.openRequirementMarkdownFind(reader) })
	ui.Shortcut(0, ui.KeyF3, func() { s.moveRequirementMarkdownFind(reader, 1) })
	ui.Shortcut(ui.Shift, ui.KeyF3, func() { s.moveRequirementMarkdownFind(reader, -1) })
}

func (s *app) renderRequirementMarkdownFindBar(p palette, reader *requirementReaderState, controller *readonlyMarkdownReaderState, key string) {
	f := &controller.find
	draft := ui.NewSignal(controller.findDraft)
	ui.Watch(draft.Get, func(value, _ string) {
		if controller.findDraft == value {
			return
		}
		controller.findDraft = value
		f.set(requirementReaderFindIdentity(reader, controller.sourceMode), value, requirementFindBlocksForReader(reader, controller.sourceMode))
		s.publishRequirementReader(reader)
		s.refreshRequirementDesktop()
	})
	input := ui.TextInput(draft).Placeholder("查找正文和评论").OnSubmit(func() { s.moveRequirementMarkdownFind(reader, 1) }).
		Key(key+"-query").Style(style.Grow(1), style.MinWidth(90), style.MaxWidth(250), style.Height(30), style.Padding(7), style.Background(p.bg), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(6)).
		Label("查找正文和评论").Ref(&reader.findInput).AutoFocus()
	input.OnShortcut(0, ui.KeyEscape, func() { s.closeRequirementMarkdownFind(reader) })
	noResults := func() bool { return reader.presentation.Get().findCount == 0 }
	iconButton(key+"-previous", "chevron-left", "上一个结果 · Shift+F3", p).Disabled(noResults).
		OnClick(func() { s.moveRequirementMarkdownFind(reader, -1) })
	iconButton(key+"-next", "chevron", "下一个结果 · F3", p).Disabled(noResults).
		OnClick(func() { s.moveRequirementMarkdownFind(reader, 1) })
	requirementText(func() string { return reader.presentation.Get().findDescription }, 11, p.muted).Style(style.NoWrap(true))
	ui.Show(func() bool { return reader.presentation.Get().findTruncated }, func() {
		label("仅统计前 10,000 处", 10, p.amber).Style(style.NoWrap(true))
	})
	ui.Spacer()
	iconButton(key+"-close", "close", "关闭查找", p).OnClick(func() { s.closeRequirementMarkdownFind(reader) })
}

// A caller may supply a combined metadata, body and comment refresh action.
func (s *app) renderRequirementReaderActions(p palette, reader *requirementReaderState, extra func(*overflowMenuBuilder)) {
	controller := s.prepareRequirementMarkdownReader(reader)
	if controller == nil {
		return
	}
	home := s.snapshot.Home
	reader.contextMenu = func(_ *ui.Context, native *ui.Menu) {
		if home != s.snapshot.Home || reader.epoch != s.requirementUnit.state.requirementReaderGeneration || s.requirementUnit.state.requirementReaders[requirementReaderKey(reader.taskID, reader.url)] != reader || s.requirementUnit.state.requirementContentJobs != nil && s.requirementUnit.state.requirementContentJobs.visible != requirementReaderKey(reader.taskID, reader.url) {
			return
		}
		native.Separator()
		menu := &overflowMenuBuilder{native: native}
		menu.Item("find", "查找正文和评论 · Ctrl+F").Icon("search").OnChoose(func() { s.openRequirementMarkdownFind(reader) })
		mode := "查看 Markdown 源码"
		if controller.sourceMode {
			mode = "查看 Markdown 预览"
		}
		menu.Item("toggle-markdown-mode", mode).Icon("code").OnChoose(func() {
			controller.sourceMode = !controller.sourceMode
			s.publishRequirementReader(reader)
			s.refreshRequirementDesktop()
		})
		if extra != nil {
			menu.Separator()
			extra(menu)
			return
		}
		menu.Separator()
		menu.Item("refresh-reader", s.requirementRefreshLabel(reader.url)).Icon("refresh").Disabled(s.requirementRefreshing(reader.url)).OnChoose(func() {
			s.startRequirementRefresh(reader.url)
			s.refreshRequirementDesktop()
		})
	}
}

func (s *app) renderRequirementReadonlyMarkdownReader(p palette, reader *requirementReaderState) {
	if reader == nil {
		label("Markdown 预览暂不可用。", 13, p.muted)
		return
	}
	c := ui.Current()
	controller := s.prepareRequirementMarkdownReader(reader)
	if reader.contextMenu == nil {
		s.renderRequirementReaderActions(p, reader, nil)
	}
	if reader.presentation == nil {
		reader.presentation = ui.NewSignalFunc(s.requirementReaderPresentation(reader), func(a, b requirementReaderPresentation) bool {
			return reflect.DeepEqual(a, b)
		})
	}
	view := reader.presentation
	key := requirementReaderControlKey(reader)

	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return view.Get().findOpen }, func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Padding(6, 10), style.Align(style.Center)).Children(func() {
				s.renderRequirementMarkdownFindBar(p, reader, controller, key)
			})
		})
		preview := ui.ScrollView().TrackScroll(readonlyMarkdownReaderScroll(controller, controller.sourceMode)).
			Style(style.Width(style.Fill), style.MinWidth(0), style.Grow(1), style.MinHeight(0),
				style.Padding(18, 26, 32, 26), style.Overflow(func() style.OverflowMode {
					if view.Get().mode {
						return style.ScrollBoth
					}
					return style.Scroll
				}))
		preview.ContextMenu(func(menu *ui.Menu) {
			menu.EditItems()
			if reader.contextMenu != nil {
				reader.contextMenu(c, menu)
			}
		})
		preview.Draw(func(_ *ui.Painter, rect ui.Rect) {
			controller.find.viewport = rect
			if reader.bodyMarkdown != nil && reader.bodyMarkdown.readonlyReader != nil {
				reader.bodyMarkdown.readonlyReader.find.viewport = rect
			}
			if reader.commentsMarkdown != nil && reader.commentsMarkdown.readonlyReader != nil {
				reader.commentsMarkdown.readonlyReader.find.viewport = rect
			}
			for _, state := range reader.commentMarkdown {
				if state != nil && state.readonlyReader != nil {
					state.readonlyReader.find.viewport = rect
				}
			}
		})
		preview.OnScroll(func(event ui.ScrollEvent) bool {
			if event.Mods&ui.Ctrl == 0 || event.DY == 0 {
				return false
			}
			step := float32(-.1)
			if event.DY < 0 {
				step = .1
			}
			controller.zoom = float32(math.Max(.7, math.Min(1.6, math.Round(float64(controller.zoom+step)*10)/10)))
			s.publishRequirementReader(reader)
			s.refreshRequirementDesktop()
			return true
		})
		preview.Children(func() {
			fetching := func() bool {
				state := view.Get()
				return state.body.data == nil && state.comments.data == nil && (state.body.loading || state.comments.loading)
			}
			ui.Show(fetching, func() { label("获取中", 13, p.muted) })
			ui.Show(func() bool {
				body := view.Get().body
				return body.data != nil || body.errorText != "" || (!body.loading && !fetching())
			}, func() { s.mountRequirementMarkdownSection(p, reader, "body") })
			ui.Show(func() bool {
				comments := view.Get().comments
				return comments.data != nil || comments.errorText != "" || domain.ParseFeishuWorkItemLink(reader.url) != nil
			}, func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(28, 0, 14, 0), style.Gap(12)).Label("评论分区").Children(func() {
					ui.Divider()
					ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
						ui.Icon(requirementCommentsIcon).Style(style.Width(15), style.Height(15), style.TextColor(p.muted))
						label("评论", 15, p.text).Style(style.FontWeight(600), style.FontSize(func() float32 { return scaleMarkdownSize(15, view.Get().zoom) }))
						ui.Show(func() bool { return view.Get().comments.data != nil }, func() {
							requirementText(func() string {
								data := view.Get().comments.data
								if data == nil {
									return ""
								}
								return fmt.Sprint(len(data.Comments))
							}, 12, p.muted).Style(style.FontSize(func() float32 { return scaleMarkdownSize(12, view.Get().zoom) }))
						})
						ui.Spacer().Style(style.Grow(1))
						requirementProgressButton(p, "add-requirement-comment-"+reader.url, "添加评论", false).OnClick(func() {
							s.openRequirementCommentComposer(reader)
							s.refreshRequirementDesktop()
						})
					})
				})
				s.mountRequirementMarkdownSection(p, reader, "comments")
			})
		})
	})
}

func (s *app) mountRequirementMarkdownSection(p palette, reader *requirementReaderState, section string) {
	// Keep render updates scoped to the changing document. The pane's scroll,
	// mode/find controls and the other document remain mounted.
	view := reader.presentation
	type renderInput struct {
		section    any
		resources  any
		sourceMode bool
		zoom       float32
	}
	current := ui.NewMemoFunc(func() renderInput {
		state := view.Get()
		input := renderInput{sourceMode: state.mode, zoom: state.zoom}
		if section == "body" {
			input.section, input.resources = state.body, state.bodyResources
		} else {
			input.section, input.resources = state.comments, state.commentResources
		}
		return input
	}, func(a, b renderInput) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() { current.Get(); s.renderRequirementMarkdownSection(p, reader, section) })
}

func (s *app) renderRequirementMarkdownSection(p palette, reader *requirementReaderState, section string) {
	s.renderRequirementSectionStatus(p, reader, section)
	var state *markdownEditorState
	switch section {
	case "body":
		state = reader.bodyMarkdown
		if state == nil {
			switch {
			case reader.bodyLoading:
				// The reader owns a single, shared "获取中" message.
			case reader.bodyError != "":
				return
			default:
				// The section status owns the one missing-content message and retry.
			}
			return
		}
		if state.doc == nil || strings.TrimSpace(state.doc.Source()) == "" {
			label("该工作项没有可读取的正文。", 13, p.muted)
			return
		}
	case "comments":
		controller := ensureRequirementReaderController(reader)
		if !controller.sourceMode {
			if reader.comments == nil || reader.commentsMarkdown == nil {
				return
			}
			s.renderRequirementCommentList(p, reader)
			return
		}
		state = reader.commentsMarkdown
		if state == nil {
			switch {
			case reader.commentsLoading:
				// Comment loading is represented by the reader's shared message.
			case reader.commentsError != "":
				return
			default:
				// Empty comments are hidden until the result or an error is ready.
			}
			return
		}
		if state.doc == nil || reader.comments == nil || len(reader.comments.Comments) == 0 {
			label("暂无评论。", 13, p.muted)
			return
		}
	default:
		return
	}
	local := ensureReadonlyMarkdownReader(state)
	if local.sourceMode {
		renderReadonlyMarkdownSource(ui.Column().Style(style.Width(style.Fill)), p, state, local, 0)
		return
	}
	s.renderMarkdownPreview(p, state)
}

func (state *app) renderRequirementCommentList(theme palette, reader *requirementReaderState) {
	if reader == nil || reader.comments == nil || len(reader.comments.Comments) == 0 {
		label("暂无评论。", 13, theme.muted)
		return
	}
	byID := make(map[string]domain.RequirementComment, len(reader.comments.Comments))
	for _, comment := range reader.comments.Comments {
		byID[comment.ID] = comment
	}
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12)).Children(func() {
		for index, comment := range reader.comments.Comments {
			key := requirementCommentStateKey(comment, index)
			markdownState := reader.commentMarkdown[key]
			if markdownState == nil || markdownState.closed || markdownState.doc == nil {
				continue
			}
			var parentLabel string
			if comment.ParentID != nil {
				parentLabel = "回复 " + firstNonEmpty(byID[*comment.ParentID].AuthorName, *comment.ParentID)
			}
			authorName := firstNonEmpty(comment.AuthorName, comment.AuthorKey, "未知用户")
			ui.Column().Key(requirementReaderControlKey(reader)+"-comment-"+key).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Padding(16), style.Background(theme.soft), style.BorderWidth(1), style.BorderColor(theme.line), style.Radius(12)).Label("评论卡片 " + key).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Label("评论元信息 " + key).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(8), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
						label(authorName, 13, theme.text).Style(style.FontWeight(600), style.MinWidth(0), style.Wrap(true))
						ui.Row().Style(style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
							label(firstNonEmpty(comment.CreatedAt, "时间未知"), 11, theme.muted).Style(style.MinWidth(0), style.Wrap(true))
							if strings.TrimSpace(comment.ID) != "" {
								menuKey := requirementReaderControlKey(reader) + "-comment-more-" + key
								state.overflowMenu(theme, menuKey, "评论操作 "+comment.ID, state.backend == nil, func(menu *overflowMenuBuilder) {
									menu.Item("edit", "编辑").Icon("edit").OnChoose(func() {
										state.openRequirementCommentEditor(reader, comment.ID)
										state.refreshRequirementDesktop()
									})
								})
							}
						})
					})
					if parentLabel != "" {
						label(parentLabel, 11, theme.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true))
					}
				})
				ui.Divider().Style(style.Width(style.Fill), style.Height(1), style.Background(theme.line), style.Margin(0, 0, 4, 0)).Label("评论头部分隔线 " + key)
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(3)).Label("评论正文 " + authorName).Children(func() {
					state.renderMarkdownPreview(theme, markdownState)
				})
				for _, resource := range reader.comments.CommentResources {
					if resource.CommentID != comment.ID || resource.Path != "" {
						continue
					}
					resourceKey := commentResourceKey(resource)
					failure := firstNonEmpty(reader.commentResourceErrors[resourceKey], resource.Error)
					if failure == "" {
						continue
					}
					ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
						label("图片加载失败", 11, theme.amber).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(failure)
						disabled := reader.commentsLoading || reader.commentResourceLoading != ""
						iconButtonDisabled(requirementReaderControlKey(reader)+"-retry-comment-image-"+resourceKey, "refresh", "重试评论图片", theme, disabled).OnClick(func() {
							state.requestRequirementCommentResource(reader, resource, true)
							state.refreshRequirementDesktop()
						})
					})
				}
			})
		}
	})
}

func (s *app) renderRequirementSectionStatus(p palette, reader *requirementReaderState, section string) {
	if reader == nil {
		return
	}
	var messages []string
	var retry, loading bool
	switch section {
	case "body":
		body := reader.body
		if reader.bodyError != "" {
			if body != nil {
				messages = append(messages, "正文刷新失败，已保留当前内容："+reader.bodyError)
			} else {
				messages = append(messages, "正文读取失败："+reader.bodyError)
			}
			retry = true
		}
		if body != nil {
			if body.CacheError != "" {
				messages = append(messages, "正文缓存失败："+body.CacheError)
				retry = true
			}
			missing := 0
			for _, resource := range body.Resources {
				if resource.Path != "" {
					continue
				}
				missing++
				failure := firstNonEmpty(reader.resourceErrors[resource.URL], resource.Error)
				if failure != "" {
					messages = append(messages, "图片缓存失败："+failure)
					retry = true
				}
			}
			if missing > 0 && reader.resourceLoading == "" && !retry {
				messages = append(messages, fmt.Sprintf("%d 张需求图片尚未缓存。", missing))
				retry = true
			}
		}
		if reader.resourceLoading != "" {
			loading = true
		}
		loading = loading || reader.bodyLoading
		if body == nil && reader.bodyError == "" && !reader.bodyLoading {
			messages = append(messages, "正文尚未读取。")
			retry = true
		}
	case "comments":
		comments := reader.comments
		if reader.commentsError != "" {
			if comments != nil {
				messages = append(messages, "评论刷新失败，已保留当前内容："+reader.commentsError)
			} else {
				messages = append(messages, "评论读取失败："+reader.commentsError)
			}
			retry = true
		}
		if comments != nil {
			if comments.CacheError != "" {
				messages = append(messages, "评论缓存失败："+comments.CacheError)
				retry = true
			}
			messages = append(messages, comments.Warnings...)
		}
		loading = reader.commentsLoading
		if comments == nil && reader.commentsError == "" && !reader.commentsLoading {
			messages = append(messages, "评论尚未读取。")
			retry = true
		}
	default:
		return
	}
	if len(messages) == 0 {
		return
	}
	color := p.muted
	if retry {
		color = p.amber
		if section == "body" && reader.body == nil || section == "comments" && reader.comments == nil {
			color = p.danger
		}
	}
	key := requirementReaderControlKey(reader) + "-retry-" + section
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		label(strings.Join(messages, "\n"), 12, color).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
		if retry {
			iconButtonDisabled(key, "refresh", "重试"+map[string]string{"body": "正文", "comments": "评论"}[section], p, loading).OnClick(func() {
				s.requestRequirementContent(reader, section == "comments", true)
				s.refreshRequirementDesktop()
			})
		}
	})
}
