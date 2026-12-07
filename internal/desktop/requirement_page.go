package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type requirementSprint struct {
	ProjectKey  string `json:"projectKey"`
	ProjectName string `json:"projectName"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
}

func (s requirementSprint) key() string { return s.ProjectKey + ":" + s.ID }

type requirementMetadataState string

const (
	requirementMetadataNotLoaded requirementMetadataState = "not-loaded"
	requirementMetadataLoading   requirementMetadataState = "loading"
	requirementMetadataLoaded    requirementMetadataState = "loaded"
	requirementMetadataFailed    requirementMetadataState = "failed"
)

type requirementMetadata struct {
	ID           string                         `json:"id"`
	ProjectKey   string                         `json:"projectKey"`
	Type         string                         `json:"type"`
	Title        *string                        `json:"title"`
	Status       *string                        `json:"status"`
	Participants domain.RequirementParticipants `json:"participants"`
	Stale        bool                           `json:"stale"`
	RefreshError string                         `json:"refreshError,omitempty"`
	CacheError   string                         `json:"cacheError,omitempty"`
	WorkItem     *domain.ParticipatedWorkItem   `json:"workItem,omitempty"`
}

type taskRequirementMetadataState struct {
	URL      string
	Status   requirementMetadataState
	Metadata requirementMetadata
	Error    string
}

func (s *app) requestRequirements(sprintKey string, refresh bool) {
	if len(s.readConfigArray("meegleProjects")) == 0 {
		return
	}
	if refresh {
		// Retire the startup directory read before a manual refresh queues its
		// identity probe, so an older result cannot race that user action.
		state := s.ensureRequirementListJobs()
		s.retireRequirementSprintCatalogRequest(state)
		state.catalogAttempted = true
	}
	if sprintKey == "" {
		sprintKey = s.requirementUnit.state.requirementsSelectedSprintKey
	}
	if s.hasRequirementSprintCatalog() {
		sprintKey = s.resolveRequirementSprintCatalogSelection(s.requirementSprintCatalog(), sprintKey)
	}
	// Re-entering the page must not replace a manual refresh's pending identity
	// intent or restart its already-running list query.
	if p := s.requirementUnit.state.requirementListProgress; s.requirementListProgressCurrent(p) && p.running && s.requirementUnit.state.requirementsLoading && p.sprintKey == sprintKey {
		return
	}
	if s.queueRequirementListIdentity(sprintKey, refresh) {
		s.activateRequirementSprint(sprintKey)
		return
	}
	s.activateRequirementSprint(sprintKey)
	s.startRequirementListWithKnownIdentity(sprintKey, refresh)
}

func (s *app) startRequirementListWithKnownIdentity(sprintKey string, refresh bool) {
	state := s.ensureRequirementListJobs()
	identity := s.currentRequirementListIdentity()
	if !state.hasIdentity {
		state.identity, state.hasIdentity = identity, true
	} else if state.identity != identity {
		s.resetRequirementListForIdentity(state, identity)
		sprintKey = ""
	}
	s.startRequirementListJob(sprintKey, refresh)
}

func (s *app) applyRequirementsResult(result application.ActionResult) {
	data, err := application.ResultData[application.RequirementList](result)
	if err != nil {
		s.requirementUnit.state.requirementsLoading = false
		s.requirementUnit.state.requirementsLoadError = "读取需求列表格式失败：" + err.Error()
		return
	}
	if data.SprintsFetchedAt != nil && *data.SprintsFetchedAt > 0 || data.FromCache != nil && *data.FromCache || s.hasRequirementSprintCatalog() {
		// Generic action results share the same complete-catalogue policy as
		// dedicated list jobs; legacy payloads keep their existing behavior.
		s.observeRequirementListIdentity()
		request := &requirementListJob{
			identity: s.currentRequirementListIdentity(), sprintKey: s.requirementUnit.state.requirementsSelectedSprintKey, sameSprint: true,
			items: append([]application.Requirement(nil), s.requirementUnit.state.requirements...), selectedKey: s.requirementUnit.state.selectedRequirementKey,
		}
		s.applyRequirementListResult(request, result)
		return
	}
	previousKey := s.requirementUnit.state.selectedRequirementKey
	s.requirementUnit.state.requirements = data.Items
	s.requirementUnit.state.requirementsFetchedAt = data.FetchedAt
	s.requirementUnit.state.requirementsLoaded = true
	s.requirementUnit.state.requirementsLoading = false
	s.requirementUnit.state.requirementsLoadError = ""
	s.requirementUnit.state.requirementsFailures = data.Failures
	s.requirementUnit.state.requirementsCompletedQueries = data.CompletedQueries
	s.requirementUnit.state.requirementsSprints = make([]requirementSprint, 0, len(data.Sprints))
	for _, sprint := range data.Sprints {
		s.requirementUnit.state.requirementsSprints = append(s.requirementUnit.state.requirementsSprints, requirementSprint(sprint))
	}
	s.requirementUnit.state.requirementsSelectedSprintKey = ""
	if data.SelectedSprintKey != nil {
		s.requirementUnit.state.requirementsSelectedSprintKey = *data.SelectedSprintKey
	}
	s.overlayRefreshedRequirements(s.requirementUnit.state.requirements, s.requirementUnit.state.requirementsSelectedSprintKey, s.requirementUnit.state.requirementsFetchedAt)
	if selected, ok := s.selectedRequirementByKey(s.requirementUnit.state.selectedRequirementKey); ok {
		s.requirementUnit.state.selectedRequirement = selected
	} else if len(s.requirementUnit.state.requirements) > 0 {
		s.requirementUnit.state.selectedRequirement = 0
		s.requirementUnit.state.selectedRequirementKey = requirementKey(s.requirementUnit.state.requirements[0])
	} else {
		s.requirementUnit.state.selectedRequirement = 0
		s.requirementUnit.state.selectedRequirementKey = ""
	}
	if previousKey != s.requirementUnit.state.selectedRequirementKey {
		if s.page == "requirements" {
			s.dismissMarkdownBitmapViewer()
		}
		s.lastResult = ""
	}
}

func requirementKey(item application.Requirement) string {
	if item.WorkItem.ProjectKey != "" || item.WorkItem.Type != "" || item.WorkItem.ID != "" {
		return item.WorkItem.Key()
	}
	return strings.Join([]string{item.ProjectKey, item.Type, item.ID, item.URL}, ":")
}

func (s *app) selectedRequirementByKey(key string) (int, bool) {
	if key == "" {
		return 0, false
	}
	for index, item := range s.requirementUnit.state.requirements {
		if requirementKey(item) == key {
			return index, true
		}
	}
	return 0, false
}

func (s *app) ensureTaskRequirementMetadata() {
	if s.loading || len(s.taskUnit.state.tasks) == 0 {
		return
	}
	key := taskMetadataDiscoveryKey{tasks: s.taskUnit.state.tasksRevision, metadata: s.taskUnit.state.metadataRevision, config: s.settingsUnit.state.configJSON}
	if s.taskUnit.state.metadataDiscoveryValid && s.taskUnit.state.metadataDiscovery == key {
		// A force-refresh can temporarily own a missing metadata read. Poll
		// only those deferred identities, rather than rescan the task catalog.
		for id, item := range s.taskUnit.state.metadataDiscoveryRetry {
			if !s.requirementRefreshing(item.requirementURL) {
				delete(s.taskUnit.state.metadataDiscoveryRetry, id)
				s.requestTaskRequirementMetadata(item, false)
			}
		}
		return
	}
	s.taskUnit.state.metadataDiscoveryRetry = make(map[string]task)
	defer func() {
		s.taskUnit.state.metadataDiscovery = taskMetadataDiscoveryKey{tasks: s.taskUnit.state.tasksRevision, metadata: s.taskUnit.state.metadataRevision, config: s.settingsUnit.state.configJSON}
		s.taskUnit.state.metadataDiscoveryValid = true
	}()
	known := make(map[string]string, len(s.taskUnit.state.tasks))
	for _, item := range s.taskUnit.state.tasks {
		if domain.ParseFeishuWorkItemLink(item.requirementURL) == nil {
			if cancel := s.requirementUnit.state.taskRequirementMetadataCancels[item.id]; cancel != nil {
				cancel()
				delete(s.requirementUnit.state.taskRequirementMetadataCancels, item.id)
				if s.requirementUnit.state.taskRequirementMetadataGeneration != nil {
					s.requirementUnit.state.taskRequirementMetadataGeneration[item.id]++
				}
			}
			s.deleteTaskRequirementMetadata(item.id)
			continue
		}
		known[item.id] = item.requirementURL
		state, exists := s.requirementUnit.state.taskRequirementMetadata[item.id]
		if !exists || state.URL != item.requirementURL {
			s.requestTaskRequirementMetadata(item, false)
			if s.requirementRefreshing(item.requirementURL) {
				s.taskUnit.state.metadataDiscoveryRetry[item.id] = item
			}
		}
	}
	for taskID, state := range s.requirementUnit.state.taskRequirementMetadata {
		if _, exists := known[taskID]; !exists {
			if cancel := s.requirementUnit.state.taskRequirementMetadataCancels[taskID]; cancel != nil {
				cancel()
				delete(s.requirementUnit.state.taskRequirementMetadataCancels, taskID)
			}
			s.deleteTaskRequirementMetadata(taskID)
			continue
		}
		if state.URL != known[taskID] {
			if cancel := s.requirementUnit.state.taskRequirementMetadataCancels[taskID]; cancel != nil {
				cancel()
				delete(s.requirementUnit.state.taskRequirementMetadataCancels, taskID)
			}
			s.deleteTaskRequirementMetadata(taskID)
		}
	}
}

func (s *app) requestTaskRequirementMetadata(item task, force bool) {
	url := item.requirementURL
	if s.requirementRefreshing(url) {
		return
	}
	if item.id == "" {
		return
	}
	if domain.ParseFeishuWorkItemLink(url) == nil {
		cancel := s.requirementUnit.state.taskRequirementMetadataCancels[item.id]
		if cancel != nil {
			cancel()
			delete(s.requirementUnit.state.taskRequirementMetadataCancels, item.id)
		}
		previous, exists := s.requirementUnit.state.taskRequirementMetadata[item.id]
		changed := !exists || previous.URL != url || previous.Status != requirementMetadataNotLoaded
		if s.requirementUnit.state.taskRequirementMetadataGeneration != nil && (cancel != nil || changed) {
			s.requirementUnit.state.taskRequirementMetadataGeneration[item.id]++
		}
		if s.requirementUnit.state.taskRequirementMetadata == nil {
			s.requirementUnit.state.taskRequirementMetadata = make(map[string]taskRequirementMetadataState)
		}
		s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: url, Status: requirementMetadataNotLoaded})
		if (cancel != nil || changed) && s.win != nil {
			s.refreshRequirementDesktop()
		}
		return
	}
	if s.backend == nil || s.win == nil {
		return
	}
	if s.requirementUnit.state.taskRequirementMetadata == nil {
		s.requirementUnit.state.taskRequirementMetadata = make(map[string]taskRequirementMetadataState)
	}
	if s.requirementUnit.state.taskRequirementMetadataCancels == nil {
		s.requirementUnit.state.taskRequirementMetadataCancels = make(map[string]context.CancelFunc)
	}
	if s.requirementUnit.state.taskRequirementMetadataGeneration == nil {
		s.requirementUnit.state.taskRequirementMetadataGeneration = make(map[string]uint64)
	}
	previous, exists := s.requirementUnit.state.taskRequirementMetadata[item.id]
	if !force && exists && previous.URL == url && (previous.Status == requirementMetadataLoading || previous.Status == requirementMetadataLoaded) {
		return
	}
	if cancel := s.requirementUnit.state.taskRequirementMetadataCancels[item.id]; cancel != nil {
		cancel()
	}
	generation := s.requirementUnit.state.taskRequirementMetadataGeneration[item.id] + 1
	s.requirementUnit.state.taskRequirementMetadataGeneration[item.id] = generation
	ctx, cancel := context.WithCancel(context.Background())
	s.requirementUnit.state.taskRequirementMetadataCancels[item.id] = cancel
	retained := requirementMetadataForRefresh(previous, exists && previous.URL == url)
	retained.URL, retained.Status, retained.Error = url, requirementMetadataLoading, ""
	s.setTaskRequirementMetadata(item.id, retained)
	s.refreshRequirementDesktop()
	payload := s.bindRequirementAccount(map[string]any{"force": force})
	win := s.win

	go func() {
		var result application.ActionResult
		err := s.acquireBackend(ctx)
		if err == nil {
			result, err = s.backend.Dispatch(ctx, application.Action{Kind: "requirements.metadata", TaskID: item.id, Path: url,
				Payload: payload})
			s.releaseBackend()
		}
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			if s.requirementUnit.state.taskRequirementMetadataGeneration[item.id] != generation {
				return
			}
			delete(s.requirementUnit.state.taskRequirementMetadataCancels, item.id)
			if !s.hasTaskRequirementURL(item.id, url) {
				s.deleteTaskRequirementMetadata(item.id)
				return
			}
			if ctx.Err() != nil {
				if requirementMetadataHasValues(retained.Metadata) {
					retained.URL, retained.Status = url, requirementMetadataLoaded
					s.setTaskRequirementMetadata(item.id, retained)
				} else {
					s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: url, Status: requirementMetadataNotLoaded})
				}
				return
			}
			if err != nil {
				if requirementMetadataHasValues(retained.Metadata) {
					retained.URL, retained.Status, retained.Error = url, requirementMetadataLoaded, err.Error()
					s.setTaskRequirementMetadata(item.id, retained)
				} else {
					s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: url, Status: requirementMetadataFailed, Error: err.Error()})
				}
				return
			}
			var metadata requirementMetadata
			encoded, marshalErr := json.Marshal(result.Data)
			if marshalErr == nil {
				marshalErr = json.Unmarshal(encoded, &metadata)
			}
			if marshalErr != nil {
				failure := "需求元数据格式无效：" + marshalErr.Error()
				if requirementMetadataHasValues(retained.Metadata) {
					retained.URL, retained.Status, retained.Error = url, requirementMetadataLoaded, failure
					s.setTaskRequirementMetadata(item.id, retained)
				} else {
					s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: url, Status: requirementMetadataFailed, Error: failure})
				}
				return
			}
			s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: url, Status: requirementMetadataLoaded, Metadata: metadata, Error: metadata.RefreshError})
		})
	}()
}

func requirementMetadataForRefresh(previous taskRequirementMetadataState, sameURL bool) taskRequirementMetadataState {
	if !sameURL {
		return taskRequirementMetadataState{}
	}
	return previous
}

func requirementMetadataHasValues(metadata requirementMetadata) bool {
	if metadata.Title != nil && strings.TrimSpace(*metadata.Title) != "" || metadata.Status != nil && strings.TrimSpace(*metadata.Status) != "" {
		return true
	}
	return len(metadata.Participants.QCOwners) > 0 || len(metadata.Participants.ProductManagers) > 0
}

func (s *app) hasTaskRequirementURL(taskID, url string) bool {
	for _, item := range s.taskUnit.state.tasks {
		if item.id == taskID {
			return strings.TrimSpace(item.requirementURL) == strings.TrimSpace(url)
		}
	}
	return false
}

func (s *app) cancelTaskRequirementMetadata(taskID string) {
	if cancel := s.requirementUnit.state.taskRequirementMetadataCancels[taskID]; cancel != nil {
		cancel()
		delete(s.requirementUnit.state.taskRequirementMetadataCancels, taskID)
	}
	s.requirementUnit.state.taskRequirementMetadataGeneration[taskID]++
	if state, ok := s.requirementUnit.state.taskRequirementMetadata[taskID]; ok {
		s.setTaskRequirementMetadata(taskID, taskRequirementMetadataState{URL: state.URL, Status: requirementMetadataNotLoaded})
	}
	if s.win != nil {
		s.refreshRequirementDesktop()
	}
}

func (s *requirementController) cancelTaskRequirementReads() {
	for taskID, cancel := range s.state.taskRequirementMetadataCancels {
		cancel()
		delete(s.state.taskRequirementMetadataCancels, taskID)
	}
}

func (s *app) taskRequirementMetadataFor(item task) taskRequirementMetadataState {
	state, ok := s.requirementUnit.state.taskRequirementMetadata[item.id]
	if !ok || state.URL != item.requirementURL {
		return taskRequirementMetadataState{URL: item.requirementURL, Status: requirementMetadataNotLoaded}
	}
	return state
}

func (s *app) renderTaskRequirementMetadata(p palette, item task) {
	c := ui.Current()
	if strings.TrimSpace(item.requirementURL) == "" {
		return
	}
	read := s.requirementMetadataPresentation(item)
	ui.Dynamic(func() { s.mountTaskRequirementMetadata(c, p, read()) })
}

func (s *app) mountTaskRequirementMetadata(c *ui.Context, p palette, state taskRequirementMetadataState) {
	hasMetadata := requirementMetadataHasValues(state.Metadata)
	title := ""
	copyTitle := ""
	color := p.muted
	if state.Metadata.Title != nil {
		copyTitle = *state.Metadata.Title
		title = strings.TrimSpace(copyTitle)
	}
	if title == "" && !hasMetadata {
		switch state.Status {
		case requirementMetadataLoading:
			title = "获取中"
		case requirementMetadataFailed:
			title, color = "未获取需求信息", p.amber
		}
	}
	if title != "" {
		tip := title
		canCopy := strings.TrimSpace(copyTitle) != ""
		if canCopy {
			tip = "点击复制需求名称\n" + tip
		}
		if state.Error != "" {
			tip += "\n刷新失败：" + state.Error
		}
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			button := ui.ButtonBase().Key("copy-task-requirement-title").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Justify(style.Start)).
				Label("复制需求名称").Tooltip(tip).FocusRing(true).Disabled(!canCopy)
			button.Children(func() { label(title, 14, color).Style(style.FontWeight(500), style.Grow(1), style.SingleLine(true)) })
			button.OnClick(func() {
				s.copyTextToClipboard(c, copyTitle, "已复制需求名称")
				s.refreshRequirementDesktop()
			})
		})
	}
}

func (s *app) renderTaskRequirementParticipants(p palette, item task) {
	if strings.TrimSpace(item.requirementURL) == "" {
		return
	}
	read := s.requirementMetadataPresentation(item)
	ui.Dynamic(func() { renderTaskRequirementMetadataParticipants(p, read().Metadata) })
}

func renderTaskRequirementMetadataParticipants(p palette, metadata requirementMetadata) {
	participants := metadata.Participants
	var developers []domain.RequirementPerson
	if metadata.WorkItem != nil {
		developers = metadata.WorkItem.Developers
		participants.QCOwners, participants.ProductManagers = metadata.WorkItem.QCOwners, metadata.WorkItem.ProductManagers
	}
	renderRequirementRoleBadges(p, developers, participants.QCOwners, participants.ProductManagers)
}

func requirementPeopleSummary(role string, people []domain.RequirementPerson) string {
	names := requirementPeopleNames(people)
	if len(names) == 0 {
		return ""
	}
	if len(names) > 2 {
		return fmt.Sprintf("%s %d 人", role, len(names))
	}
	return role + "：" + strings.Join(names, "、")
}

func (s *app) renderRequirementMetadataSummary(p palette, item application.Requirement) {
	renderRequirementRoleBadges(p, item.WorkItem.Developers, item.WorkItem.QCOwners, item.WorkItem.ProductManagers)
}

func (s *app) replicaRequirements(p palette) {
	c := ui.Current()
	view := s.requirementPagePresentation()
	ui.Watch(func() bool {
		list := view.list.Get()
		return !list.loadingApp && list.configured
	}, func(ready, _ bool) {
		if ready && s.page == "requirements" && !s.requirementUnit.state.requirementsRequested {
			c.Post(func() {
				if s.page == "requirements" && !s.requirementUnit.state.requirementsRequested {
					s.requestRequirements("", false)
					s.refreshRequirementDesktop()
				}
			})
		}
	})
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(8), style.Background(p.bg)).Children(func() {
		ui.DynamicOn(func() struct {
			loading, configured, narrow, detail bool
		} {
			list := view.list.Get()
			narrow := c.Size().Get().Width < 800
			return struct {
				loading, configured, narrow, detail bool
			}{list.loadingApp, list.configured, narrow, narrow && list.focusedDetail && view.selected.Get() != ""}
		}, func(state struct{ loading, configured, narrow, detail bool }) {
			switch {
			case state.loading:
				s.renderRequirementLoadingShell(p, view, state.narrow, state.detail)
			case !state.configured:
				s.renderRequirementSettingsLink(p)
			case state.detail:
				s.renderRequirementBackToList(p)
				s.renderSelectedRequirement(p, view)
			case state.narrow:
				s.requirementList(p, true)
			default:
				ui.Split(view.splitWidth, func() { s.requirementList(p, false) }, func() {
					s.renderSelectedRequirement(p, view)
				}).Key("requirements-list-detail-split").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
			}
		})
	})
}

func (s *app) renderRequirementSettingsLink(p palette) {
	ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16)).Children(func() {
		icon("requirements", 24, p.muted)
		label("尚未配置 Meegle 项目", 15, p.text).Style(style.FontWeight(600))
		label("先在 Meegle CLI 设置中选择要展示的项目。", 12, p.muted)
		actionButton("requirements-open-meegle-settings", "settings", "前往 Meegle CLI 设置", p, false).OnClick(s.openMeegleSettings)
	})
}

func (s *app) renderRequirementBackToList(p palette) {
	iconButton("requirements-back-to-list", "chevron-left", "返回需求列表", p).OnClick(func() {
		s.requirementUnit.state.requirementsFocusedDetail = false
		s.refreshRequirementDesktop()
	})
}

func (s *app) renderSelectedRequirement(p palette, view *requirementPagePresentation) {
	type selection struct {
		key              string
		readerGeneration uint64
	}
	ui.DynamicOn(func() selection {
		return selection{view.selected.Get(), view.list.Get().readerGeneration}
	}, func(current selection) {
		if current.key != "" {
			s.mountRequirementDetail(p, view.detail.Peek, view.detail.Get)
			return
		}
		ui.DynamicOn(func() bool { return view.list.Get().loading }, func(loading bool) {
			if loading {
				s.renderRequirementDetailSkeleton(p)
				return
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
				requirementText(func() string {
					list := view.list.Get()
					if !list.loaded {
						return "正在读取所选 Sprint…"
					}
					if list.sprintCount == 0 && len(list.failures) == 0 {
						return "没有进行中或未开始的可选 Sprint"
					}
					return "该 Sprint 中没有我参与的工作项"
				}, 13, p.muted)
			})
		})
	})
}

func (s *app) renderRequirementLoadingShell(p palette, view *requirementPagePresentation, narrow, detail bool) {
	list := func(cards int) {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Padding(10), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
			ui.Row().Style(style.Height(34), style.Gap(8)).Children(func() {
				ui.Box().Style(style.Grow(1), style.Height(34), style.Radius(9), style.Background(p.soft))
				ui.Box().Style(style.Width(34), style.Height(34), style.Radius(9), style.Background(p.soft))
			})
			s.renderRequirementListSkeleton(p, cards)
		})
	}
	switch {
	case narrow && detail:
		ui.Row().Style(style.Height(34)).Children(func() { s.renderRequirementBackToList(p) })
		s.renderRequirementDetailSkeleton(p)
	case narrow:
		list(6)
	default:
		ui.Split(view.splitWidth, func() { list(5) }, func() {
			s.renderRequirementDetailSkeleton(p)
		}).Key("requirements-loading-split").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	}
}

func (s *app) renderRequirementListSkeleton(p palette, count int) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(9)).Children(func() {
		for index := 0; index < count; index++ {
			lineWidth := float32(130 + index%3*34)
			ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(11)).Children(func() {
				ui.Box().Style(style.Width(lineWidth), style.Height(12), style.Radius(6), style.Background(p.soft))
				ui.Box().Style(style.Width(style.Fill), style.Height(9), style.Radius(5), style.Background(p.soft))
				ui.Box().Style(style.Width(108), style.Height(9), style.Radius(5), style.Background(p.soft))
			})
		}
	})
}

func (s *app) renderRequirementDetailSkeleton(p palette) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(18), style.Gap(14), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(260), style.Height(20), style.Radius(7), style.Background(p.soft))
			ui.Spacer()
			ui.Box().Style(style.Width(72), style.Height(24), style.Radius(12), style.Background(p.soft))
		})
		ui.Box().Style(style.Width(360), style.Height(10), style.Radius(5), style.Background(p.soft))
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.line))
		ui.Box().Style(style.Width(220), style.Height(12), style.Radius(6), style.Background(p.soft))
		ui.Box().Style(style.Width(style.Fill), style.Height(10), style.Radius(5), style.Background(p.soft))
		ui.Box().Style(style.Width(92), style.Height(10), style.Radius(5), style.Background(p.soft))
		ui.Box().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(130), style.Radius(10), style.Background(p.soft))
	})
}

func (s *app) openMeegleSettings() {
	s.page, s.settingsUnit.state.settingsTab, s.settingsUnit.state.settingsPage, s.settingsUnit.state.settingsLoaded = "settings", cliSettingsSection, "cli-meegle", ""
	s.refreshRequirementDesktop()
}

func (s *app) selectedRequirementSprint() requirementSprint {
	for _, sprint := range s.requirementSprintCatalog() {
		if sprint.key() == s.requirementUnit.state.requirementsSelectedSprintKey {
			return sprint
		}
	}
	return requirementSprint{}
}

func (s *app) requirementSprintLabel(sprint requirementSprint) string {
	if sprint.ID == "" {
		if s.requirementUnit.state.requirementsLoading {
			return "正在读取 Sprint…"
		}
		return "选择 Sprint"
	}
	return firstNonEmpty(sprint.Title, sprint.ID) + " · " + firstNonEmpty(sprint.Status, sprint.ProjectName)
}

func (s *app) requirementFailurePanel(p palette, failures []string, requestError bool) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(6), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.amber), style.Radius(10)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			icon("warning", 16, p.amber)
			label("部分需求查询未完成", 12, p.amber).Style(style.FontWeight(600), style.Grow(1))
			if s.requirementUnit.state.requirementsCompletedQueries > 0 {
				label(fmt.Sprintf("已完成 %d 项查询", s.requirementUnit.state.requirementsCompletedQueries), 11, p.muted)
			}
			if !s.requirementUnit.state.requirementsLoading {
				iconButton("requirements-retry-failures", "refresh", "重试需求查询", p).OnClick(func() {
					s.refreshRequirementListWithProgress(s.requirementUnit.state.requirementsSelectedSprintKey)
					s.refreshRequirementDesktop()
				})
			}
		})
		for _, failure := range failures {
			if strings.TrimSpace(failure) != "" {
				label(failure, 12, p.text).Style(style.Wrap(true))
			}
		}
		actionButton("requirements-open-meegle-settings", "settings", "Meegle 设置", p, false).OnClick(s.openMeegleSettings)
		if requestError && s.requirementUnit.state.requirementsLoadError == "" {
			label("查询失败；已有内容已保留。", 11, p.muted)
		}
	})
}

func (s *app) requirementList(p palette, focused bool) {
	view := s.requirementPagePresentation()
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Gap(8), style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
		s.renderRequirementListToolbar(p, view)
		ui.Dynamic(func() {
			list := view.list.Get()
			if list.loadError != "" {
				s.requirementFailurePanel(p, []string{list.loadError}, true)
			} else if len(list.failures) > 0 {
				s.requirementFailurePanel(p, list.failures, false)
			}
		})
		ui.Show(func() bool { return view.selected.Get() != "" }, func() {
			s.renderRequirementGroups(p, view, focused)
		}, func() {
			ui.Dynamic(func() {
				list := view.list.Get()
				if list.loading && (list.sprintKey != "" || list.sprintCount == 0) {
					s.renderRequirementListSkeleton(p, 5)
					return
				}
				message := "该 Sprint 中没有我参与的工作项"
				switch {
				case list.sprintKey == "" && list.sprintCount > 0:
					message = "请选择要查看的 Sprint"
				case list.sprintCount == 0 && list.loadError == "":
					message = "没有进行中或未开始的可选 Sprint"
				}
				ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
					label(message, 12, p.muted)
				})
			})
		})
	})
}

func (s *app) renderRequirementListToolbar(p palette, view *requirementPagePresentation) {
	ui.Row().Style(style.Height(36), style.Gap(6), style.Align(style.Center)).Children(func() {
		sprintLabel := func() string { return view.list.Get().sprintLabel }
		button := ui.ButtonBase().Key("requirements-sprint-picker").
			Style(style.Direction(style.Horizontal), style.Grow(1), style.MinWidth(0), style.Height(34), style.Padding(0, 9), style.Gap(6), style.Radius(9), style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface)).
			Label("选择 Sprint").Disabled(func() bool { return view.list.Get().optionCount == 0 })
		button.Children(func() {
			icon("calendar", 15, p.blue)
			requirementText(sprintLabel, 11, p.text).Style(style.Grow(1), style.SingleLine(true)).Tooltip(sprintLabel)
			icon("chevron-down", 13, p.muted)
		})
		button.Menu(func(menu *ui.Menu) {
			for _, option := range s.requirementSprintCatalog() {
				text := firstNonEmpty(option.Title, option.ID) + " · " + firstNonEmpty(option.ProjectName, option.ProjectKey) + " · " + option.Status
				menu.Item(text).Checked(option.key() == s.requirementUnit.state.requirementsSelectedSprintKey).OnClick(func() {
					s.requestRequirements(option.key(), false)
					s.refreshRequirementDesktop()
				})
			}
		})
		refreshLabel := func() string {
			list := view.list.Get()
			if list.refreshRunning {
				return "查看刷新进度"
			}
			if list.sprintKey == "" {
				return "刷新 Sprint 列表"
			}
			return "刷新当前 Sprint"
		}
		iconButton("refresh-requirements", "refresh", "刷新当前 Sprint", p).
			Style(style.NoShrink(true)).Label(refreshLabel).Tooltip(refreshLabel).
			Disabled(func() bool {
				list := view.list.Get()
				return list.loading && !list.refreshRunning
			}).OnClick(func() {
			s.refreshRequirementListWithProgress(s.requirementUnit.state.requirementsSelectedSprintKey)
			s.refreshRequirementDesktop()
		})
		ui.Show(func() bool { return view.list.Get().namingAvailable }, func() {
			iconButton("requirements-naming-status", "clock", "查看 AI 命名预热状态", p).
				Style(style.NoShrink(true), style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue))).
				OnClick(func() {
					s.openRequirementNamingStatus()
					s.refreshRequirementDesktop()
				})
		})
	})
}

func (s *app) renderRequirementGroups(p palette, view *requirementPagePresentation, focused bool) {
	const padding = 1
	scroll := ui.ScrollView().Key("requirement-list-scroll").TrackScroll(view.listScroll).
		Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(padding)).Label("Sprint 需求列表")
	size := scroll.Size()
	scroll.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.MinHeight(func() style.Length {
			groups := view.groups.Get()
			if len(groups) == 0 || groups[len(groups)-1].key != "end" {
				return style.Px(0)
			}
			return style.Px(max(0, size.Get().Height-2*padding))
		}), style.Gap(4)).Children(func() {
			ui.ForStore(view.groups, func(group requirementListGroup) string { return group.key }, func(group *ui.Store[requirementListGroup]) {
				key := group.Peek().key
				section := ui.Column().Key("requirement-section-"+key).Style(style.Width(style.Fill), style.Gap(4))
				if key == "end" {
					section.Style(style.Margin(style.AutoMargin, 0, 0, 0))
				}
				section.Children(func() {
					requirementGroupHeader(p, group)
					ui.ForStore(func() []application.Requirement { return group.Get().items }, requirementKey, func(row *ui.Store[application.Requirement]) {
						s.mountRequirementListItem(p, view, requirementKey(row.Peek()), row.Get, focused)
					})
				})
			})
		})
	})
}

func (s *app) requirementListItem(p palette, item application.Requirement, focused bool) {
	view := s.requirementPagePresentation()
	key := requirementKey(item)
	s.mountRequirementListItem(p, view, key, func() application.Requirement {
		selected := view.detail.Get()
		if requirementKey(selected) == key {
			return selected
		}
		return item
	}, focused)
}

func (s *app) mountRequirementListItem(p palette, view *requirementPagePresentation, key string, read func() application.Requirement, focused bool) {
	hover := ui.NewSignal(false)
	selected := func() bool { return view.selected.Get() == key }
	title := func() string { return requirementCardTitle(read().Title) }
	button := ui.ButtonBase().Key("requirement-"+key).Label(title).AccessSelected(selected).OnHover(hover.Set).
		Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Center), style.Padding(8, 9), style.Gap(6), style.Radius(9), style.BorderWidth(1),
			style.BorderColor(func() style.Color {
				if selected() {
					return p.blue
				}
				return p.line
			}),
			style.Background(func() style.Color {
				if selected() {
					return p.selected
				}
				if hover.Get() {
					return p.soft
				}
				return p.surface
			}))
	button.ContextMenu(func(menu *ui.Menu) {
		item := read()
		scope := s.currentRequirementListIdentity()
		name := "刷新"
		running := s.requirementRefreshing(item.URL)
		if running {
			name = "刷新中…"
		}
		menu.Item(name).Icon(menuIcon("refresh")).Disabled(running || s.backend == nil).OnClick(func() {
			if scope == s.currentRequirementListIdentity() {
				s.startRequirementRefresh(item.URL)
				s.refreshRequirementDesktop()
			}
		})
	})
	button.Children(func() {
		ui.DynamicOn(func() string {
			prefix, _ := splitRequirementCardTitle(read().Title)
			return requirementCardPriority(prefix)
		}, func(grade string) { requirementCardPriorityBadge(p, grade) })
		requirementText(title, 12, p.text).Style(style.FontWeight(500), style.Grow(1), style.MinWidth(24), style.SingleLine(true)).Tooltip(title)
		ui.DynamicOn(func() string {
			if days := read().WorkItem.MySprintEstimateDays; days != nil {
				return strings.TrimSpace(*days)
			}
			return ""
		}, func(estimate string) { requirementCardEstimate(p, &estimate) })
		ui.DynamicOn(func() string { return read().Status }, func(status string) { requirementCardStatus(p, status) })
	})
	button.OnClick(func() { s.selectRequirementListItem(key, focused) })
}

func (s *app) selectRequirementListItem(key string, focused bool) {
	index, ok := s.selectedRequirementByKey(key)
	if !ok {
		return
	}
	state := &s.requirementUnit.state
	if key != state.selectedRequirementKey {
		s.dismissMarkdownBitmapViewer()
	}
	state.selectedRequirement, state.selectedRequirementKey = index, key
	if jobs := s.ensureRequirementListJobs(); jobs.current != nil && jobs.current.sprintKey == state.requirementsSelectedSprintKey {
		jobs.current.selectedKey = key
	}
	item := state.requirements[index]
	s.prioritizeRequirementNamingPreparation(item)
	s.prioritizeRequirementDocumentPreparation(item)
	s.lastResult = ""
	if focused {
		state.requirementsFocusedDetail = true
	}
	s.refreshRequirementDesktop()
}

func requirementCardTitle(title string) string {
	_, display := splitRequirementCardTitle(title)
	return display
}

func splitRequirementCardTitle(title string) (prefix, display string) {
	trimmed := strings.TrimSpace(title)
	var opener, closer string
	switch {
	case strings.HasPrefix(trimmed, "【"):
		opener, closer = "【", "】"
	case strings.HasPrefix(trimmed, "["):
		opener, closer = "[", "]"
	default:
		return "", title
	}
	prefix, rest, found := strings.Cut(strings.TrimPrefix(trimmed, opener), closer)
	if !found {
		return "", title
	}
	return prefix, firstNonEmpty(strings.TrimSpace(rest), title)
}

func requirementCardPriority(prefix string) string {
	words := strings.FieldsFunc(prefix, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_'
	})
	for _, word := range words {
		switch grade := strings.ToUpper(word); grade {
		case "P1", "P2", "P3":
			return grade
		}
	}
	return ""
}

func requirementCardPriorityBadge(p palette, grade string) {
	var tip string
	bg, fg := p.soft, p.muted
	switch grade {
	case "P1":
		tip, bg, fg = "第一周必须上线", p.amberBg, p.amber
	case "P2":
		tip, bg, fg = "第二周必须上线", p.purpleBg, p.purple
	case "P3":
		tip = "本期可以不上线"
	default:
		return
	}
	ui.Box().Style(style.Height(20), style.NoShrink(true), style.Padding(0, 6), style.Align(style.Center), style.Justify(style.Center), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(p.line)).Label(grade + " " + tip).Tooltip(tip).Children(func() {
		label(grade, 11, fg).Style(style.FontWeight(600), style.NoWrap(true))
	})
}

func requirementCardEstimate(p palette, days *string) {
	if days == nil {
		return
	}
	estimate := strings.TrimSpace(*days)
	if estimate == "" {
		return
	}
	description := "估时 " + estimate + " 天"
	ui.Box().Style(style.Height(20), style.MinWidth(20), style.NoShrink(true), style.Padding(0, 4), style.Align(style.Center), style.Justify(style.Center), style.Radius(10), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line)).Label(description).Tooltip(description).Children(func() {
		label(estimate, 11, p.text).Style(style.NoWrap(true))
	})
}

func requirementCardStatus(p palette, text string) {
	text = firstNonEmpty(text, "未标记")
	bg, fg := statusBadgeColors(text, p)
	ui.Box().Style(style.Height(20), style.Shrink(1), style.MinWidth(0), style.MaxWidth(88), style.Padding(0, 7), style.Align(style.Center), style.Justify(style.Center), style.Radius(10), style.BorderWidth(1), style.BorderColor(p.line), style.Background(bg), style.Overflow(style.Clip)).Tooltip(text).Children(func() {
		label(text, 11, fg).Style(style.MinWidth(0), style.SingleLine(true))
	})
}

func (s *app) requirementDetail(p palette, item application.Requirement) {
	s.mountRequirementDetail(p, func() application.Requirement { return item }, func() application.Requirement { return item })
}

func (s *app) mountRequirementDetail(p palette, initial, read func() application.Requirement) {
	c := ui.Current()
	item := initial()
	reader := s.requirementReader("", item.URL)
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10), style.Padding(16), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Start)).Children(func() {
			requirementText(func() string { return read().Title }, 14, p.text).Style(style.FontWeight(400), style.Grow(1), style.Basis(170), style.MinWidth(0), style.Wrap(true))
			s.renderRequirementTaskActions(p, read)
			s.renderRequirementReaderActions(p, reader, func(menu *overflowMenuBuilder) {
				menu.Item("refresh", s.requirementRefreshLabel(item.URL)).Icon("refresh").Disabled(s.requirementRefreshing(item.URL)).OnChoose(func() {
					s.startRequirementRefresh(item.URL)
					s.refreshRequirementDesktop()
				})
			})
		})
		ui.Dynamic(func() { s.renderRequirementMetadataSummary(p, read()) })
		if item.URL != "" {
			ui.Row().Style(style.Gap(7)).Children(func() {
				s.renderRequirementURLLink(p, "", item.URL, 12)
				iconButton("copy-requirement-url", "copy", "复制需求链接", p).OnClick(func() {
					s.copyTextToClipboard(c, item.URL, "已复制需求链接")
					s.refreshRequirementDesktop()
				})
			})
		}
		s.renderRequirementContent(p, "", item.URL)
	})
}
