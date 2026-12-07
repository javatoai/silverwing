package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	taskServiceCellGap      = 12
	taskServiceRowInset     = 12
	taskServicePublishWidth = 42
)

var taskServiceHeadings = [...]string{"服务", "Pod 数量", "运行版本", "Pod 创建时间", "操作"}
var taskServiceColumnWidths = [...]float32{176, 72, 154, 144, 396}

var taskServiceTableMinWidth = func() float32 {
	width := float32(2*taskServiceRowInset + (len(taskServiceColumnWidths)-1)*taskServiceCellGap)
	for _, columnWidth := range taskServiceColumnWidths {
		width += columnWidth
	}
	return width
}()

func taskServiceCells(count int, width func(int) float32, render func(int)) {
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(taskServiceCellGap), style.Padding(0, taskServiceRowInset)).Children(func() {
		for column := 0; column < count; column++ {
			index := column
			ui.Column().Key(fmt.Sprintf("service-column-%d", index)).Style(
				style.Width(func() style.Length { return style.Px(width(index)) }),
				style.NoShrink(true), style.Justify(style.Center),
			).Children(func() { render(index) })
		}
	})
}

func (s *app) renderTaskServiceEnvironmentTabs(p palette, v *taskServicesView) {
	renderServiceEnvironmentTabs(p, "task-service-environments", "服务环境", v.environment, func(environment string) {
		s.selectTaskServicesEnvironment(v, environment)
	})
}

func renderServiceEnvironmentTabs(p palette, key, title, environment string, selectEnvironment func(string)) {
	initial := 0
	if environment == "prod" {
		initial = 1
	}
	selected := ui.NewSignal(initial)
	last := initial
	ui.Watch(selected.Get, func(index, _ int) {
		if index != last {
			last = index
			selectEnvironment([]string{"uat", "prod"}[index])
		}
	})
	parts := ui.TabsBase(selected)
	parts.List.Key(key).Style(style.Height(32), style.Gap(2)).Label(title).Children(func() {
		for index, name := range []string{"UAT", "PROD"} {
			parts.Tab().Style(style.Height(32), style.Padding(0, 12), style.Radius(8),
				style.Hover(style.Background(p.soft)),
				style.When(func() bool { return selected.Get() == index }, style.Background(p.selected))).
				Label(name + " 环境").Children(func() {
				label(name, 13, p.text).Style(style.FontWeight(600), style.NoWrap(true))
			})
		}
	})
}

func (s *app) renderTaskServices(p palette) {
	c := ui.Current()
	shell := s.desktopState()
	initial := s.ensureTaskServicesCurrent()
	current := ui.NewSignal(initial)
	ui.Watch(func() string {
		shell.changes.Get()
		_, key := s.taskServicesProjection()
		return key
	}, func(key, _ string) {
		v := current.Peek()
		if (v != nil && key == v.membership) || (v == nil && key == "") {
			return
		}
		c.Post(func() {
			if s.taskServicesPageActive() {
				current.Set(s.ensureTaskServicesCurrent())
			}
		})
	})
	ui.DynamicOn(current.Get, func(v *taskServicesView) {
		if v == nil {
			label("当前任务服务信息不可用，请重新选择任务。", 13, p.muted).Style(style.Padding(18), style.Wrap(true))
			return
		}
		s.mountTaskServices(p, v)
	})
}

func (s *app) mountTaskServices(p palette, v *taskServicesView) {
	if v.scroll == nil {
		v.scroll = ui.NewScrollState()
	}
	changed := s.desktopState().changes
	canvas := ui.Column().Key("task-services:"+v.identity.documentID("")).Ref(&v.canvas).
		Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface))
	viewport := canvas.Size()
	rows := ui.NewMemoFunc(func() []*taskServiceRow {
		changed.Get()
		return v.visibleRows()
	}, slices.Equal)
	canvas.Children(func() {
		ui.Row().Style(style.Height(46), style.Width(style.Fill), style.Padding(0, 14), style.Gap(10), style.Align(style.Center)).Children(func() {
			s.renderTaskServiceEnvironmentTabs(p, v)
			status := ui.NewMemo(func() string {
				changed.Get()
				pending := 0
				for _, row := range rows.Get() {
					if row.loading {
						pending++
					}
				}
				if pending > 0 {
					return fmt.Sprintf("正在更新 %d 个服务", pending)
				}
				return ""
			})
			ui.Show(func() bool { return status.Get() != "" }, func() {
				taskCreationText(status.Get, 12, p.muted).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(status.Get)
			}, func() { ui.Spacer() })
			ui.Button("刷新全部").Key("task-services-refresh").Disabled(func() bool { return len(rows.Get()) == 0 }).
				Label("刷新当前环境全部服务").Tooltip(func() string {
				changed.Get()
				return "刷新 " + strings.ToUpper(v.environment) + " 全部服务"
			}).OnClick(func() {
				s.refreshTaskServicesEnvironment(v)
				s.refreshDesktop()
			})
		})
		ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
			s.renderTaskServiceTable(p, v, rows, viewport)
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(28), style.Gap(8)).Children(func() {
				if v.hasServices {
					label("暂无已开启探测的服务", 16, p.text).Style(style.FontWeight(600))
				} else {
					label("此任务尚未加入服务", 16, p.text).Style(style.FontWeight(600))
				}
			})
		})
	})
}

func (s *app) renderTaskServiceTable(p palette, v *taskServicesView, rows ui.Reader[[]*taskServiceRow], viewport ui.Reader[ui.Size]) {
	width := func() float32 { return max(taskServiceTableMinWidth, viewport.Get().Width) }
	columnWidth := func(index int) float32 {
		amount := taskServiceColumnWidths[index]
		if index == len(taskServiceColumnWidths)-1 {
			amount += width() - taskServiceTableMinWidth
		}
		return amount
	}
	ui.ScrollView().Key("task-services-table-scroll").TrackScroll(v.scroll).KeepScrollbars(true).
		Style(style.Overflow(style.ScrollBoth), style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(func() style.Length { return style.Px(width()) }), style.NoShrink(true)).Label("服务信息表格").Children(func() {
				ui.Row().Style(style.Height(35), style.NoShrink(true), style.Width(style.Fill), style.Background(p.soft), style.Align(style.Center),
					style.Position(style.Sticky), style.Top(0)).Children(func() {
					taskServiceCells(len(taskServiceColumnWidths), columnWidth, func(i int) {
						title := taskServiceHeadings[i]
						heading := label(title, 12, p.muted).Style(style.FontWeight(600), style.SingleLine(true)).Tooltip(title)
						switch i {
						case 1:
							heading.Style(style.AlignSelf(style.Center))
						case 4:
							heading.Style(style.AlignSelf(style.End))
						}
					})
				})
				ui.For(rows.Get, func(row *taskServiceRow) string { return row.key() }, func(row *taskServiceRow) {
					s.renderTaskServiceRow(p, v, row, columnWidth)
					ui.Divider()
				})
			})
		})
}

func taskServiceDetailAction(p palette, text string) ui.Element {
	return ui.ButtonBase().Style(style.Height(26), style.NoShrink(true), style.Padding(0, 7), style.Radius(4),
		style.Align(style.Center), style.Justify(style.Center), style.Background(p.surface),
		style.Hover(style.Background(p.soft))).FocusRing(true).Label(text).
		Children(func() { label(text, 12, p.text).Style(style.NoWrap(true)) })
}

func taskServiceActionGroup(p palette, name string) ui.Element {
	return ui.Row().Style(style.Height(30), style.NoShrink(true), style.Padding(2), style.Gap(2), style.Align(style.Center), style.Radius(6), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line)).Label(name)
}

func (s *app) renderTaskServiceRow(p palette, v *taskServicesView, row *taskServiceRow, width func(int) float32) {
	container := ui.ButtonBase().Key("service-row:"+row.key()).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(48),
		style.NoShrink(true), style.Padding(6, 0), style.Align(style.Center), style.Hover(style.Background(p.soft))).
		FocusRing(true).Role(ui.RoleButton).Label(row.name + " " + strings.ToUpper(row.environment))
	container.Children(func() {
		taskServiceCells(len(taskServiceColumnWidths), width, func(column int) {
			s.renderTaskServiceCell(p, v, row, column)
		})
	})
	container.OnClick(func() { s.openTaskServiceDialog(v, row, taskServicePodsDetail) })
}

func (s *app) renderTaskServiceCell(p palette, v *taskServicesView, row *taskServiceRow, column int) {
	switch column {
	case 0:
		label(row.name, 13, p.text).Style(style.FontWeight(600), style.SingleLine(true), style.Width(style.Fill)).Tooltip(row.name + "\n" + row.genbuName)
		return
	case 4:
		s.renderTaskServiceActions(p, v, row)
		return
	}
	changed := s.desktopState().changes
	ui.Show(func() bool { changed.Get(); return row.loading && !row.loaded }, func() {
		placeholder := ui.Box().Style(style.Width(style.Fill), style.MaxWidth(60), style.Height(8), style.Radius(3), style.Background(p.line))
		if column == 1 {
			placeholder.Style(style.AlignSelf(style.Center))
		}
	}, func() {
		switch column {
		case 1:
			s.renderTaskServicePodCount(p, v, row)
		case 2:
			renderTaskServiceVersions(p, row, changed)
		case 3:
			stamp := func() string {
				changed.Get()
				if row.loaded {
					return taskServiceFirstCreationTime(row.pods)
				}
				return "—"
			}
			taskCreationText(stamp, 12, p.text).Style(style.SingleLine(true), style.Width(style.Fill),
				style.When(func() bool { changed.Get(); return !row.loaded }, style.TextColor(p.muted))).Tooltip(stamp)
		}
	})
}

type taskServicePodCount struct {
	text, tooltip string
	color         style.Color
}

func (s *app) renderTaskServicePodCount(p palette, v *taskServicesView, row *taskServiceRow) {
	changed := s.desktopState().changes
	ui.Show(func() bool { changed.Get(); return row.loaded }, func() {
		count := ui.NewMemo(func() taskServicePodCount {
			changed.Get()
			ready, total := 0, len(row.pods)
			for _, pod := range row.pods {
				if pod.Ready {
					ready++
				}
			}
			value := taskServicePodCount{"0 个", "查看 Pod 明细", p.muted}
			if total > 0 {
				value.text, value.color = fmt.Sprintf("%d/%d 就绪", ready, total), p.text
				if ready < total {
					value.color = p.amber
				}
			}
			if row.loading || row.error != "" {
				value.color = p.muted
				value.tooltip = "查看 Pod 明细 · 当前显示上次读取结果"
			}
			return value
		})
		text := func() string { return count.Get().text }
		ui.ButtonBase().Key("pods-count").Style(style.Height(30), style.AlignSelf(style.Center)).
			Label("查看 " + row.name + " " + row.environment + " Pod 明细").Description(text).
			Tooltip(func() string { return count.Get().tooltip }).OnClick(func() {
			s.openTaskServiceDialog(v, row, taskServicePodsDetail)
		}).Children(func() {
			ui.Text(text).Style(style.FontSize(12), style.TextColor(func() style.Color { return count.Get().color }),
				style.FontWeight(600), style.SingleLine(true))
		})
	}, func() {
		label("—", 13, p.muted).Style(style.AlignSelf(style.Center))
	})
}

func renderTaskServiceVersions(p palette, row *taskServiceRow, changed ui.Reader[uint64]) {
	errorText := func() string { changed.Get(); return row.error }
	ui.Show(func() bool { return errorText() != "" }, func() {
		taskCreationText(errorText, 12, p.danger).Style(style.SingleLine(true), style.Width(style.Fill)).Tooltip(errorText)
	})
	versions := ui.NewMemoFunc(func() []taskServiceVersionCount {
		changed.Get()
		if !row.loaded {
			return nil
		}
		return taskServiceVersions(row.pods)
	}, slices.Equal)
	ui.For(versions, func(version taskServiceVersionCount) string { return version.name }, func(version taskServiceVersionCount) {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
			label(version.name, 12, p.text).Style(style.SingleLine(true), style.Shrink(1), style.MinWidth(0)).Tooltip(version.name)
			count := strconv.Itoa(version.count)
			detail := version.name + " · " + count + " 个 Pod"
			ui.Box().Style(style.MinWidth(18), style.Height(18), style.Padding(0, 3), style.Radius(9), style.NoShrink(true), style.Align(style.Center),
				style.Justify(style.Center), style.Background(p.soft)).Label(detail).Tooltip(detail).Children(func() {
				label(count, 11, p.muted).Style(style.FontWeight(600), style.NoWrap(true))
			})
		})
	})
	placeholder := ui.NewMemo(func() string {
		changed.Get()
		if len(versions.Get()) > 0 {
			return ""
		}
		if row.loading {
			return "正在读取…"
		}
		if row.error == "" {
			return "—"
		}
		return ""
	})
	ui.Show(func() bool { return placeholder.Get() != "" }, func() { taskCreationText(placeholder.Get, 12, p.muted) })
}

func (s *app) renderTaskServiceActions(p palette, v *taskServicesView, row *taskServiceRow) {
	target := row.name + " " + row.environment
	genbuUnavailable := row.genbuName == ""
	uat := row.environment == "uat"
	changed := s.desktopState().changes
	showUAT := func() bool { changed.Get(); return s.taskUATPodActionAvailable(v, row) }
	uatBusy := func() bool { changed.Get(); return s.busy || s.taskServicesUnit.uatWriteRunning() }
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center), style.Justify(style.End)).Children(func() {
		taskServiceActionGroup(p, "运行操作").Children(func() {
			taskServiceDetailAction(p, "查看").
				Label(target + " Pod 明细").Tooltip("查看 Pod 明细").OnClick(func() {
				s.openTaskServiceDialog(v, row, taskServicePodsDetail)
			})
			ui.Show(showUAT, func() {
				publish := uatReleaseLabel + " · " + row.name
				taskServiceDetailAction(p, "发布").Style(style.Width(taskServicePublishWidth)).
					Label(publish).Tooltip(publish).Disabled(uatBusy).OnClick(func() {
					s.openTaskUATPodAction(v, row, uatRelease)
					s.refreshDesktop()
				})
				restart := uatRestartLabel + " · " + row.name
				taskServiceDetailAction(p, "重启").
					Label(restart).Tooltip(restart).Disabled(uatBusy).OnClick(func() {
					s.openTaskUATPodAction(v, row, uatRestart)
					s.refreshDesktop()
				})
			})
		})
		taskServiceActionGroup(p, "配置操作").Children(func() {
			taskServiceDetailAction(p, "查看配置").Label("查看 " + target + " 配置").Disabled(genbuUnavailable).OnClick(func() {
				s.openTaskServiceDialog(v, row, taskServiceConfigDetail)
			})
			if !uat {
				return
			}
			if !v.identity.archived {
				taskServiceDetailAction(p, "修改配置").Label("修改 " + target + " 配置").Disabled(genbuUnavailable).
					OnClick(func() { s.openTaskServiceDialog(v, row, taskServiceConfigEditDetail) })
			}
			taskServiceDetailAction(p, "查看审批").
				Label("查看 " + target + " 配置审批").Disabled(genbuUnavailable).OnClick(func() {
				s.openTaskServiceApprovals(v, row, 0)
				s.refreshDesktop()
			})
		})
		if uat {
			taskServiceDetailAction(p, "刷新").Style(style.Height(30), style.Radius(6), style.BorderWidth(1), style.BorderColor(p.line)).
				Label("刷新 " + target).OnClick(func() {
				s.requestTaskServicePods(v, row)
				s.refreshDesktop()
			})
		}
	})
}
