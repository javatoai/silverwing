package desktop

import (
	"fmt"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

func (s *app) renderTaskFiles(p palette) {
	presentation := s.taskFilesPresentation()
	if presentation.Peek() == nil {
		ui.Current().Post(s.syncTaskFilesView)
	}
	ui.DynamicOn(presentation.Get, func(view *taskFilesView) {
		if view == nil {
			label("当前任务没有可读取的工作目录。", 13, p.muted).Style(style.Padding(18), style.Wrap(true))
			return
		}
		root := ui.Column().Key(view.identity.documentID("")).Style(
			style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0),
		)
		// Keep the focused read-only view from invoking another page's editor save.
		root.OnShortcut(ui.Ctrl, ui.KeyS, func() {}).OnShortcut(ui.Super, ui.KeyS, func() {})
		root.Children(func() {
			split := ui.Split(view.treeWidth, func() {
				s.renderTaskFilesSidebar(p, view)
			}, func() {
				s.renderTaskFilesDocument(p, view)
			}).Limits(ui.SplitLimits{FirstMin: 160, SecondMin: 280})
			split.Key("task-files-split").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
		})
	})
}

func (view *taskFilesView) renderMessage(text func() string, color style.Color, size, padding float32) {
	ui.Show(func() bool {
		view.observe()
		return text() != ""
	}, func() {
		ui.Text(func() string { view.observe(); return text() }).Style(
			style.FontSize(size), style.TextColor(color), style.Padding(padding, 10), style.Wrap(true),
		)
	})
}

func (s *app) renderTaskFilesSidebar(p palette, view *taskFilesView) {
	query := ui.NewSignal(view.query)
	ui.Watch(func() string { view.observe(); return view.query }, func(value, _ string) { query.Set(value) })
	search := func() {
		s.requestTaskFilesSearch(view)
		view.publish()
	}
	ui.Column().Key("task-files-sidebar").Style(style.Width(style.Fill), style.Height(style.Fill),
		style.MinWidth(0), style.MinHeight(0), style.Background(p.side),
	).Children(func() {
		ui.Row().Key("task-files-toolbar").Style(style.Height(36), style.Width(style.Fill), style.Padding(0, 8), style.Gap(4), style.Align(style.Center)).Children(func() {
			ui.Box().Key("task-files-query-field").Style(style.Height(30), style.Grow(1), style.MinWidth(0)).Children(func() {
				input := ui.TextInput(query).Placeholder("文件名或相对路径")
				input.Key("task-files-query").Label("搜索文件名或相对路径").Style(
					style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Padding(0, 28, 0, 8),
				)
				input.OnChange(func() {
					view.query = query.Peek()
					s.changeTaskFilesSearchQuery(view)
					view.publish()
				}).OnSubmit(search)
				input.OnShortcut(0, ui.KeyEscape, func() {
					s.cancelTaskFilesSearch(view)
					view.publish()
				})
				miniButton(p, "task-files-search", "search", "搜索任务文件", false).Style(style.Position(style.Absolute),
					style.Right(1), style.Top(1), style.Width(24), style.Height(28),
				).OnClick(search)
			})
			miniButton(p, "task-files-refresh", "refresh", "刷新任务文件", false).Style(style.Width(24)).OnClick(func() {
				s.refreshTaskFiles(view)
			})
			miniButton(p, "task-files-root-menu", "more", "工作目录操作", false).Style(style.Width(24)).Menu(func(menu *ui.Menu) {
				s.taskFilesPathMenu(menu, view, "", nil)
			})
		})
		view.renderMessage(func() string { return view.operationError }, p.amber, 11, 5)
		view.renderMessage(func() string { return view.operationMessage }, p.muted, 11, 4)
		ui.Show(func() bool {
			view.observe()
			return view.searching || view.searchDone || view.searchError != ""
		}, func() {
			s.renderTaskFilesSearch(p, view)
		}, func() {
			root := view.directory("")
			view.renderMessage(func() string { return root.error }, p.amber, 11, 5)
			s.renderTaskFilesTree(p, view)
		})
	})
}

func (s *app) renderTaskFilesSearch(p palette, view *taskFilesView) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(4, 9), style.Gap(5), style.Align(style.Center)).Children(func() {
		ui.Text(func() string {
			view.observe()
			if view.searching {
				return view.searchQuery + " · 正在搜索…"
			}
			return fmt.Sprintf("%s · %d 个结果", view.searchQuery, len(view.search.Entries))
		}).Style(style.FontSize(11), style.TextColor(p.muted), style.SingleLine(true), style.Grow(1), style.MinWidth(0)).
			Tooltip(func() string { view.observe(); return view.searchQuery })
		ui.Button(func() string {
			view.observe()
			if view.searching {
				return "取消"
			}
			return "返回目录"
		}).Key("task-files-search-back").OnClick(func() {
			s.cancelTaskFilesSearch(view)
			view.publish()
		})
	})
	ui.Show(func() bool { view.observe(); return view.searchError != "" }, func() {
		view.renderMessage(func() string { return view.searchError }, p.amber, 12, 8)
		ui.Button("重试搜索").OnClick(func() {
			s.requestTaskFilesSearch(view)
			view.publish()
		})
	})
	ui.Show(func() bool { view.observe(); return view.search.Truncated }, func() {
		label("仅显示前 500 项，请缩小搜索范围。", 11, p.amber).Style(style.Padding(5, 9), style.Wrap(true))
	})
	ui.Show(func() bool { view.observe(); return len(view.search.Issues) > 0 }, func() {
		ui.Text(func() string {
			view.observe()
			return fmt.Sprintf("%d 个目录无法读取，其余结果仍可查看。", len(view.search.Issues))
		}).
			Style(style.FontSize(11), style.TextColor(p.amber), style.Padding(5, 9), style.Wrap(true)).
			Tooltip(func() string {
				view.observe()
				if len(view.search.Issues) == 0 {
					return ""
				}
				return view.search.Issues[0].Reason
			})
	})
	ui.Show(func() bool { view.observe(); return view.searchDone && len(view.search.Entries) == 0 }, func() {
		label("没有匹配的文件或目录。", 12, p.muted).Style(style.Padding(10), style.Wrap(true))
	})
	ui.ScrollView().Key("task-files-search-results").TrackScroll(view.searchScroll).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
		Children(func() {
			ui.For(func() []application.TaskFileEntry { view.observe(); return view.search.Entries },
				func(entry application.TaskFileEntry) string { return entry.Path }, func(entry application.TaskFileEntry) {
					ui.ButtonBase().Key("task-files-result:"+entry.Path).Style(style.Width(style.Fill), style.MinHeight(44),
						style.Padding(6, 10), style.Radius(4), style.Hover(style.Background(p.selected)),
						style.When(func() bool { view.observe(); return view.selected == entry.Path }, style.Background(p.selected)),
					).Tooltip(entry.Path).Label(entry.Path).Children(func() {
						name := entry.Name
						if entry.RestrictedReason != "" {
							name += " · 受限"
						}
						label(name, 12, p.text).Style(style.SingleLine(true), style.Width(style.Fill))
						label(entry.Path, 10, p.muted).Style(style.SingleLine(true), style.Width(style.Fill))
					}).ContextMenu(func(menu *ui.Menu) { s.taskFilesPathMenu(menu, view, entry.Path, &entry) }).OnClick(func() {
						s.locateTaskFilesEntry(view, entry)
						view.publish()
					})
				})
		})
}

func (s *app) renderTaskFilesDocument(p palette, view *taskFilesView) {
	pane := ui.Column().Key("task-files-document").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0),
		style.MinHeight(0), style.Background(p.surface),
	)
	viewport := pane.Size()
	pane.Children(func() {
		ui.Show(func() bool { view.observe(); return view.opened != "" }, func() {
			ui.Row().Key("task-files-preview-heading").Style(style.Width(style.Fill), style.MinHeight(34),
				style.Padding(4, 10), style.Gap(4), style.Align(style.Center),
			).Children(func() {
				ui.Text(func() string { view.observe(); return view.opened }).Style(style.FontSize(11), style.TextColor(p.muted),
					style.SingleLine(true), style.Grow(1), style.MinWidth(0),
				).Tooltip(func() string { view.observe(); return taskFilesAbsolute(view.root, view.opened) })
				miniButton(p, "task-file-reread", "refresh", "重新读取文件", false).OnClick(func() {
					s.openTaskFilePreview(view, view.opened, true)
					view.publish()
				})
				ui.Show(func() bool {
					view.observe()
					preview := view.preview
					return preview != nil && (preview.reader != nil || preview.code.view != nil)
				}, func() {
					miniButton(p, "task-file-find", "search", "查找正文", false).OnClick(func() {
						if preview := view.preview; preview != nil {
							if preview.reader != nil {
								find := preview.reader.Find()
								find.Open = true
								find.Refresh()
							} else if preview.code.view != nil {
								preview.code.view.Run(code.Find)
							}
						}
					})
				})
				miniButton(p, "task-file-preview-menu", "more", "文件操作", false).Menu(func(menu *ui.Menu) {
					entry, found := view.entry(view.opened)
					if !found {
						entry.Path = view.opened
					}
					s.taskFilesPathMenu(menu, view, view.opened, &entry)
				})
			})
			s.renderTaskFilePreview(p, view, viewport)
		}, func() {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Padding(20), style.Gap(7)).Children(func() {
				label("选择文件查看内容", 15, p.text)
				label("点击左侧文件查看内容。", 12, p.muted).Style(style.Wrap(true))
			})
		})
	})
}
