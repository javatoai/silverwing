package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderTaskCreationRequirements(p palette) {
	form := s.taskUnit.state.taskCreation
	state := form.requirements
	view := form.view
	if state == nil || state.closed {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		label("需求", 12, p.muted)
		var combo *ui.ComboboxParts
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			combo = ui.ComboboxBase(view.requirement).HighlightFirstOnType()
			input := combo.Input
			input.Placeholder("可留空，或粘贴需求链接 / 搜索标题")
			input.Key("task-create-requirement").Label("需求链接或搜索").Style(taskComboboxInputStyle(p, 36)).Tooltip(func() string {
				_ = view.revision.Get()
				return firstNonEmpty(taskCreationRequirementTitle(form.draft.RequirementTitle), state.selectedTitle, "粘贴完整需求链接或输入标题搜索")
			})
			input.OnChange(func() {
				state.query = view.requirement.Peek()
				s.editTaskCreationRequirementInput()
				s.taskCreationViewChanged()
			})
			taskCreationFocus(view, input.Element, func() bool { return form.taskFieldFocus == "requirement" }, func() { form.taskFieldFocus = "" })
			drawTaskComboboxChevron(input.Element, p)
			ui.Show(func() bool {
				_ = view.revision.Get()
				return state.hasWorkItemLink()
			}, func() {
				text := func() string {
					_ = view.revision.Get()
					if state.linkReadError != "" {
						return "重试读取需求"
					}
					return "重新读取需求"
				}
				iconButton("task-create-requirement-link-refresh", "refresh", text(), p).Label(text).Tooltip(text).
					Disabled(func() bool { _ = view.revision.Get(); return form.draft.MetadataLoading }).OnClick(func() {
					s.startTaskCreationRequirementRead(form, state, true)
					s.taskCreationViewChanged()
				})
			}, func() {
				text := func() string {
					_ = view.revision.Get()
					if state.candidatesError != "" {
						return "重试读取需求候选"
					}
					return "刷新需求候选"
				}
				iconButton("task-create-requirement-candidate-refresh", "refresh", text(), p).Label(text).Tooltip(text).
					Disabled(func() bool { _ = view.revision.Get(); return state.candidatesLoading }).OnClick(func() {
					state.candidatesLoaded = false
					state.candidatesError, state.candidatesWarning = "", ""
					s.startTaskCreationRequirementCandidates(form, state)
					s.taskCreationViewChanged()
				})
			})
		})
		ui.Watch(combo.Open, func(open, _ bool) {
			if state.candidatesOpen != open {
				state.candidatesOpen = open
				s.taskCreationViewChanged()
			}
		})
		ui.Watch(func() bool {
			_ = view.revision.Get()
			return combo.Filtering() && state.hasWorkItemLink()
		}, func(close, _ bool) {
			if close {
				combo.Close()
			}
		})
		combo.Popup(func(panel ui.Element) {
			panel.Style(taskComboboxPopupStyle(p, 280))
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(272), style.Padding(2), style.Gap(3)).Children(func() {
				ui.For(func() []taskCreationRequirementCandidate {
					_ = view.revision.Get()
					return filterTaskCreationRequirementCandidates(state.candidates, combo.Filter())
				}, func(item taskCreationRequirementCandidate) taskCreationRequirementCandidate { return item }, func(candidate taskCreationRequirementCandidate) {
					combo.Item(candidate.URL).Style(taskComboboxOptionStyle(p), style.Height(46), style.Padding(6, 8)).
						OnClick(func() {
							s.selectTaskCreationRequirementCandidate(candidate)
							s.taskCreationViewChanged()
						}).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
							label(firstNonEmpty(candidate.Title, "未读取到需求标题"), 11, p.text).Style(style.SingleLine(true)).Tooltip(candidate.Title)
							label(candidate.URL, 9, p.muted).Style(style.SingleLine(true)).Tooltip(candidate.URL)
						})
					})
				})
				combo.Empty(func() {
					taskCreationText(func() string {
						_ = view.revision.Get()
						switch {
						case state.candidatesLoading:
							return "正在读取需求候选…"
						case len(form.config.MeegleProjects) == 0:
							return "未配置 Meegle 项目，可直接填写完整链接。"
						default:
							return "没有匹配的需求，可直接填写完整链接。"
						}
					}, 10, p.muted).Style(style.Padding(6, 8), style.Wrap(true))
				})
			})
		})
		taskCreationDescription(func() string {
			_ = view.revision.Get()
			if state.inputIsQuery {
				return ""
			}
			return firstNonEmpty(taskCreationRequirementTitle(form.draft.RequirementTitle), state.selectedTitle)
		}, 11, p.muted)
		ui.Show(func() bool { _ = view.revision.Get(); return state.inputIsQuery }, func() {
			label("请选择匹配需求，或填写完整需求链接。", 10, p.muted).Style(style.Wrap(true))
		})
		ui.Show(func() bool { _ = view.revision.Get(); return state.hasWorkItemLink() && form.draft.MetadataLoading }, func() {
			label("正在读取需求…", 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
		})
		taskCreationDescription(func() string {
			_ = view.revision.Get()
			if state.hasWorkItemLink() {
				if state.linkReadError != "" {
					return "读取需求失败：" + state.linkReadError
				}
				return ""
			}
			return firstNonEmpty(state.candidatesError, state.candidatesWarning)
		}, 10, p.amber)
	})
}

func taskCreationRequirementTitle(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func filterTaskCreationRequirementCandidates(values []taskCreationRequirementCandidate, query string) []taskCreationRequirementCandidate {
	if strings.TrimSpace(query) == "" {
		return values
	}
	needle := strings.ToLower(query)
	filtered := make([]taskCreationRequirementCandidate, 0, len(values))
	for _, candidate := range values {
		if strings.Contains(strings.ToLower(candidate.Title), needle) || strings.Contains(strings.ToLower(candidate.URL), needle) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}
