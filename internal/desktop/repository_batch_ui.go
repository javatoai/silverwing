package desktop

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) openRepositoryBatchDialog() {
	s.workspaceUnit.state.repositoryBatchOpen = true
	s.workspaceUnit.state.repositoryBatchGeneration++
	s.workspaceUnit.state.repositoryBatchHome = s.snapshot.Home
	s.workspaceUnit.state.repositoryBatchPaths = nil
	s.lastError = ""
	s.refreshDesktop()
}

func (s *app) pickRepositoryBatchDirectories() {
	if s.workspaceUnit.state.repositoryBatchPickerBusy || s.win == nil {
		return
	}
	s.workspaceUnit.state.repositoryBatchPickerBusy = true
	win := s.win
	generation, home := s.workspaceUnit.state.repositoryBatchGeneration, s.workspaceUnit.state.repositoryBatchHome
	s.refreshDesktop()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: "选择要添加的仓库目录", Message: "可以一次选择多个本地 Git 仓库根目录。",
			Directory: true, Multiple: true,
		})
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			s.workspaceUnit.state.repositoryBatchPickerBusy = false
			if !s.workspaceUnit.state.repositoryBatchOpen || s.workspaceUnit.state.repositoryBatchGeneration != generation ||
				s.snapshot.Home != home {
				return
			}
			if err != nil {
				s.lastError = err.Error()
				return
			}
			seen := make(map[string]bool, len(s.workspaceUnit.state.repositoryBatchPaths)+len(paths))
			for _, existing := range s.workspaceUnit.state.repositoryBatchPaths {
				seen[repositoryPathKey(existing)] = true
			}
			for _, selected := range paths {
				path := filepath.Clean(strings.TrimSpace(selected))
				key := repositoryPathKey(path)
				if path == "." || path == "" || seen[key] {
					continue
				}
				seen[key] = true
				s.workspaceUnit.state.repositoryBatchPaths = append(s.workspaceUnit.state.repositoryBatchPaths, path)
			}
		})
	}()
}

func repositoryPathKey(path string) string {
	return strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
}

func (s *app) submitRepositoryBatch() {
	defer s.refreshDesktop()
	if s.busy {
		s.lastError = "当前有操作正在执行，请等待完成或取消后重试。"
		return
	}
	if s.workspaceUnit.state.repositoryBatchHome != s.snapshot.Home {
		s.lastError = "应用数据目录已切换，请重新打开添加仓库窗口。"
		return
	}
	if len(s.workspaceUnit.state.repositoryBatchPaths) == 0 {
		s.lastError = "请选择至少一个仓库目录。"
		return
	}
	paths := append([]string(nil), s.workspaceUnit.state.repositoryBatchPaths...)
	s.lastError = ""
	s.act("service.add-repositories", "", "", "", "", "", map[string]any{
		"paths": paths,
	})
}

func (s *app) repositoryBatchDialog(p palette) {
	state := &s.workspaceUnit.state
	if !state.repositoryBatchOpen {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	ui.DynamicOn(func() uint64 { changed.Get(); return state.repositoryBatchGeneration }, func(generation uint64) {
		open := ui.NewSignal(true)
		paths := ui.NewMemoFunc(func() []string {
			changed.Get()
			return slices.Clone(state.repositoryBatchPaths)
		}, slices.Equal)
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			lifecyclePanel(p, backdrop, panel, "repository-batch-add-dialog",
				func() style.Length { return style.Px(max(1, min(760, size.Get().Width-80))) },
				func() style.Length { return style.Px(max(1, min(680, size.Get().Height-32))) },
			)
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				icon("repo", 18, p.blue)
				label("添加仓库", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
				action("repository-batch-close", "close", "关闭", p, false).OnClick(func() { open.Set(false) })
			})
			label("选择一个或多个本地 Git 仓库根目录。重复仓库会跳过，已有配置不会被覆盖。", 12, p.muted).Style(style.Wrap(true))
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				pickerBusy := func() bool { changed.Get(); return state.repositoryBatchPickerBusy }
				action("repository-batch-browse", "folder", "选择目录…", p, true).
					Disabled(pickerBusy).OnClick(s.pickRepositoryBatchDirectories)
				ui.Text(func() string {
					if pickerBusy() {
						return "正在等待系统文件夹选择器…"
					}
					return fmt.Sprintf("已选择 %d 个目录", len(paths.Get()))
				}).Style(style.FontSize(11), style.TextColor(p.muted))
			})
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.MaxHeight(310), style.Padding(8), style.Gap(4), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
				ui.Show(func() bool { return len(paths.Get()) == 0 }, func() {
					label("所选目录会列在这里。", 12, p.muted).Style(style.Padding(8))
				})
				ui.For(paths.Get, repositoryPathKey, func(path string) {
					key := repositoryPathKey(path)
					ui.Row().Style(style.Width(style.Fill), style.Padding(7, 9), style.Gap(8), style.Align(style.Center), style.Background(p.surface), style.Radius(7)).Children(func() {
						icon("folder", 15, p.muted)
						label(path, 11, p.text).Style(style.Grow(1), style.SingleLine(true)).TruncateStart().Tooltip(path)
						iconButton("repository-batch-remove-"+key, "delete", "从选择中移除", p).OnClick(func() {
							if !state.repositoryBatchOpen || state.repositoryBatchGeneration != generation {
								return
							}
							if index := slices.IndexFunc(state.repositoryBatchPaths, func(path string) bool { return repositoryPathKey(path) == key }); index >= 0 {
								state.repositoryBatchPaths = slices.Delete(state.repositoryBatchPaths, index, index+1)
								s.refreshDesktop()
							}
						})
					})
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
				action("repository-batch-cancel", "close", "取消", p, false).AutoFocus().OnClick(func() { open.Set(false) })
				action("repository-batch-submit", "plus", "添加所选仓库", p, true).OnClick(s.submitRepositoryBatch)
			})
		})
		ui.Watch(open.Get, func(on, _ bool) {
			if !on && state.repositoryBatchGeneration == generation {
				state.repositoryBatchOpen = false
				s.refreshDesktop()
			}
		})
	})
}

func (s *app) repositoryBatchResultDialog(p palette) {
	state := &s.workspaceUnit.state
	if !state.repositoryBatchResultOpen {
		return
	}
	size := ui.Current().Size()
	open := ui.NewSignal(true)
	result := state.repositoryBatchResult
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "repository-batch-result-dialog",
			func() style.Length { return style.Px(max(1, min(820, size.Get().Width-80))) },
			func() style.Length { return style.Px(max(1, min(700, size.Get().Height-32))) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("check", 18, p.green)
			label("批量添加结果", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
			action("repository-batch-result-close", "close", "关闭", p, false).AutoFocus().OnClick(func() { open.Set(false) })
		})
		label(fmt.Sprintf("已加入 %d 个，已跳过 %d 个。", len(result.Added), len(result.Skipped)), 13, p.text)
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(10), style.Gap(9), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
			if len(result.Added) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("已添加", 12, p.green).Style(style.FontWeight(600))
					for _, path := range result.Added {
						ui.Row().Style(style.Gap(7)).Children(func() {
							icon("check", 14, p.green)
							label(path, 11, p.text).Style(style.Wrap(true)).Selectable()
						})
					}
				})
			}
			if len(result.Skipped) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("已跳过", 12, p.amber).Style(style.FontWeight(600))
					for _, skipped := range result.Skipped {
						ui.Column().Style(style.Width(style.Fill), style.Padding(8), style.Gap(3), style.Background(p.surface), style.Radius(7)).Children(func() {
							label(skipped.Path, 11, p.text).Style(style.Wrap(true)).Selectable()
							label(skipped.Reason, 11, p.muted).Style(style.Wrap(true)).Selectable()
						})
					}
				})
			}
			if len(result.Added)+len(result.Skipped) == 0 {
				label("后端没有返回目录处理结果。", 12, p.muted)
			}
		})
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			state.repositoryBatchResultOpen = false
			s.refreshDesktop()
		}
	})
}

func (s *app) applyRepositoryBatchResult(data any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		s.lastError = "批量仓库结果格式无效：" + err.Error()
		return
	}
	var result application.RepositoryBatchResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		s.lastError = "批量仓库结果格式无效：" + err.Error()
		return
	}
	if result.Added == nil {
		result.Added = []string{}
	}
	if result.Skipped == nil {
		result.Skipped = []application.RepositoryBatchSkip{}
	}
	s.workspaceUnit.state.repositoryBatchOpen = false
	s.workspaceUnit.state.repositoryBatchResult = result
	s.workspaceUnit.state.repositoryBatchResultOpen = true
}
