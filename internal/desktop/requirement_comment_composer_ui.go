package desktop

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

type commentComposerPresentation struct {
	name, stage, errorText, editorID              string
	locked, blocked, running, pending, canPublish bool
	hideWhileRunning, conflict, dirty, hasContent bool
	attachment                                    *domain.CommentDraftAsset
	images                                        []domain.CommentDraftAsset
}

func (s *app) commentComposerPresentation(state *requirementCommentComposer) commentComposerPresentation {
	locked := !state.loaded || state.draft.Pending() || state.running && state.operation != "save" && state.operation != "import-images"
	view := commentComposerPresentation{
		name: firstNonEmpty(state.draft.Item.Title, state.url), errorText: state.errorText,
		locked: locked, running: state.running, blocked: locked || state.running || state.dirty || commentImportHasResources(state) || s.confirmationDialog != nil,
		pending: state.draft.Pending(), canPublish: commentComposerCanPublish(state),
		hideWhileRunning: state.running && state.operation != "save", dirty: state.dirty, hasContent: state.draft.HasContent(),
		conflict: state.draft.Edit != nil && state.draft.Edit.Conflict, images: commentLegacyPendingImages(state.draft),
	}
	if state.loaded {
		view.editorID = "comment-draft:" + state.draft.ID
	}
	if state.draft.Attachment != nil {
		attachment := *state.draft.Attachment
		view.attachment = &attachment
	}
	if view.hideWhileRunning {
		view.stage = state.progress.Stage
		if view.stage == "" {
			view.stage = map[string]string{"load": "读取草稿", "publish": "准备发布", "check": "核对发布结果"}[state.operation]
			if state.editCommentID != "" {
				view.stage = map[string]string{"load": "读取原评论", "reload": "读取原评论", "publish": "准备保存", "check": "核对修改结果"}[state.operation]
			}
			view.stage = firstNonEmpty(view.stage, "准备文件")
		}
		if state.progress.Total > 0 {
			view.stage += fmt.Sprintf(" · 已上传 %d／%d", state.progress.Completed, state.progress.Total)
		}
	}
	return view
}

func (s *app) currentRequirementCommentComposer() *requirementCommentComposer {
	composers := s.requirementUnit.state.commentComposers
	if composers == nil || !s.commentComposerCurrent(composers.active) || !composers.active.open {
		return nil
	}
	return composers.active
}

func (s *app) syncRequirementCommentComposer() {
	dialog := s.requirementUnit.state.commentComposerDialog
	if dialog == nil {
		return
	}
	state := s.currentRequirementCommentComposer()
	if state != nil && state.presentation != nil {
		content := s.commentComposerPresentation(state)
		if state.markdown != nil {
			state.markdown.readOnly = content.locked
		}
		state.presentation.Set(content)
	}
	dialog.Set(state)
}

func (s *app) renderRequirementCommentComposer(p palette) {
	c := ui.Current()
	requirements := &s.requirementUnit.state
	if requirements.commentComposerDialog == nil {
		requirements.commentComposerDialog = ui.NewSignal(s.currentRequirementCommentComposer())
	}
	ui.DynamicOn(requirements.commentComposerDialog.Get, func(state *requirementCommentComposer) {
		if state == nil {
			return
		}
		view := ui.NewSignalFunc(s.commentComposerPresentation(state), func(a, b commentComposerPresentation) bool {
			return reflect.DeepEqual(a, b)
		})
		state.presentation = view
		ui.OnCleanup(func() {
			if state.presentation == view {
				state.presentation = nil
			}
		})
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(on, _ bool) {
			if on {
				return
			}
			s.hideRequirementCommentComposer(state)
			if state.open {
				// IME may still own the buffer. Keep this editor until it can
				// capture the user's current input.
				open.Set(true)
			}
			c.Post(s.refreshRequirementDesktop)
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			s.mountRequirementCommentComposer(c, p, state, view, open, backdrop, panel)
		})
	})
}

func (s *app) mountRequirementCommentComposer(c *ui.Context, p palette, state *requirementCommentComposer, view *ui.Signal[commentComposerPresentation], open *ui.Signal[bool], backdrop, panel ui.Element) {
	editing := state.editCommentID != ""
	title, dialogLabel := "添加评论", "添加需求评论弹窗"
	if editing {
		title, dialogLabel = "编辑评论", "编辑需求评论弹窗"
	}
	backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
	panel.Key("requirement-comment-composer").Label(dialogLabel).
		Style(style.Width(func() style.Length { return style.Px(max(1, min(900, c.Size().Get().Width-32))) }),
			style.Height(func() style.Length { return style.Px(max(1, min(760, c.Size().Get().Height-32))) }),
			style.Padding(20), style.Gap(14), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16))
	blocked := func() bool { return view.Get().blocked }
	panel.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(5), style.NoShrink(true)).Children(func() {
			label(title, 18, p.text).Style(style.FontWeight(600))
			requirementText(func() string { return view.Get().name }, 13, p.text).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.NoShrink(true)).Children(func() {
			ui.Spacer().Style(style.Grow(1))
			requirementProgressButton(p, "comment-add-images", "添加图片", false).Disabled(blocked).OnClick(func() {
				s.chooseCommentFiles(state, true)
				s.refreshRequirementDesktop()
			})
			requirementProgressButton(p, "comment-paste-image", "粘贴截图", false).Disabled(blocked).OnClick(func() {
				s.pasteCommentScreenshot(state)
				s.refreshRequirementDesktop()
			})
			requirementProgressButton(p, "comment-add-attachment", "添加附件", false).
				Disabled(func() bool { return blocked() || view.Get().attachment != nil }).OnClick(func() {
				s.chooseCommentFiles(state, false)
				s.refreshRequirementDesktop()
			})
		})
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Gap(10)).Children(func() {
			ui.DynamicOn(func() string { return view.Get().editorID }, func(string) {
				s.renderCommentMarkdownEditor(p, state, func() bool { return view.Get().locked })
			})
			ui.Show(func() bool { return len(view.Get().images) > 0 }, func() {
				ui.ScrollView().Key("comment-legacy-pending-images").Style(style.Width(style.Fill), style.MinHeight(0), style.MaxHeight(120)).Children(func() {
					ui.For(func() []domain.CommentDraftAsset { return view.Get().images },
						func(asset domain.CommentDraftAsset) string { return asset.ID }, func(asset domain.CommentDraftAsset) {
							ui.Row().Key("legacy-image-"+asset.ID).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
								label("待核对图片 · "+asset.Name, 12, p.muted).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
								ui.Button("查看图片").Label("待核对图片：" + asset.Name).Disabled(asset.LocalPath == "").OnClick(func() {
									if s.commentComposerCurrent(state) && state.draft.Pending() {
										s.openMarkdownLocalImageViewer(state.markdown, asset.LocalPath)
										s.refreshRequirementDesktop()
									}
								})
							})
						})
				})
			})
			ui.Show(func() bool { return view.Get().attachment != nil }, func() {
				ui.ScrollView().Key("comment-staged-files").Style(style.Width(style.Fill), style.MinHeight(0), style.MaxHeight(145), style.Gap(6)).
					Label("评论图片及附件").Children(func() {
					ui.Dynamic(func() {
						if attachment := view.Get().attachment; attachment != nil {
							s.renderCommentDraftAsset(p, state, *attachment, blocked)
						}
					})
				})
			})
		})
		s.renderRequirementCommentComposerFooter(p, state, view, open, editing)
	})
}

func (s *app) renderRequirementCommentComposerFooter(p palette, state *requirementCommentComposer, view *ui.Signal[commentComposerPresentation], open *ui.Signal[bool], editing bool) {
	primary, discard, check := "发布评论", "清空草稿", "核对发布结果"
	pendingMessage := "发布结果待核对，请先核对原需求中的评论。"
	if editing {
		primary, discard, check = "保存修改", "放弃修改", "核对修改结果"
		pendingMessage = "修改结果待核对，请先核对原评论；不会自动重新保存。"
	}
	blocked := func() bool { return view.Get().blocked }
	running := func() bool { return view.Get().running }
	pending := func() bool { return view.Get().pending }
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.NoShrink(true)).Children(func() {
		ui.Show(func() bool { return view.Get().stage != "" }, func() {
			requirementText(func() string { return view.Get().stage }, 12, p.blue).Style(style.Width(style.Fill), style.Wrap(true))
		})
		ui.Show(pending, func() {
			label(pendingMessage, 12, p.amber).Style(style.Width(style.Fill), style.Wrap(true))
		}, func() {
			ui.Show(func() bool { return editing && view.Get().conflict }, func() {
				label("原评论已在远端修改，本地修改已保留。", 12, p.amber).Style(style.Width(style.Fill), style.Wrap(true))
			})
		})
		hasError := func() bool { return view.Get().errorText != "" }
		ui.Show(hasError, func() {
			ui.ScrollView().Key("comment-error-details").Style(style.Width(style.Fill), style.MinHeight(0), style.MaxHeight(90)).Children(func() {
				requirementText(func() string { return view.Get().errorText }, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End)).Children(func() {
			ui.Show(pending, func() {
				requirementProgressButton(p, "comment-check-result", check, false).Disabled(running).OnClick(func() {
					s.startCommentComposerJob(state, "check", nil)
					s.refreshRequirementDesktop()
				})
				requirementProgressButton(p, "comment-open-original", "打开原需求", false).OnClick(func() {
					s.dispatchIndependentSystemOpen(application.Action{Kind: "system.open", Path: state.url})
				})
				if !editing {
					requirementProgressButton(p, "comment-allow-retry", "重新发布…", false).Disabled(running).OnClick(func() {
						s.confirmCommentDraftChange(state, true)
						s.refreshRequirementDesktop()
					})
				}
			}, func() {
				requirementProgressButton(p, "comment-clear-draft", discard, false).
					Disabled(func() bool { return blocked() || (!editing && !view.Get().hasContent) }).OnClick(func() {
					s.confirmCommentDraftChange(state, false)
					s.refreshRequirementDesktop()
				})
				ui.Show(func() bool { return editing && view.Get().conflict }, func() {
					requirementProgressButton(p, "comment-reload-original", "重新载入原评论", false).Disabled(blocked).OnClick(func() {
						s.confirmReloadCommentEdit(state)
						s.refreshRequirementDesktop()
					})
				})
				ui.Show(hasError, func() {
					requirementProgressButton(p, "comment-retry-local", "重试", false).Disabled(running).OnClick(func() {
						op := "load"
						if state.dirty {
							op = "save"
						}
						s.startCommentComposerJob(state, op, nil)
						s.refreshRequirementDesktop()
					})
				})
			})
			requirementProgressButton(p, "comment-composer-hide", func() string {
				if view.Get().hideWhileRunning {
					return "收起"
				}
				return "关闭"
			}, false).OnClick(func() { open.Set(false) })
			ui.Show(func() bool { return !pending() }, func() {
				ui.ButtonBase().Key("comment-publish").Label(primary).
					Disabled(func() bool { return !view.Get().canPublish }).OnClick(func() {
					s.startCommentComposerJob(state, "publish", nil)
					s.refreshRequirementDesktop()
				}).
					Style(style.Height(34), style.Padding(0, 16), style.Align(style.Center), style.Justify(style.Center), style.Radius(20),
						style.Background(p.blue), style.BorderWidth(1), style.BorderColor(p.blue), style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.text))).
					Children(func() {
						color := style.Hex("#FFFFFF")
						if s.dark {
							color = p.bg
						}
						label(primary, 13, color).Style(style.NoWrap(true))
					})
			})
		})
	})
}

func (s *app) hideRequirementCommentComposer(state *requirementCommentComposer) {
	if !s.captureCommentMarkdownInput(state) {
		state.open = true
		return
	}
	state.open = false
	if state.dirty && !state.running && !state.draft.Pending() {
		s.startCommentComposerJob(state, "save", nil)
	}
}

func (s *app) renderCommentDraftAsset(p palette, state *requirementCommentComposer, a domain.CommentDraftAsset, blocked func() bool) {
	ui.Column().Key("comment-file-"+a.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			label(fmt.Sprintf("附件 · %s · %s", a.Name, commentFileSize(a.Size)), 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
			requirementProgressButton(p, "comment-remove-"+a.ID, "移除", false).Disabled(blocked).OnClick(func() {
				s.startCommentComposerJob(state, "remove", map[string]any{"assetID": a.ID})
				s.refreshRequirementDesktop()
			})
		})
		if a.Error != "" {
			label(a.Error, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true))
		}
	})
}

func commentFileSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
}

// Reconciliation must retain the exact legacy body and upload credentials.
// Its append-only images remain available through explicit read-only controls.
func commentLegacyPendingImages(draft domain.RequirementCommentDraft) []domain.CommentDraftAsset {
	if !draft.Pending() {
		return nil
	}
	var images []domain.CommentDraftAsset
	for _, asset := range draft.Images {
		if asset.MarkdownRef == "" && (asset.OriginalURL == "" || !strings.Contains(draft.Content, asset.OriginalURL)) {
			images = append(images, asset)
		}
	}
	return images
}
