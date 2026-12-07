package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type materialsPickerState struct {
	quickOpen     bool
	quickQuery    string
	quickSelected int

	searchOpen       bool
	searchQuery      string
	searchResult     *documents.SearchResult
	searchProgress   documents.MaterialsSearchProgress
	searchLoading    bool
	searchError      string
	searchStopped    bool
	searchFailures   bool
	searchSelected   int
	searchCancel     context.CancelFunc
	searchDebounce   *time.Timer
	searchGeneration uint64
	searchTaskID     string

	pendingHit     *documents.SearchHit
	pendingHitTask string
	pendingHitPath string

	sourcePreviewPath   string
	sourcePreviewHit    *documents.SearchHit
	sourcePreviewReveal bool
}

func (s *materialsController) ensureMaterialsPickerState() *materialsPickerState {
	if s.state.materialsPicker == nil {
		s.state.materialsPicker = &materialsPickerState{}
	}
	return s.state.materialsPicker
}

func (s *materialsController) openMaterialsQuickPicker() {
	state := s.ensureMaterialsPickerState()
	state.quickQuery = ""
	state.quickSelected = 0
	state.quickOpen = true
}

func (s *app) openMaterialsFullTextSearch() {
	state := s.materialsUnit.ensureMaterialsPickerState()
	s.materialsUnit.cancelMaterialsSearchRun(state)
	state.searchGeneration++
	state.searchOpen = true
	state.searchQuery = ""
	state.searchResult = nil
	state.searchProgress = documents.MaterialsSearchProgress{}
	state.searchLoading = false
	state.searchError = ""
	state.searchStopped = false
	state.searchFailures = false
	state.searchSelected = 0
	state.searchTaskID = s.taskUnit.currentTask().id
}

func (s *materialsController) cancelMaterialsSearch() {
	state := s.state.materialsPicker
	if state == nil {
		return
	}
	s.cancelMaterialsSearchRun(state)
	state.searchGeneration++
	state.quickOpen = false
	state.searchOpen = false
	state.searchResult = nil
	state.pendingHit = nil
	state.pendingHitTask = ""
	state.pendingHitPath = ""
	state.sourcePreviewPath = ""
	state.sourcePreviewHit = nil
	state.sourcePreviewReveal = false
}

func (s *app) materialsSearchSourcePreviewActive() bool {
	state := s.materialsUnit.state.materialsPicker
	return state != nil && state.sourcePreviewHit != nil && state.sourcePreviewPath != "" &&
		filepath.Clean(state.sourcePreviewPath) == filepath.Clean(s.materialsUnit.state.documentPath) && s.materialsUnit.state.documentKind != "pdf"
}

func (s *app) materialsSearchSourcePreviewHit() (documents.SearchHit, bool) {
	if !s.materialsSearchSourcePreviewActive() {
		return documents.SearchHit{}, false
	}
	return *s.materialsUnit.state.materialsPicker.sourcePreviewHit, true
}

func (s *materialsController) closeMaterialsSearchSourcePreview() {
	state := s.state.materialsPicker
	if state == nil {
		return
	}
	state.sourcePreviewPath = ""
	state.sourcePreviewHit = nil
	state.sourcePreviewReveal = false
}

func (s *materialsController) cancelMaterialsSearchRun(state *materialsPickerState) {
	if state.searchDebounce != nil {
		state.searchDebounce.Stop()
		state.searchDebounce = nil
	}
	if state.searchCancel != nil {
		state.searchCancel()
		state.searchCancel = nil
	}
	state.searchLoading = false
}

func (s *app) closeMaterialsFullTextSearch(stopped bool) {
	state := s.materialsUnit.ensureMaterialsPickerState()
	s.materialsUnit.cancelMaterialsSearchRun(state)
	state.searchGeneration++
	state.searchOpen = false
	state.searchStopped = stopped
}

func (s *app) queueMaterialsSearch() {
	state := s.materialsUnit.ensureMaterialsPickerState()
	s.materialsUnit.cancelMaterialsSearchRun(state)
	state.searchGeneration++
	generation := state.searchGeneration
	state.searchTaskID = s.taskUnit.currentTask().id
	state.searchResult = nil
	state.searchProgress = documents.MaterialsSearchProgress{}
	state.searchError = ""
	state.searchStopped = false
	state.searchSelected = 0
	query, taskID := state.searchQuery, state.searchTaskID
	if query == "" {
		return
	}
	state.searchLoading = true
	state.searchDebounce = time.AfterFunc(180*time.Millisecond, func() {
		win := s.win
		if win == nil || win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			current := s.materialsUnit.state.materialsPicker
			if current != state || state.searchGeneration != generation || !state.searchOpen || s.taskUnit.currentTask().id != taskID {
				return
			}
			state.searchDebounce = nil
			ctx, cancel := context.WithCancel(context.Background())
			state.searchCancel = cancel
			go s.runMaterialsSearch(ctx, state, generation, taskID, query)
		})
	})
}

func (s *app) runMaterialsSearch(ctx context.Context, state *materialsPickerState, generation uint64, taskID, query string) {
	identity := materialsSearchDeliveryIdentity{state: state, generation: generation, taskID: taskID}
	currentSearch := func() bool {
		return identity.current(ctx, s.materialsUnit.state.materialsPicker, s.taskUnit.currentTask().id, s.win == nil || s.win.IsDestroyed())
	}
	delivery := newMaterialsSearchProgressDelivery(ctx, func(callback func()) bool {
		win := s.win
		if win == nil || win.IsDestroyed() {
			return false
		}
		s.postDesktop(win, callback)
		return true
	}, func(progress documents.MaterialsSearchProgress) {
		if currentSearch() {
			state.searchProgress = progress
		}
	})
	ctx = documents.WithMaterialsSearchProgress(ctx, delivery.progress)
	var result application.ActionResult
	err := s.acquireBackend(ctx)
	if err == nil {
		if s.backend == nil {
			err = errors.New("应用后端不可用")
		} else {
			result, err = s.backend.Dispatch(ctx, application.Action{
				Kind: "document.search", TaskID: taskID,
				Payload: map[string]any{"query": query},
			})
		}
		s.releaseBackend()
	}
	delivery.finish(func(progress documents.MaterialsSearchProgress) {
		if !currentSearch() {
			return
		}
		state.searchProgress = progress
		state.searchCancel = nil
		state.searchLoading = false
		if err != nil {
			state.searchError = err.Error()
			return
		}
		raw, marshalErr := json.Marshal(result.Data)
		var searchResult documents.SearchResult
		decodeErr := marshalErr
		if decodeErr == nil {
			decodeErr = json.Unmarshal(raw, &searchResult)
		}
		if decodeErr != nil {
			state.searchError = "全文搜索结果格式错误：" + decodeErr.Error()
			return
		}
		state.searchResult = &searchResult
		state.searchProgress = documents.MaterialsSearchProgress{CompletedFiles: searchResult.SearchedFiles + searchResult.SkippedFiles, TotalFiles: searchResult.TotalFiles}
		state.searchSelected = 0
	})
}

func (s *app) stopMaterialsSearch() {
	state := s.materialsUnit.ensureMaterialsPickerState()
	if state.searchCancel != nil {
		state.searchCancel()
		state.searchCancel = nil
	}
	if state.searchDebounce != nil {
		state.searchDebounce.Stop()
		state.searchDebounce = nil
	}
	state.searchGeneration++
	state.searchLoading = false
	state.searchStopped = true
}

func (s *app) materialQuickPickerDialog(p palette) {
	c := ui.Current()
	state := s.materialsUnit.ensureMaterialsPickerState()
	changes := s.desktopState().changes
	open := ui.NewSignal(state.quickOpen)
	ui.Watch(func() bool { changes.Get(); return state.quickOpen }, func(value, _ bool) { open.Set(value) })
	ui.Watch(open.Get, func(value, _ bool) {
		if !value {
			state.quickOpen = false
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		styleMaterialsPickerPanel(c, backdrop, panel, p, "materials-quick-picker", 360, 560, 500)
		query := ui.NewSignal(state.quickQuery)
		selected := ui.NewSignal(state.quickSelected)
		update := func() {
			state.quickSelected = 0
			state.quickQuery = query.Peek()
			selected.Set(0)
		}
		move := func(delta int) {
			s.moveQuickPickerSelection(state, delta)
			selected.Set(state.quickSelected)
		}
		choose := s.completeMaterialsAction(func() { s.openSelectedQuickPickerEntry(state) })
		panel.OnShortcut(0, ui.KeyDown, func() { move(1) }).
			OnShortcut(0, ui.KeyUp, func() { move(-1) }).
			OnShortcut(0, ui.KeyEnter, choose)
		panel.Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				label("快速打开文件", 16, p.text).Style(style.FontWeight(600), style.Grow(1))
				action("materials-quick-picker-close", "close", "关闭快速打开", p, false).OnClick(func() { open.Set(false) })
			})
			ui.TextInput(query).Placeholder("输入文件名或路径").OnChange(update).OnSubmit(choose).
				Key("materials-quick-picker-query").Style(style.Width(style.Fill), style.Height(38)).AutoFocus()
			type match struct {
				index int
				item  quickPickerEntry
			}
			matches := ui.NewMemoFunc(func() []match {
				changes.Get()
				entries := s.materialQuickPickerMatches(query.Get())
				result := make([]match, len(entries))
				for i, item := range entries {
					result[i] = match{i, item}
				}
				return result
			}, slices.Equal)
			ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MaxHeight(340), style.Gap(3),
				style.MinHeight(func() style.Length { return style.Px(min(160, max(0, c.Size().Get().Height-144))) }),
			).Children(func() {
				ui.Show(func() bool { return len(matches.Get()) == 0 }, func() {
					ui.Text(func() string {
						changes.Get()
						if !s.materialsUnit.state.documentsLoaded {
							return "正在读取任务资料目录…"
						}
						return "没有匹配的文件"
					}).Style(style.FontSize(12), style.TextColor(p.muted), style.Padding(8))
				})
				ui.For(matches, func(item match) string { return item.item.path }, func(result match) {
					item, index := result.item, result.index
					row := materialsPickerRow(p, fmt.Sprintf("materials-quick-entry-%d", index), item.relative, selected, index)
					row.Children(func() {
						label(item.name, 12, p.text).Style(style.FontWeight(500), style.SingleLine(true))
						if item.relative != item.name {
							label(item.relative, 10, p.muted).Style(style.SingleLine(true))
						}
					}).OnClick(s.completeMaterialsAction(func() {
						state.quickSelected = index
						selected.Set(index)
						s.selectQuickPickerEntry(item)
					}))
				})
			})
			label("↑ ↓ 选择 · Enter 打开 · Esc 关闭", 10, p.muted)
		})
	})
}

func styleMaterialsPickerPanel(c *ui.Context, backdrop, panel ui.Element, p palette, key string, minWidth, maxWidth, maxHeight float32) {
	size := c.Size()
	backdrop.Style(style.Background(style.RGBA(0, 0, 0, .34)))
	panel.Key(key).Style(
		style.Width(func() style.Length {
			width := size.Get().Width
			return style.Px(max(1, min(width-32, max(minWidth, min(maxWidth, width-64)))))
		}),
		style.MaxHeight(func() style.Length { return style.Px(max(1, min(maxHeight, size.Get().Height-32))) }),
		style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
	)
}

func materialsPickerRow(p palette, key, text string, selected *ui.Signal[int], index int) ui.Element {
	active := func() bool { return index == selected.Get() }
	row := ui.ButtonBase().Key(key).Label(text).Style(
		style.Direction(style.Vertical), style.Width(style.Fill), style.Padding(8, 10),
		style.Gap(3), style.Radius(7), style.Hover(style.Background(p.soft)),
		style.When(active, style.Background(p.selected)),
	)
	ui.Watch(active, func(value, _ bool) {
		if value {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	return row
}

func (s *app) materialQuickPickerMatches(query string) []quickPickerEntry {
	return s.materialsDocumentProjection().quickMatches(query)
}

func (s *app) moveQuickPickerSelection(state *materialsPickerState, delta int) {
	if state == nil {
		return
	}
	matches := s.materialQuickPickerMatches(state.quickQuery)
	if len(matches) == 0 {
		state.quickSelected = 0
		return
	}
	state.quickSelected = max(0, min(len(matches)-1, state.quickSelected+delta))
}

func (s *app) openSelectedQuickPickerEntry(state *materialsPickerState) {
	if state == nil {
		return
	}
	matches := s.materialQuickPickerMatches(state.quickQuery)
	if state.quickSelected >= 0 && state.quickSelected < len(matches) {
		s.selectQuickPickerEntry(matches[state.quickSelected])
	}
}

func (s *app) selectQuickPickerEntry(item quickPickerEntry) {
	if s.materialsFileReadBlocked() {
		return
	}
	state := s.materialsUnit.ensureMaterialsPickerState()
	state.quickOpen = false
	s.selectMaterialsPath(item.path)
}

func (s *app) materialFullTextSearchDialog(p palette) {
	c := ui.Current()
	state := s.materialsUnit.ensureMaterialsPickerState()
	changes := s.desktopState().changes
	open := ui.NewSignal(state.searchOpen)
	ui.Watch(func() bool { changes.Get(); return state.searchOpen }, func(value, _ bool) { open.Set(value) })
	ui.Watch(open.Get, func(value, _ bool) {
		if !value && state.searchOpen {
			s.closeMaterialsFullTextSearch(false)
			s.refreshDesktop()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		styleMaterialsPickerPanel(c, backdrop, panel, p, "materials-full-text-search", 400, 720, 640)
		query := ui.NewSignal(state.searchQuery)
		selected := ui.NewSignal(state.searchSelected)
		ui.Watch(func() int { changes.Get(); return state.searchSelected }, func(index, _ int) { selected.Set(index) })
		move := func(delta int) {
			s.moveMaterialsSearchSelection(state, delta)
			selected.Set(state.searchSelected)
		}
		choose := s.completeMaterialsAction(func() { s.openSelectedMaterialsSearchHit(state) })
		panel.OnShortcut(0, ui.KeyDown, func() { move(1) }).
			OnShortcut(0, ui.KeyUp, func() { move(-1) }).
			OnShortcut(0, ui.KeyEnter, choose)
		panel.Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				label("搜索任务资料", 16, p.text).Style(style.FontWeight(600), style.Grow(1))
				action("materials-full-text-search-close", "close", "关闭全文搜索", p, false).OnClick(func() { open.Set(false) })
			})
			ui.TextInput(query).Placeholder("搜索当前任务的全部资料").
				OnChange(s.completeMaterialsAction(func() {
					state.searchQuery = query.Peek()
					s.queueMaterialsSearch()
					selected.Set(0)
				})).
				OnSubmit(choose).Key("materials-full-text-search-query").
				Style(style.Width(style.Fill), style.Height(38)).AutoFocus()
			ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MaxHeight(430), style.Gap(8),
				style.MinHeight(func() style.Length { return style.Px(min(180, max(0, c.Size().Get().Height-170))) }),
			).Children(func() {
				s.materialsSearchContent(p, state, selected)
			})
			ui.Divider()
			label("↑ ↓ 选择 · Enter 打开位置 · Esc 关闭", 10, p.muted)
		})
	})
}

// Changes to progress text and selection leave the mounted search controls in place.
func (s *app) materialsSearchContent(p palette, state *materialsPickerState, selected *ui.Signal[int]) {
	changes := s.desktopState().changes
	type presentation struct {
		empty, loading, stopped bool
		failure                 string
		result                  *documents.SearchResult
	}
	retry := s.completeMaterialsAction(s.queueMaterialsSearch)
	ui.DynamicOn(func() presentation {
		changes.Get()
		return presentation{state.searchQuery == "", state.searchLoading, state.searchStopped, state.searchError, state.searchResult}
	}, func(view presentation) {
		switch {
		case view.empty:
			ui.Column().Style(style.Gap(5)).Children(func() {
				label("输入文字，查找当前任务的任务资料", 12, p.text)
				label("支持文本、代码和 PDF · 按原文匹配，忽略大小写", 11, p.muted)
			})
		case view.loading:
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				ui.Text(func() string {
					changes.Get()
					progress := state.searchProgress
					if progress.TotalFiles <= 0 {
						return "正在准备搜索…"
					}
					return fmt.Sprintf("正在搜索 %d / %d 个文件…", progress.CompletedFiles, progress.TotalFiles)
				}).Style(style.FontSize(12), style.TextColor(p.text))
				ui.Text(func() string {
					changes.Get()
					if state.searchProgress.CurrentPath == nil {
						return ""
					}
					return *state.searchProgress.CurrentPath
				}).Style(style.FontSize(10), style.TextColor(p.muted), style.Wrap(true))
				action("materials-search-stop", "close", "停止搜索", p, false).OnClick(s.completeMaterialsAction(s.stopMaterialsSearch))
			})
		case view.failure != "":
			ui.Column().Style(style.Gap(8)).Children(func() {
				label("无法搜索任务资料", 12, p.amber).Style(style.FontWeight(600))
				label(view.failure, 11, p.muted).Style(style.Wrap(true))
				action("materials-search-retry", "refresh", "重试搜索", p, false).OnClick(retry)
			})
		case view.stopped:
			ui.Column().Style(style.Gap(8)).Children(func() {
				label("搜索已停止", 12, p.text)
				label("修改搜索文字，或重新搜索。", 11, p.muted)
				action("materials-search-retry", "refresh", "重新搜索", p, false).OnClick(retry)
			})
		case view.result != nil:
			s.materialsSearchResults(p, view.result, state, selected)
		default:
			label("正在准备搜索…", 12, p.muted)
		}
	})
}

func (s *app) materialsSearchResults(p palette, result *documents.SearchResult, state *materialsPickerState, selected *ui.Signal[int]) {
	if len(result.Hits) == 0 {
		ui.Column().Style(style.Gap(6)).Children(func() {
			switch {
			case result.SearchedFiles == 0 && result.FailureCount > 0:
				label("资料读取失败", 12, p.amber).Style(style.FontWeight(600))
				label("可搜索的资料均未读取成功。查看跳过原因后重试。", 11, p.muted).Style(style.Wrap(true))
			case result.TotalFiles == 0:
				label("此目录没有可搜索的文本、代码或 PDF 文件。", 12, p.muted).Style(style.Wrap(true))
			default:
				label(fmt.Sprintf("已搜索 %d 个文件，没有找到匹配内容。试试更短的文字。", result.SearchedFiles), 12, p.muted).Style(style.Wrap(true))
			}
		})
	} else {
		files := map[string]bool{}
		for _, hit := range result.Hits {
			files[hit.RelativePath] = true
		}
		prefix := ""
		if result.Truncated {
			prefix = "前 "
		}
		label(fmt.Sprintf("%s%d 处匹配 · %d 个文件", prefix, len(result.Hits), len(files)), 10, p.muted)
		ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(2)).Children(func() {
			for index, hit := range result.Hits {
				row := materialsPickerRow(p, fmt.Sprintf("materials-search-result-%d", index), hit.RelativePath, selected, index)
				row.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						label(hit.FileName, 12, p.text).Style(style.FontWeight(500), style.Grow(1), style.SingleLine(true))
						label(searchHitLocation(hit), 10, p.muted).Style(style.NoWrap(true))
					})
					if hit.RelativePath != hit.FileName {
						label(hit.RelativePath, 10, p.muted).Style(style.SingleLine(true))
					}
					renderSearchSnippet(p, hit)
				}).OnClick(s.completeMaterialsAction(func() {
					state.searchSelected = index
					selected.Set(index)
					s.selectMaterialsSearchHit(hit)
				}))
			}
		})
	}
	if result.Truncated {
		label("已达到本次搜索上限。输入更具体的文字后继续查找。", 10, p.muted).Style(style.Wrap(true))
	}
	if result.FailureCount > 0 {
		failures := ui.NewSignal(state.searchFailures)
		ui.DynamicOn(failures.Get, func(show bool) {
			text := fmt.Sprintf("%d 项未能搜索 · %s原因", result.FailureCount, map[bool]string{true: "收起", false: "查看"}[show])
			action("materials-search-failures", "chevron", text, p, show).OnClick(func() {
				state.searchFailures = !show
				failures.Set(!show)
			})
		})
		ui.Show(failures, func() {
			ui.ScrollView().Style(style.Height(116), style.Gap(3)).Children(func() {
				for _, failure := range result.Failures {
					path := firstNonEmpty(failure.RelativePath, "资料目录")
					label(path+"："+failure.Message, 10, p.amber).Style(style.Wrap(true))
				}
			})
		})
		if result.SearchedFiles == 0 {
			action("materials-search-failures-retry", "refresh", "重试搜索", p, false).OnClick(s.completeMaterialsAction(s.queueMaterialsSearch))
		}
	}
}

func (s *app) moveMaterialsSearchSelection(state *materialsPickerState, delta int) {
	if state == nil || state.searchResult == nil || len(state.searchResult.Hits) == 0 {
		return
	}
	state.searchSelected = max(0, min(len(state.searchResult.Hits)-1, state.searchSelected+delta))
}

func (s *app) openSelectedMaterialsSearchHit(state *materialsPickerState) {
	if state == nil || state.searchResult == nil || state.searchSelected < 0 || state.searchSelected >= len(state.searchResult.Hits) {
		return
	}
	s.selectMaterialsSearchHit(state.searchResult.Hits[state.searchSelected])
}

func (s *app) selectMaterialsSearchHit(hit documents.SearchHit) {
	state := s.materialsUnit.ensureMaterialsPickerState()
	task := s.taskUnit.currentTask()
	if task.id == "" || task.id != state.searchTaskID || task.materialsPath == "" || s.materialsFileReadBlocked() {
		return
	}
	relative := filepath.FromSlash(hit.RelativePath)
	path := filepath.Clean(filepath.Join(task.materialsPath, relative))
	root, err := filepath.Abs(task.materialsPath)
	if err != nil {
		state.searchError = err.Error()
		return
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		state.searchError = "搜索结果路径超出当前任务资料目录。"
		return
	}
	// Selection changes documentPath before its asynchronous read succeeds.
	alreadyLoaded := path == s.materialsUnit.state.documentPath && !s.materialsUnit.state.documentReadPending &&
		(s.materialsUnit.state.documentContent != "" || s.materialsUnit.state.documentHash != "" || s.materialsUnit.state.documentKind == "pdf" && s.materialsUnit.state.nativeMedia != nil && s.materialsUnit.state.nativeMedia.path == path)
	copyHit := hit
	state.pendingHit = &copyHit
	state.pendingHitTask = task.id
	state.pendingHitPath = path
	s.closeMaterialsFullTextSearch(false)
	s.materialsUnit.state.documentFindOpen = true
	s.materialsUnit.state.documentSearch = hit.Query
	s.selectMaterialsPath(path)
	if alreadyLoaded {
		s.applyPendingMaterialsSearchHit(application.Action{Kind: "document.read", TaskID: task.id, Path: path}, application.ActionResult{Path: path, Data: map[string]any{"kind": s.materialsUnit.state.documentKind}})
		return
	}
	s.selectDocument(path)
}

// applyPendingMaterialsSearchHit is called after the regular, root-validated
// document.read result has opened the selected material in the native viewer.
func (s *app) applyPendingMaterialsSearchHit(action application.Action, result application.ActionResult) {
	state := s.materialsUnit.state.materialsPicker
	if state == nil || state.pendingHit == nil || action.Kind != "document.read" ||
		action.TaskID != state.pendingHitTask || s.taskUnit.currentTask().id != state.pendingHitTask {
		return
	}
	path := result.Path
	if path == "" {
		path = action.Path
	}
	if filepath.Clean(path) != filepath.Clean(state.pendingHitPath) || filepath.Clean(s.materialsUnit.state.documentPath) != filepath.Clean(state.pendingHitPath) {
		return
	}
	if err := s.captureMarkdownEditorInput(s.materialsUnit.state.markdown); err != nil {
		s.lastError = err.Error()
		return
	}
	hit := *state.pendingHit
	state.pendingHit = nil
	state.pendingHitTask = ""
	state.pendingHitPath = ""
	s.materialsUnit.state.documentSearch = hit.Query
	s.materialsUnit.state.documentFindOpen = false
	if s.materialsUnit.state.documentKind != "pdf" || s.materialsUnit.state.nativeMedia == nil || s.materialsUnit.state.nativeMedia.path != path {
		state.sourcePreviewPath = path
		state.sourcePreviewHit = &hit
		state.sourcePreviewReveal = true
		s.materialsUnit.state.documentEditing = false
		return
	}
	state.sourcePreviewPath = ""
	state.sourcePreviewHit = nil
	state.sourcePreviewReveal = false
	m := s.materialsUnit.state.nativeMedia
	defer m.publish()
	m.showPDFText = true
	m.search = hit.Query
	if hit.PageIndex != nil {
		s.navigatePDFPage(m, *hit.PageIndex)
	}
	s.requestMaterialsPDFHit(m, hit)
}

func utf16ToRuneOffset(value string, offset int) int {
	if offset <= 0 {
		return 0
	}
	runes := []rune(value)
	units := 0
	for index, current := range runes {
		units += len(utf16.Encode([]rune{current}))
		if units >= offset {
			return index + 1
		}
	}
	return len(runes)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func searchHitLocation(hit documents.SearchHit) string {
	if hit.PageIndex != nil {
		return fmt.Sprintf("第 %d 页", *hit.PageIndex+1)
	}
	if hit.Line != nil {
		return fmt.Sprintf("第 %d 行", *hit.Line)
	}
	return "资料"
}

func renderSearchSnippet(p palette, hit documents.SearchHit) {
	runes := []rune(hit.Snippet)
	start := utf16ToRuneStart(hit.Snippet, hit.SnippetMatchStart)
	end := utf16ToRuneStart(hit.Snippet, hit.SnippetMatchEnd)
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(runes) {
		end = len(runes)
	}
	spans := make([]ui.Span, 0, 3)
	if start > 0 {
		spans = append(spans, ui.Span{Text: string(runes[:start])})
	}
	if end > start {
		spans = append(spans, ui.Span{Text: string(runes[start:end]), Style: style.Of(style.TextColor(p.blue), style.FontWeight(600), style.Background(p.selected))})
	}
	if end < len(runes) {
		spans = append(spans, ui.Span{Text: string(runes[end:])})
	}
	ui.Spans(spans).Style(style.FontSize(11), style.TextColor(p.muted), style.Wrap(true))
}

func utf16ToRuneStart(value string, offset int) int {
	if offset <= 0 {
		return 0
	}
	units := 0
	for index, current := range []rune(value) {
		width := len(utf16.Encode([]rune{current}))
		if units+width > offset {
			return index
		}
		units += width
		if units >= offset {
			return index + 1
		}
	}
	return len([]rune(value))
}

// renderMaterialsSearchSourcePreview shows the raw read-only source for the
// selected full-text result, matching the Kotlin reader's SOURCE mode. The
// active occurrence is selected so MyGO scrolls it into view; TextRanges
// styles the other occurrences in the file.
func (s *app) renderMaterialsSearchSourcePreview(p palette) bool {
	state := s.materialsUnit.state.materialsPicker
	if state == nil || state.sourcePreviewHit == nil || state.sourcePreviewPath == "" ||
		filepath.Clean(state.sourcePreviewPath) != filepath.Clean(s.materialsUnit.state.documentPath) || s.materialsUnit.state.documentKind == "pdf" {
		return false
	}
	hit := *state.sourcePreviewHit
	content := s.materialsUnit.state.documentContent
	field := ui.TextArea(ui.NewSignal(content)).ReadOnly(true).TextRanges(materialsSearchTextRanges(content, hit.Query, p.blue))
	field.Key("materials-search-source-"+state.sourcePreviewPath).
		Style(style.Width(style.Fill), style.Height(560), style.Padding(14), style.Font("Consolas"), style.FontSize(13), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8))
	if state.sourcePreviewReveal {
		start := utf16OffsetToRune(content, hit.Offset)
		end := utf16OffsetToRune(content, hit.Offset+len(utf16.Encode([]rune(hit.Query))))
		field.AutoFocus()
		field.SetTextSelection(start, end)
		state.sourcePreviewReveal = false
	}
	return true
}

func materialsSearchTextRanges(text, query string, color style.Color) []ui.TextRange {
	textRunes, queryRunes := []rune(text), []rune(query)
	if len(queryRunes) == 0 || len(textRunes) < len(queryRunes) {
		return nil
	}
	folded := make([]rune, len(queryRunes))
	for i, r := range queryRunes {
		folded[i] = materialsFoldRune(r)
	}
	prefix := make([]int, len(folded))
	for i, matched := 1, 0; i < len(folded); i++ {
		for matched > 0 && folded[i] != folded[matched] {
			matched = prefix[matched-1]
		}
		if folded[i] == folded[matched] {
			matched++
		}
		prefix[i] = matched
	}
	ranges := make([]ui.TextRange, 0, min(64, len(textRunes)/max(1, len(queryRunes))))
	matched := 0
	for index, r := range textRunes {
		current := materialsFoldRune(r)
		for matched > 0 && current != folded[matched] {
			matched = prefix[matched-1]
		}
		if current == folded[matched] {
			matched++
		}
		if matched == len(folded) {
			start := index + 1 - len(folded)
			ranges = append(ranges, ui.TextRange{Start: start, End: index + 1, Color: color, Weight: 600})
			matched = 0 // Match Source's non-overlapping find results.
			if len(ranges) >= 10_000 {
				break
			}
		}
	}
	return ranges
}

func materialsFoldRune(value rune) rune {
	minimum := value
	for next := unicode.SimpleFold(value); next != value; next = unicode.SimpleFold(next) {
		if next < minimum {
			minimum = next
		}
	}
	return minimum
}
