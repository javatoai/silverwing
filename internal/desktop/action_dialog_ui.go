package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) actionDialog(p palette) {
	if s.renderTaskAppendDialog(p) || s.renderTaskCreationDialog(p) {
		return
	}
	if s.workspaceUnit.state.serviceEditor != nil {
		s.renderServiceEditorDialog(p)
		return
	}
	if !s.dialogOpen {
		return
	}
	c := ui.Current()
	size := c.Size()
	changed := s.desktopState().changes
	formKind, formMode := s.form.kind, s.form.mode
	open := ui.NewSignal(true)
	c.Post(func() {
		if s.dialogOpen && s.form.kind == formKind {
			s.observeSourceBranchForm()
		}
	})
	submit := func() {
		s.submitForm()
		s.refreshDesktop()
	}
	closeForm := func() {
		if !s.dialogOpen || s.form.kind != formKind || !s.captureActionFormMarkdown() {
			return
		}
		s.dialogOpen = false
		s.closeSourceBranchForm()
		s.closeActionFormMarkdown()
		open.Set(false)
		s.refreshDesktop()
	}
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.32)))
		panel.Key("action-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(1, min(680, size.Get().Width-48))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(1, min(720, size.Get().Height-32))) }),
			style.Padding(22), style.Gap(18), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18),
		).OnShortcut(ui.Cmd, ui.KeyS, submit)
		label(s.dialogTitle, 20, p.text).Style(style.FontWeight(600), style.NoShrink(true))
		ui.Divider().Style(style.NoShrink(true))
		ui.ScrollView().Key("action-dialog-body").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(18)).Children(func() {
			if formKind == "task.requirement-link" || formKind == "task.default-branch" {
				label(s.form.text, 12, p.text).Style(style.Width(style.Fill), style.Wrap(true))
			}
			for index := range s.form.fields {
				field := &s.form.fields[index]
				if (formMode == "service-add" || formMode == "service-edit") && field.key == "repositoryId" {
					continue
				}
				s.renderGenericActionField(p, field, formKind, changed)
			}
			switch formMode {
			case "service-add", "service-edit":
				s.serviceConfigurationSelection(p)
			case "task-create":
				s.taskCreateSelection(p)
			case "workspace-add":
				s.workspaceAddSelection(p)
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
			action("action-cancel", "close", "取消", p, false).OnClick(closeForm)
			submitLabel := "继续"
			if formKind == "task.requirement-link" {
				submitLabel = "关联需求"
			} else if formKind == "task.default-branch" {
				submitLabel = "保存默认分支"
			}
			action("action-submit", "arrow", submitLabel, p, true).OnClick(submit)
		})
	}, closeForm)
}

func (s *app) renderGenericActionField(p palette, field *formField, formKind string, changed ui.Reader[uint64]) {
	value := s.input("form:"+field.key, field.value)
	draft := ui.NewSignal(*value)
	ui.Watch(func() string { changed.Get(); return *value }, func(text, _ string) { draft.Set(text) })
	accept := func() {
		if next := draft.Peek(); next != *value {
			*value = next
			if extensionSourceForm(formKind) && field.key == "repositoryUrl" {
				s.observeSourceBranchForm()
			}
			s.refreshDesktop()
		}
	}
	var visible *ui.Signal[bool]
	if field.secret {
		preference := s.settingsBoolInput("form-secret:"+formKind+":"+field.key, false)
		visible = ui.NewSignal(*preference)
		ui.Watch(visible.Get, func(show, _ bool) { *preference = show })
	}

	ui.Column().Style(style.Gap(6)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label(field.label, 12, p.muted).Style(style.Grow(1))
			if visible != nil {
				ui.Button(func() string {
					if visible.Get() {
						return "隐藏"
					}
					return "显示"
				}).Key("form-secret-toggle-" + field.key).
					OnClick(func() { visible.Set(!visible.Peek()) })
			}
		})
		switch {
		case formKind == "task.requirement-link" && field.key == "requirementLink":
			s.renderTaskRequirementLinkPicker(p, field, value, draft, accept)
		case extensionSourceForm(formKind) && field.key == "ref":
			s.renderSourceBranchRef(p, field)
		case field.format == formFieldFileBody:
			ui.DynamicOn(func() bool {
				changed.Get()
				return formFieldUsesMarkdown(*field, *s.input("form:name", ""))
			}, func(bool) {
				if s.renderActionFormMarkdown(p, field) {
					return
				}
				actionFormTextArea(p, field, draft, accept)
			})
		case field.format == formFieldMarkdown:
			s.renderActionFormMarkdown(p, field)
		case field.multiline:
			actionFormTextArea(p, field, draft, accept)
		case len(field.options) > 0:
			ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
				for _, choice := range field.options {
					formChoice(p, "form-"+field.key+"-"+choice, choice, func() bool { return draft.Get() == choice }, func() {
						draft.Set(choice)
						accept()
					})
				}
			})
		case formKind == "repository.add" && field.key == "path":
			ui.Row().Style(style.Gap(7)).Children(func() {
				ui.TextInput(draft).Placeholder(field.label).OnChange(accept).
					Key("action-form-"+field.key).Style(style.Grow(1), style.Height(40))
				action("repository-add-browse", "folder", "浏览仓库目录", p, false).OnClick(func() {
					s.pickNativePath("选择本地 Git 仓库", draft.Peek(), true, nil, func(path string) {
						draft.Set(path)
						accept()
					})
				})
			})
		default:
			input := ui.TextInput(draft).Placeholder(firstNonEmpty(field.placeholder, field.label)).OnChange(accept)
			if visible != nil {
				input.Password(func() bool { return !visible.Get() })
			}
			input.Key("action-form-"+field.key).Style(style.Width(style.Fill), style.Height(40))
		}

		errorText := func() string { changed.Get(); return field.error }
		ui.Show(func() bool { return errorText() != "" }, func() {
			ui.Text(errorText).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true))
		})
	})
	if formKind == "skills.sources/save" && field.key == "repositoryUrl" {
		requests := s.ensureSettingsExtensionRequests()
		ui.Show(func() bool { changed.Get(); return requests.branchLoading }, func() {
			label("正在读取远程分支…", 11, p.muted)
		})
		branchError := func() string { changed.Get(); return requests.branchError }
		ui.Show(func() bool { return branchError() != "" }, func() {
			ui.Text(branchError).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true)).Selectable()
		})
		action("source-read-branches", "branch", "读取远程分支", p, false).
			OnClick(func() { s.requestSourceBranches(true); s.refreshDesktop() })
	}
}

func actionFormTextArea(p palette, field *formField, draft *ui.Signal[string], accept func()) {
	ui.TextArea(draft).OnChange(accept).Key("action-form-"+field.key).Style(
		style.Width(style.Fill), style.Height(160), style.Padding(12), style.Background(p.surface),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8),
	)
}

func formChoice(p palette, key, title string, selected func() bool, choose func()) {
	ui.ButtonBase().Key(key).Label(title).Checked(selected).Style(
		style.Height(32), style.Padding(0, 12), style.Radius(18),
		style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line),
		style.Hover(style.Background(p.soft)),
		style.When(selected, style.Background(p.selected), style.BorderColor(p.selected)),
	).Children(func() {
		label(title, 12, p.text).Style(style.NoWrap(true))
	}).OnClick(choose)
}

func (s *app) taskCreateSelection(p palette) {
	changed := s.desktopState().changes
	ui.Column().Style(style.Gap(9)).Children(func() {
		label("选择服务模块", 12, p.muted)
		ui.ScrollView().Style(style.Height(220), style.Width(style.Fill), style.Padding(8), style.Gap(6), style.Background(p.soft), style.Radius(10)).Children(func() {
			services := s.serviceCatalog().ordered
			if len(services) == 0 {
				emptyPanel(p, "还没有服务", "先在仓库页面添加本地 Git 仓库。")
				return
			}
			for _, service := range services {
				id := service.ID
				if !s.serviceEnabled(id) {
					continue
				}
				selected := func() bool { changed.Get(); return s.taskUnit.state.taskServices[id] }
				ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(5), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
					button := ui.ButtonBase().Key("task-create-service-"+id).Style(style.Width(style.Fill), style.Height(30)).Label(service.Name)
					button.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							ui.DynamicOn(selected, func(active bool) { icon(map[bool]string{true: "check", false: "plus"}[active], 14, p.blue) })
							label(service.Name, 12, p.text).Style(style.Grow(1), style.SingleLine(true))
							label(id, 10, p.muted).Style(style.SingleLine(true))
						})
					})
					button.OnClick(func() {
						s.toggleTaskService(service)
						s.refreshDesktop()
					})
					ui.Show(selected, func() {
						for _, module := range service.Modules {
							moduleSelected := func() bool { changed.Get(); return s.taskUnit.state.taskModules[id][module.ID] }
							moduleID := module.ID
							moduleName := module.Name
							moduleButton := ui.ButtonBase().Key("task-create-module-"+id+"-"+moduleID).Style(style.Height(28), style.Width(style.Fill), style.Padding(0, 26)).Label(moduleName)
							moduleButton.Children(func() {
								ui.Row().Style(style.Gap(7)).Children(func() {
									ui.Show(moduleSelected, func() { icon("check", 12, p.blue) })
									label(moduleName, 11, p.text).Style(style.Grow(1))
									if module.MasterBranch != "" {
										label(module.MasterBranch, 10, p.muted)
									}
								})
							})
							moduleButton.OnClick(func() {
								s.toggleTaskModule(id, moduleID, len(service.Modules))
								s.refreshDesktop()
							})
						}
						if len(service.Modules) == 0 {
							label("此服务没有可选择的模块。", 11, p.muted).Style(style.Padding(20, 0))
						}
					})
				})
			}
		})
	})
}

func (s *app) serviceConfigurationSelection(p palette) {
	repositoryID := s.input("form:repositoryId", "")
	selected := ui.NewSignal(*repositoryID)
	ui.Column().Style(style.Gap(6)).Children(func() {
		label("仓库", 12, p.muted)
		ui.Row().Style(style.Gap(6)).Children(func() {
			for _, repository := range s.snapshot.Repositories {
				name := firstNonEmpty(repository.Name, repository.ID)
				formChoice(p, "service-repository-"+repository.ID, name, func() bool { return selected.Get() == repository.ID }, func() {
					*repositoryID = repository.ID
					selected.Set(repository.ID)
				})
			}
		})
	})
}

func (s *app) workspaceAddSelection(p palette) {
	changed := s.desktopState().changes
	t := s.taskUnit.taskByID(s.form.taskID)
	ui.Column().Style(style.Gap(8)).Children(func() {
		label("选择要添加的服务模块", 12, p.muted)
		ui.ScrollView().Style(style.Height(210), style.Width(style.Fill), style.Padding(8), style.Gap(7), style.Background(p.soft), style.Radius(10)).Children(func() {
			found := false
			for _, service := range s.serviceCatalog().ordered {
				serviceID := service.ID
				if !s.serviceEnabled(serviceID) {
					continue
				}
				available := s.availableModules(t, service)
				if len(available) == 0 {
					continue
				}
				found = true
				selected := func() bool { changed.Get(); return serviceID == s.workspaceUnit.state.workspaceAddServiceID }
				ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(5), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
					button := ui.ButtonBase().Key("workspace-add-service-"+serviceID).Style(style.Width(style.Fill), style.Height(30)).Label(service.Name)
					button.Children(func() {
						ui.Row().Style(style.Gap(8)).Children(func() {
							ui.DynamicOn(selected, func(active bool) { icon(map[bool]string{true: "check", false: "plus"}[active], 14, p.blue) })
							label(service.Name, 12, p.text).Style(style.Grow(1), style.SingleLine(true))
						})
					})
					button.OnClick(func() {
						if selected() {
							s.setWorkspaceAddSelection("", "")
						} else {
							s.setWorkspaceAddSelection(serviceID, available[0].ID)
						}
						s.refreshDesktop()
					})
					ui.Show(selected, func() {
						for _, module := range available {
							moduleSelected := func() bool { changed.Get(); return module.ID == s.workspaceUnit.state.workspaceAddModuleID }
							moduleID, moduleName := module.ID, module.Name
							moduleButton := ui.ButtonBase().Key("workspace-add-module-"+serviceID+"-"+moduleID).Style(style.Width(style.Fill), style.Height(28), style.Padding(0, 26)).Label(moduleName)
							moduleButton.Style(style.When(moduleSelected, style.Background(p.selected)))
							moduleButton.Children(func() {
								ui.Row().Style(style.Gap(7)).Children(func() {
									ui.Show(moduleSelected, func() { icon("check", 12, p.blue) })
									label(moduleName, 11, p.text).Style(style.Grow(1))
									if module.MasterBranch != "" {
										label(module.MasterBranch, 10, p.muted)
									}
								})
							})
							moduleButton.OnClick(func() {
								s.setWorkspaceAddSelection(serviceID, moduleID)
								s.refreshDesktop()
							})
						}
					})
				})
			}
			if !found {
				emptyPanel(p, "没有可添加的模块", "已添加的模块会从候选项中隐藏。")
			}
		})
	})
}
