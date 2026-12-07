package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionDiffDialog struct {
	Open                                              bool
	Title, SourceRef, TargetRef, SourceSHA, TargetSHA string
	Home, Scope, BatchID                              string
	Incoming                                          bool
	View                                              *productionView
	Target                                            production.Target
	Preview                                           *production.Preview
	Review                                            workspaceHistoryState
	Commits                                           string
	Tab                                               string
	Generation                                        uint64
	cancel                                            context.CancelFunc
}

func (s *app) openProductionDiff(v *productionView, title, sourceRef, targetRef, sourceSHA, targetSHA string, incoming bool) {
	if !s.productionAvailable() || v == nil || v.Preview == nil || sourceSHA == "" || targetSHA == "" || s.page != "production" {
		return
	}
	state := s.ensureProduction()
	s.closeProductionDiff()
	d := &productionDiffDialog{Open: true, Title: title, SourceRef: sourceRef, TargetRef: targetRef, SourceSHA: sourceSHA, TargetSHA: targetSHA, Incoming: incoming,
		Home: s.snapshot.Home, Scope: productionConfigScope(s.settingsUnit.state.configJSON), BatchID: v.BatchID, View: v, Target: v.Preview.Target, Preview: v.Preview}
	d.Review = workspaceHistoryState{Open: true, Mode: "production", FileView: "tree", TaskSessionKey: fmt.Sprintf("production-diff-%p", d), CompareMode: workspaceReviewMainline}
	d.Review.DiffBaseLabel, d.Review.DiffTargetLabel, d.Review.FileContentLabel = targetRef, "源提交 · "+sourceRef, "源提交内容"
	if incoming {
		d.Review.DiffBaseLabel = "合并基点"
	}
	d.Review.FileSelected = func(file workspace.CompareChange) { s.selectProductionDiffFile(d, file) }
	state.diffDialog = d
	s.requestProductionDiff(d, nil)
}

func (s *app) productionDiffCurrent(d *productionDiffDialog) bool {
	return d != nil && d.Open && d.View != nil && s.releaseUnit.state.production != nil && s.releaseUnit.state.production.diffDialog == d && s.productionAvailable() && s.page == "production" &&
		s.productionView() == d.View && s.snapshot.Home == d.Home && productionConfigScope(s.settingsUnit.state.configJSON) == d.Scope &&
		d.View.BatchID == d.BatchID && d.View.Preview != nil && d.View.Preview == d.Preview && d.View.Preview.Target == d.Target
}

func (s *app) closeProductionDiff() {
	if s.releaseUnit.state.production == nil || s.releaseUnit.state.production.diffDialog == nil {
		return
	}
	d := s.releaseUnit.state.production.diffDialog
	d.Open = false
	if d.cancel != nil {
		d.cancel()
	}
	s.releaseWorkspaceGitDiffSession(d.Review.DiffSessionID)
	d.Review.DiffSessionID = ""
	d.Review.resetWorkspaceDiffView()
	d.Review.Preview, d.Review.FileSelected = nil, nil
	s.releaseUnit.state.production.diffDialog = nil
}

func (s *app) selectProductionDiffFile(d *productionDiffDialog, file workspace.CompareChange) {
	if !s.productionDiffCurrent(d) {
		return
	}
	r := &d.Review
	r.resetWorkspaceDiffView()
	r.SelectedPath, r.SelectedOldPath, r.SelectedKind = file.Path, file.OldPath, workspaceGitChangeKind(file.Kind)
	r.Preview, r.PreviewMode, r.Error = nil, "", ""
	r.PreviewStartedAt, r.PreviewFirstFrame = time.Now(), false
	s.requestProductionDiff(d, &file)
}

// Diff reads have their own cancellation/generation and never enter the task
// request router or mutate the production view's current write operation.
func (s *app) requestProductionDiff(d *productionDiffDialog, file *workspace.CompareChange) {
	defer s.publishProductionPresentation()
	if !s.productionDiffCurrent(d) || s.backend == nil {
		return
	}
	state := s.releaseUnit.state.production
	window := state.window
	if s.win != nil {
		window = s.win
	}
	if window == nil || window.IsDestroyed() {
		return
	}
	if d.cancel != nil {
		d.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	d.cancel = cancel
	d.Generation++
	generation := d.Generation
	d.Review.Error = ""
	d.Review.FilesLoading, d.Review.PreviewLoading = file == nil, file != nil
	action := application.Action{Kind: "production.diff-files", Payload: map[string]any{"target": d.Target, "sourceSha": d.SourceSHA, "targetSha": d.TargetSHA, "incoming": d.Incoming, "retainSession": true}}
	if file != nil {
		action.Kind, action.Path = "production.diff-preview", file.Path
		action.Payload["oldPath"], action.Payload["fileKind"] = file.OldPath, file.Kind
		action.Payload["sessionId"] = d.Review.DiffSessionID
	}
	worker := &productionWorker{cancel: cancel, done: make(chan struct{})}
	state.mu.Lock()
	if state.closed {
		state.mu.Unlock()
		cancel()
		return
	}
	state.workers[worker] = struct{}{}
	state.mu.Unlock()
	backend := s.backend
	go func() {
		defer func() {
			cancel()
			state.mu.Lock()
			delete(state.workers, worker)
			close(worker.done)
			state.mu.Unlock()
		}()
		result, err := backend.Dispatch(ctx, action)
		var data production.DiffResult
		if result.Data != nil {
			if direct, ok := result.Data.(production.DiffResult); ok {
				data = direct
			} else {
				var raw []byte
				var decodeErr error
				raw, decodeErr = json.Marshal(result.Data)
				if decodeErr == nil {
					decodeErr = json.Unmarshal(raw, &data)
				}
				err = errors.Join(err, decodeErr)
			}
		}
		if window.IsDestroyed() {
			if file == nil {
				s.releaseWorkspaceGitDiffSession(data.Files.SessionID)
			}
			return
		}
		s.postDesktop(window, func() {
			defer s.publishProductionPresentation()
			state.mu.Lock()
			closed := state.closed
			state.mu.Unlock()
			if closed || !s.productionDiffCurrent(d) || d.Generation != generation {
				if file == nil {
					s.releaseWorkspaceGitDiffSession(data.Files.SessionID)
				}
				return
			}
			r := &d.Review
			r.FilesLoading, r.PreviewLoading = false, false
			if err != nil {
				if file == nil {
					s.releaseWorkspaceGitDiffSession(data.Files.SessionID)
				}
				r.Error = err.Error()
				window.Invalidate()
				return
			}
			if data.Files.TargetCommit != d.SourceSHA || data.Files.BaseCommit == "" || !d.Incoming && data.Files.BaseCommit != d.TargetSHA {
				if file == nil {
					s.releaseWorkspaceGitDiffSession(data.Files.SessionID)
				}
				r.Error = "差异返回的提交与当前目标不匹配，请重新打开。"
				window.Invalidate()
				return
			}
			if file == nil {
				previous := r.DiffSessionID
				r.DiffSessionID = data.Files.SessionID
				if previous != r.DiffSessionID {
					s.releaseWorkspaceGitDiffSession(previous)
				}
				r.Files, r.BaseCommit, r.TargetCommit = data.Files.Files, data.Files.BaseCommit, data.Files.TargetCommit
				d.Commits = data.Commits
				if len(r.Files) > 0 {
					s.selectProductionDiffFile(d, r.Files[0])
				}
			} else {
				if data.Files.BaseCommit != r.BaseCommit {
					r.Error = "差异基线已变化，请重新打开。"
					window.Invalidate()
					return
				}
				r.Preview = data.Preview
			}
			window.Invalidate()
		})
	}()
}

func (s *app) renderProductionDiffDialog(p palette) {
	c := ui.Current()
	state := s.ensureProduction()
	changed := s.productionPresentationState().changed
	ui.DynamicOn(func() *productionDiffDialog {
		changed.Get()
		if d := state.diffDialog; s.productionDiffCurrent(d) {
			return d
		}
		return nil
	}, func(d *productionDiffDialog) {
		if d == nil {
			return
		}
		const margin, padding = 12, 8
		r := &d.Review
		open := ui.NewSignal(true)
		closeDialog := s.productionAction(s.closeProductionDiff)
		ui.Watch(open.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				closeDialog()
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
			panel.Key("production-diff-dialog").Label("Git 差异").Style(
				style.Width(func() style.Length { return style.Px(max(1, c.Size().Get().Width-2*margin)) }),
				style.Height(func() style.Length { return style.Px(max(1, c.Size().Get().Height-2*margin)) }),
				style.MinWidth(0), style.MinHeight(0), style.Padding(padding), style.Gap(8), style.Background(p.surface),
				style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).
				Children(func() {
					ui.Dynamic(func() {
						changed.Get()
						refs := "源：" + d.SourceRef + "　→　目标：" + d.TargetRef
						refsTooltip := "源：" + d.SourceRef + "  " + d.SourceSHA + "\n目标：" + d.TargetRef + "  " + d.TargetSHA
						if d.Incoming {
							refsTooltip += "\n文件差异按合并基点计算待合入变更。"
						}
						ui.Row().Style(style.Width(style.Fill), style.Height(44), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
							workspaceReviewHeading(p, d.Title, refs, refsTooltip)
							workspaceReviewModeButton("production-diff-files", "文件差异", d.Tab != "commits", p, s.productionAction(func() { d.Tab = "files" }))
							workspaceReviewModeButton("production-diff-commits", "提交记录", d.Tab == "commits", p, s.productionAction(func() { d.Tab = "commits" }))
							if d.Tab != "commits" && len(r.Files) > 0 {
								s.overflowMenu(p, "production-diff-more", "更多审阅操作", false, func(menu *overflowMenuBuilder) {
									workspaceReviewFileViewMenuItem(menu, r)
								})
							}
							productionButton("production-diff-close", "关闭", p, false, false).OnClick(s.productionAction(func() {
								s.closeProductionDiff()
							}))
						})

						if r.Error != "" {
							ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg), style.Align(style.Center)).Children(func() {
								label(r.Error, 12, p.danger).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
								productionButton("production-diff-retry", "重试", p, false, r.FilesLoading || r.PreviewLoading).OnClick(s.productionAction(func() {
									if r.SelectedPath == "" {
										s.requestProductionDiff(d, nil)
									} else {
										f := workspace.CompareChange{Path: r.SelectedPath, OldPath: r.SelectedOldPath, Kind: string(r.SelectedKind)}
										s.requestProductionDiff(d, &f)
									}
								}))
							})
						}
						if d.Tab == "commits" {
							ui.Divider()
							if d.Incoming {
								label("< 目标独有 · > 来源独有", 11, p.muted).Style(style.Wrap(true))
							}
							ui.ScrollView().Key("production-diff-log").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
								label(firstNonEmpty(d.Commits, "没有独有提交。"), 12, p.text).Style(style.Wrap(true)).Selectable()
							})
							return
						}
						if !r.FilesLoading && r.Error == "" && r.TargetCommit != "" && len(r.Files) == 0 {
							ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { label("无差异", 12, p.muted) })
							return
						}
						s.renderWorkspaceReviewFiles(p, r, "production-diff", c.Size().Get().Width-2*(margin+padding))
					})
				})
		})
	})
}
