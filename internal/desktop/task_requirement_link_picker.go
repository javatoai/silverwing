package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/domain"
)

type requirementCandidateChoice struct {
	identity requirementListIdentity
	url      string
}

// Combobox.Item writes its value before invoking OnClick. Give this widget
// a private placeholder so the form only accepts a URL after account validation.
const taskRequirementCandidatePlaceholder = "\uE000"

func (s *app) bindTaskRequirementCandidateInput(combo *ui.ComboboxParts, draft *ui.Signal[string], accept func()) {
	combo.Input.OnChange(func() {
		text := draft.Peek()
		if text == taskRequirementCandidatePlaceholder {
			return
		}
		if candidate := s.form.requirementCandidate; candidate != nil && !sameRequirementReaderLink(text, candidate.url) {
			s.form.requirementCandidate = nil
		}
		accept()
	})
}

func (s *app) taskRequirementCandidateOption(combo *ui.ComboboxParts, draft *ui.Signal[string], value *string, candidate requirementCandidateChoice, current func() bool, rejected func()) ui.Element {
	return combo.Item(taskRequirementCandidatePlaceholder).OnClick(func() {
		if !current() || candidate.identity != s.currentRequirementListIdentity() {
			draft.Set(*value)
			rejected()
			return
		}
		s.form.requirementCandidate = &candidate
		*value = strings.TrimSpace(candidate.url)
		draft.Set(*value)
		s.refreshDesktop()
	})
}

func (s *app) renderTaskRequirementLinkPicker(p palette, field *formField, value *string, draft *ui.Signal[string], accept func()) {
	scope := s.form.taskScope
	if scope == nil {
		return
	}
	current := func() bool {
		return s.dialogOpen && s.form.kind == "task.requirement-link" && s.form.taskScope == scope && s.taskMenuScopeCurrent(*scope)
	}
	changes := s.desktopState().changes
	identity := ui.NewMemo(func() requirementListIdentity {
		_ = changes.Get()
		return s.currentRequirementListIdentity()
	})
	items := ui.NewSignalFunc([]taskCreationRequirementCandidate(nil), nil)
	message := ui.NewSignal("")
	loading := ui.NewSignal(false)
	loaded := false
	var read *asyncjob.Lease
	cancel := func() {
		if read != nil {
			read.Cancel()
			read = nil
		}
		loading.Set(false)
	}
	ui.OnCleanup(cancel)
	reload := func() {
		if !current() || read != nil || s.backend == nil || s.win == nil || s.win.IsDestroyed() {
			return
		}
		if len(s.readConfigArray("meegleProjects")) == 0 {
			loaded = true
			message.Set("未配置 Meegle 项目，可直接粘贴需求链接。")
			return
		}
		account, confirmed, err := taskCreationExpectedRequirementIdentity(s)
		if err != nil {
			message.Set(err.Error())
			return
		}
		lease, err := s.foregroundGroup().Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
		if err != nil {
			message.Set(err.Error())
			return
		}
		read = lease
		loading.Set(true)
		message.Set("")
		requestIdentity := identity.Peek()
		win, backend := s.win, s.backend
		go func() {
			defer lease.Complete(nil)
			result, err := readTaskRequirementCandidates(lease.Context(), backend, account, confirmed)
			if win.IsDestroyed() {
				return
			}
			s.postDesktop(win, func() {
				if read != lease || !current() || s.currentRequirementListIdentity() != requestIdentity || lease.Context().Err() != nil {
					return
				}
				read = nil
				loading.Set(false)
				loaded = true
				if err != nil {
					items.Set(nil)
					message.Set(err.Error())
					var changed *application.RequirementIdentityChangedError
					if errors.As(err, &changed) {
						s.applyRequirementListIdentityFailure(changed.Snapshot, err)
					}
					return
				}
				data := mapData(result.Data)
				candidates, decodeErr := decodeTaskRequirementCandidates(data)
				if decodeErr != nil {
					message.Set("读取需求候选失败：" + decodeErr.Error())
					items.Set(nil)
					return
				}
				items.Set(candidates)
				if failures, _ := decodeData[taskCreationRequirementFailure](data["failures"]); len(failures) > 0 {
					message.Set(fmt.Sprintf("%d 项查询失败，可重试或粘贴需求链接。", len(failures)))
				}
			})
		}()
	}
	ui.Watch(identity.Get, func(_, _ requirementListIdentity) {
		cancel()
		message.Set("")
		items.Set(nil)
		loaded = false
	})
	var combo *ui.ComboboxParts
	ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
		combo = ui.ComboboxBase(draft).HighlightFirstOnType()
		combo.Input.Placeholder("粘贴需求链接或搜索标题、编号").
			Key("action-form-" + field.key).Label("需求链接或搜索").Style(taskComboboxInputStyle(p, 36))
		s.bindTaskRequirementCandidateInput(combo, draft, accept)
		drawTaskComboboxChevron(combo.Input.Element, p)
		iconButton("task-requirement-candidates-refresh", "refresh", "刷新需求候选", p).
			Disabled(loading.Get).OnClick(reload)
	})
	ui.Watch(combo.Open, func(open, _ bool) {
		if open && !loaded && domain.ParseFeishuWorkItemLink(draft.Peek()) == nil {
			reload()
		}
	})
	ui.Watch(func() bool { return combo.Filtering() && domain.ParseFeishuWorkItemLink(draft.Get()) != nil }, func(valid, _ bool) {
		if valid {
			combo.Close()
		}
	})
	combo.Popup(func(panel ui.Element) {
		panel.Style(taskComboboxPopupStyle(p, 280))
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(260), style.Gap(3), style.Padding(2)).Children(func() {
			ui.For(func() []taskCreationRequirementCandidate {
				return filterTaskCreationRequirementCandidates(items.Get(), combo.Filter())
			}, func(item taskCreationRequirementCandidate) taskCreationRequirementCandidate { return item }, func(item taskCreationRequirementCandidate) {
				candidate := requirementCandidateChoice{identity: identity.Peek(), url: item.URL}
				s.taskRequirementCandidateOption(combo, draft, value, candidate, current, func() {
					message.Set("Meegle 账号或项目已变化，请刷新需求候选后重选。")
				}).Style(taskComboboxOptionStyle(p), style.Height(46), style.Padding(6, 8)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
						label(firstNonEmpty(item.Title, "未命名需求"), 11, p.text).Style(style.SingleLine(true)).Tooltip(item.Title)
						label(item.URL, 9, p.muted).Style(style.SingleLine(true)).Tooltip(item.URL)
					})
				})
			})
			combo.Empty(func() {
				requirementText(func() string {
					if loading.Get() {
						return "正在读取需求候选…"
					}
					return firstNonEmpty(message.Get(), "没有匹配项，可粘贴完整需求链接。")
				}, 11, p.muted).Style(style.Padding(6, 8), style.Wrap(true))
			})
		})
	})
	ui.Show(func() bool { return message.Get() != "" && !loading.Get() }, func() {
		requirementText(message.Get, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
	})
}
