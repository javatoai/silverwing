package desktop

import (
	"slices"
	"strings"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

func (s *app) renderTaskServiceDialog(p palette) {
	c := ui.Current()
	v := s.taskServicesUnit.current
	if catalog := s.taskServicesUnit.catalog; catalog != nil {
		v = catalog
	}
	if linked := s.taskServicesUnit.linked; linked != nil && s.taskServicesCurrent(linked) {
		v = linked
	}
	if v == nil || v.dialog == nil {
		return
	}
	detail := v.dialog
	if !s.taskServiceDialogCurrent(v, detail) {
		c.Post(func() {
			s.closeTaskServiceDialog(v, detail)
			s.refreshDesktop()
		})
		return
	}
	title := "Pod 明细"
	switch detail.kind {
	case taskServiceConfigDetail:
		title = "查看配置"
	case taskServiceConfigEditDetail:
		title = "修改配置"
	}
	const padding, border = 18, 1
	row := detail.row
	scope := v.dialogScope(row)
	key := v.documentID(row.key() + ":" + title)
	size := c.Size()
	width := func() float32 { return max(1, size.Get().Width*0.85) }
	open := ui.NewSignal(true)
	close := func() {
		if detail.kind == taskServiceConfigEditDetail {
			s.requestTaskServiceConfigEditClose(v, detail)
		} else {
			s.closeTaskServiceDialog(v, detail)
		}
		if !detail.open {
			open.Set(false)
		}
		s.refreshDesktop()
	}
	changed := s.desktopState().changes
	ui.Watch(func() bool {
		changed.Get()
		return s.taskServiceDialogCurrent(v, detail)
	}, func(current, _ bool) {
		if !current {
			open.Set(false)
			c.Post(func() {
				s.closeTaskServiceDialog(v, detail)
				s.refreshDesktop()
			})
		}
	})
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
		panel.Key(key).Label(title).Description(scope).Style(
			style.Width(func() style.Length { return style.Px(width()) }),
			style.Height(func() style.Length { return style.Px(max(1, size.Get().Height*0.88)) }),
			style.Padding(padding), style.Gap(10), style.Background(p.surface), style.BorderWidth(border), style.BorderColor(p.line), style.Radius(16),
		)
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				label(title, 17, p.text).Style(style.FontWeight(600))
				label(scope, 12, p.muted).Style(style.SingleLine(true)).Tooltip(scope)
			})
			iconButton("task-service-dialog-close", "close", "关闭", p).OnClick(close)
		})
		ui.Divider()
		switch detail.kind {
		case taskServiceConfigDetail:
			s.renderTaskServiceConfig(p, v, detail)
		case taskServiceConfigEditDetail:
			s.renderTaskServiceConfigEdit(p, v, detail)
		default:
			ui.Show(func() bool { changed.Get(); return row.error != "" }, func() {
				ui.Button("重试").Key("retry-pods").Style(style.AlignSelf(style.Start)).
					Disabled(func() bool { changed.Get(); return row.loading }).OnClick(func() {
					s.requestTaskServicePods(v, row)
					s.refreshDesktop()
				})
			})
			renderTaskServicePods(p, detail, func() float32 { return width() - 2*(padding+border) }, changed)
		}
	}, close)
}

const taskServicePodTableMinWidth = float32(920)

func renderTaskServicePods(p palette, detail *taskServiceDialog, available func() float32, changed ui.Reader[uint64]) {
	row := detail.row
	ui.Show(func() bool { changed.Get(); return row.loading }, func() {
		label("正在读取 Pod…", 12, p.muted).Style(style.Wrap(true))
	})
	errorText := func() string { changed.Get(); return row.error }
	ui.Show(func() bool { return errorText() != "" }, func() {
		taskCreationText(errorText, 12, p.danger).Style(style.Wrap(true))
	})
	ui.Show(func() bool { changed.Get(); return row.loaded && len(row.pods) == 0 }, func() {
		label("该环境当前没有 Pod。", 12, p.muted)
	})
	pods := ui.NewMemoFunc(func() []production.RuntimePod {
		changed.Get()
		if !row.loaded {
			return nil
		}
		return row.pods
	}, slices.Equal)
	ui.Show(func() bool { return len(pods.Get()) > 0 }, func() {
		renderTaskServicePodTable(p, detail, available, pods)
	})
}

func renderTaskServicePodTable(p palette, detail *taskServiceDialog, available func() float32, pods ui.Reader[[]production.RuntimePod]) {
	if detail.vertical == nil {
		detail.vertical = ui.NewScrollState()
	}
	if detail.horizontal == nil {
		detail.horizontal = ui.NewScrollState()
	}
	width := func() float32 { return max(taskServicePodTableMinWidth, available()) }
	widths := [...]float32{250, 90, 90, 200, 210}
	columnWidth := func(index int) float32 {
		value := widths[index]
		if index == 0 || index == 3 {
			value += (width() - taskServicePodTableMinWidth) / 2
		}
		return value
	}
	ui.ScrollView().Key("task-service-pod-horizontal").TrackScroll(detail.horizontal).
		Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(func() style.Length { return style.Px(width()) }), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
			ui.Row().Style(style.Height(32), style.NoShrink(true), style.Width(style.Fill), style.Background(p.soft), style.Align(style.Center)).Children(func() {
				titles := [...]string{"Pod / 分组", "namespace", "状态", "运行版本", "Pod 创建时间"}
				taskServiceCells(len(widths), columnWidth, func(i int) { label(titles[i], 12, p.muted).Style(style.FontWeight(600), style.NoWrap(true)) })
			})
			ui.ScrollView().Key("task-service-pod-rows").TrackScroll(detail.vertical).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				ui.For(pods.Get, func(pod production.RuntimePod) string {
					return pod.GroupName + "\x00" + pod.Namespace + "\x00" + pod.Name
				}, func(pod production.RuntimePod) {
					renderTaskServicePod(p, pod, columnWidth)
					ui.Divider()
				})
			})
		})
	})
}

func renderTaskServicePod(p palette, pod production.RuntimePod, width func(int) float32) {
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(6, 0)).Children(func() {
		taskServiceCells(5, width, func(i int) {
			switch i {
			case 0:
				label(pod.Name, 12, p.text).Style(style.SingleLine(true), style.Width(style.Fill)).Tooltip(pod.Name)
				if pod.GroupName != "" {
					label(pod.GroupName, 11, p.muted).Style(style.SingleLine(true), style.Width(style.Fill)).Tooltip(pod.GroupName)
				}
			case 1:
				label(pod.Namespace, 12, p.text).Style(style.SingleLine(true)).Tooltip(pod.Namespace)
			case 2:
				status := pod.Phase
				if !pod.Ready {
					status = strings.TrimPrefix(status+" · 未就绪", " · ")
				}
				label(firstNonEmpty(status, "—"), 12, p.text).Style(style.SingleLine(true)).Tooltip(status)
			case 3:
				label(firstNonEmpty(pod.Version, "未知版本"), 12, p.text).Style(style.SingleLine(true)).Tooltip(pod.Version)
			case 4:
				label(firstNonEmpty(pod.CreatedTime, "—"), 12, p.text).Style(style.SingleLine(true)).Tooltip(pod.CreatedTime)
			}
		})
	})
}

func (s *app) renderTaskServiceConfig(p palette, v *taskServicesView, detail *taskServiceDialog) {
	c := ui.Current()
	changed := s.desktopState().changes
	row, config := detail.row, &detail.config
	selected := ui.NewSignal(firstNonEmpty(config.namespace, "选择 namespace"))
	ui.Watch(func() string {
		changed.Get()
		return firstNonEmpty(config.namespace, "选择 namespace")
	}, func(value, _ string) { selected.Set(value) })
	options := ui.NewMemoFunc(func() []string { changed.Get(); return config.namespaceOptions }, slices.Equal)
	loaded := func() bool { changed.Get(); return config.loaded }
	loading := func() bool { changed.Get(); return config.loading }
	errorText := func() string { changed.Get(); return config.error }
	ui.Show(func() bool { return len(options.Get()) > 0 || loaded() || errorText() != "" }, func() {
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return len(options.Get()) > 0 }, func() {
				ui.Select(selected, options).Key("namespace-select").Style(style.Width(170), style.MinWidth(100), style.Height(30)).
					Label("选择 namespace").OnChange(func() {
					s.selectTaskServiceConfigNamespace(v, detail, selected.Peek())
					s.refreshDesktop()
				})
			})
			ui.Show(func() bool { return loaded() || errorText() != "" }, func() {
				ui.Button(func() string {
					if errorText() != "" {
						return "重试"
					}
					return "刷新配置"
				}).Key("read-config").Disabled(loading).OnClick(func() {
					s.requestTaskServiceConfig(v, detail)
					s.refreshDesktop()
				})
			})
			ui.Show(loaded, func() {
				ui.Button("查找").Key("find-config").OnClick(func() {
					if view := config.preview.view; view != nil {
						view.Run(code.Find)
					}
				})
				ui.Button("复制").Key("copy-config").OnClick(func() {
					if s.taskServiceDialogCurrent(v, detail) && config.loaded {
						s.copyTextToClipboard(c, config.text, "已复制配置")
					}
				})
			})
		})
	})
	ui.Show(loading, func() { label("正在读取最新配置…", 12, p.muted) })
	ui.Show(func() bool { return errorText() != "" }, func() {
		taskCreationText(errorText, 12, p.danger).Style(style.Wrap(true))
	})
	type source struct {
		loaded          bool
		namespace, text string
	}
	ui.DynamicOn(func() source {
		changed.Get()
		return source{config.loaded, config.namespace, config.text}
	}, func(value source) {
		if value.loaded {
			view := config.preview.bind(v.documentID(row.key()+":"+value.namespace), row.name+"-"+row.environment+".properties", value.text)
			configureTaskServiceConfigPreviewEscape(view)
			renderNativeCodePreviewView(p, view, "service-config").Style(style.Grow(1))
		}
	})
}

func configureTaskServiceConfigPreviewEscape(view *code.State) {
	// Escape closes an editor bar first, then returns to the dialog even
	// when the editor still shows a selected find match.
	view.Bindings = []code.Binding{{Key: ui.KeyEscape, Command: code.NoCommand}}
	var openBars int
	trackBar := func() {
		openBars++
		ui.OnCleanup(func() { openBars-- })
	}
	view.RenderFindBar = func(bar ui.Element, find *code.FindBar) {
		trackBar()
		code.DefaultFindBar(bar, find)
	}
	view.RenderGoToLine = func(bar ui.Element, goTo *code.GoToLineBar) {
		trackBar()
		code.DefaultGoToLine(bar, goTo)
	}
	view.OnInput = func(event code.InputEvent) bool {
		return event.Kind == code.InputKeyDown && event.Mods == 0 && event.Key == ui.KeyEscape && openBars > 0 && view.Run(code.Cancel)
	}
}
