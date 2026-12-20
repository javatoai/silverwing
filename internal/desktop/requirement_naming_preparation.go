package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

type requirementNamingPreparationScope struct {
	identity         requirementListIdentity
	profile          requirementIdentityContext
	model, codex     string
	enabled, prewarm bool
}

type requirementNamingPreparationState struct {
	queue       *requirementNamingPreparationQueue
	scope       requirementNamingPreparationScope
	sprintKey   string
	initialized bool
}

func (s *app) requirementNamingPrewarmEnabled() bool {
	return s.configBool("aiRequirementNamingEnabled", true) && s.configBool("aiRequirementNamingPrewarmEnabled", true)
}

func (s *app) currentRequirementNamingPreparationScope() requirementNamingPreparationScope {
	return requirementNamingPreparationScope{identity: s.currentRequirementListIdentity(), profile: s.currentRequirementIdentityContext(),
		model: s.configString("aiRequirementNamingModel"), codex: s.configString("codexExecutablePath"),
		enabled: s.configBool("aiRequirementNamingEnabled", true), prewarm: s.configBool("aiRequirementNamingPrewarmEnabled", true)}
}

func (s *app) ensureRequirementNamingPreparation() *requirementNamingPreparationState {
	if s.requirementUnit.state.requirementNaming == nil {
		state := &requirementNamingPreparationState{}
		win := s.win
		state.queue = newRequirementNamingPreparationQueue(func() {
			if win != nil && !win.IsDestroyed() {
				win.Update(func() {
					if s.requirementUnit.state.requirementNaming == state && !win.IsDestroyed() {
						s.refreshRequirementDesktop()
					}
				})
			}
		})
		s.requirementUnit.state.requirementNaming = state
	}
	return s.requirementUnit.state.requirementNaming
}

func (s *app) startRequirementNamingPreparation(items []application.Requirement) {
	state := s.ensureRequirementNamingPreparation()
	state.scope, state.initialized = s.currentRequirementNamingPreparationScope(), true
	state.sprintKey = s.requirementUnit.state.requirementsSelectedSprintKey
	backend := s.backend
	expected := ""
	if identity := s.requirementUnit.state.requirementIdentityJobs; identity != nil && identity.confirmed && identity.state == application.RequirementIdentityAuthenticated {
		expected = identity.identity
	}
	state.queue.start(items, state.scope.enabled && state.scope.prewarm, func(ctx context.Context, item application.Requirement, force bool) (domain.RequirementAiNamingSuggestion, error) {
		return executeRequirementNamingPreparation(ctx, backend, item, expected, force)
	})
}

func (s *app) retryRequirementNamingPreparation(view *requirementNamingStatusView, item application.Requirement) {
	state := &s.requirementUnit.state
	if view == nil || state.requirementNamingStatus != view || !view.open || s.page != "requirements" ||
		view.sprintKey == "" || view.sprintKey != state.requirementsSelectedSprintKey || s.backend == nil ||
		!s.requirementNamingPrewarmEnabled() || view.scope != s.currentRequirementNamingPreparationScope() {
		return
	}
	index, found := s.selectedRequirementByKey(requirementKey(item))
	if !found {
		return
	}
	current := state.requirements[index]
	if domain.ParseFeishuWorkItemLink(current.URL) == nil {
		return
	}

	preparation := state.requirementNaming
	if preparation == nil || !preparation.initialized || preparation.sprintKey != view.sprintKey || preparation.scope != view.scope {
		s.startRequirementNamingPreparation(nil)
		preparation = state.requirementNaming
	}
	if preparation.scope == view.scope {
		preparation.queue.retry(current)
	}
}

func (s *app) observeRequirementNamingPreparation() {
	state := s.requirementUnit.state.requirementNaming
	if state == nil || !state.initialized {
		return
	}
	next := s.currentRequirementNamingPreparationScope()
	if state.scope == next {
		return
	}
	identitySame := state.scope.identity == next.identity && state.scope.profile == next.profile
	s.requirementUnit.cancelRequirementNamingPreparation()
	if backend, ok := s.backend.(interface{ CancelRequirementNaming() }); ok {
		backend.CancelRequirementNaming()
	}
	state.scope, state.initialized = next, true
	if identitySame && s.requirementUnit.state.requirementsLoaded && !s.requirementUnit.state.requirementsLoading {
		s.startRequirementNamingPreparation(s.requirementUnit.state.requirements)
	}
}

func executeRequirementNamingPreparation(ctx context.Context, backend application.Backend, item application.Requirement, expected string, force bool) (domain.RequirementAiNamingSuggestion, error) {
	if backend == nil {
		return domain.RequirementAiNamingSuggestion{}, errors.New("需求命名后端不可用")
	}
	provider, hasIdentity := backend.(application.RequirementIdentityBackend)
	_, cacheAware := backend.(application.RequirementNamingCacheBackend)
	if hasIdentity && (!cacheAware || expected == "") {
		account, err := provider.RequirementIdentity(ctx)
		if err != nil {
			return domain.RequirementAiNamingSuggestion{}, err
		}
		if account.State != application.RequirementIdentityAuthenticated || account.Identity == "" {
			return domain.RequirementAiNamingSuggestion{}, errors.New("无法确认当前 Meegle 登录身份，请登录后继续命名预热")
		}
		if expected != "" && expected != account.Identity {
			return domain.RequirementAiNamingSuggestion{}, &application.RequirementIdentityChangedError{Snapshot: account}
		}
		expected = account.Identity
	}
	payload := map[string]any{"url": item.URL, "projectKey": item.ProjectKey,
		"projectName": item.Project, "type": item.Type, "id": item.ID, "title": item.Title, "background": true}
	if force {
		payload["force"] = true
	}
	if expected != "" {
		payload["expectedIdentity"] = expected
	}
	result, err := backend.Dispatch(ctx, application.Action{Kind: "requirements.ai-name", Payload: payload})
	if err != nil {
		return domain.RequirementAiNamingSuggestion{}, err
	}
	encoded, err := json.Marshal(result.Data)
	if err != nil {
		return domain.RequirementAiNamingSuggestion{}, err
	}
	var suggestion domain.RequirementAiNamingSuggestion
	if err = json.Unmarshal(encoded, &suggestion); err != nil {
		return domain.RequirementAiNamingSuggestion{}, fmt.Errorf("需求命名结果无效：%w", err)
	}
	suggestion, err = domain.ValidateRequirementAiNamingSuggestion(suggestion)
	if err != nil {
		return domain.RequirementAiNamingSuggestion{}, err
	}
	if hasIdentity && !cacheAware {
		account, err := provider.RequirementIdentity(ctx)
		if err != nil {
			return domain.RequirementAiNamingSuggestion{}, err
		}
		if account.State != application.RequirementIdentityAuthenticated || account.Identity != expected {
			return domain.RequirementAiNamingSuggestion{}, &application.RequirementIdentityChangedError{Snapshot: account}
		}
	}
	if err = ctx.Err(); err != nil {
		return domain.RequirementAiNamingSuggestion{}, err
	}
	return suggestion, nil
}

func (s *app) prioritizeRequirementNamingPreparation(item application.Requirement) {
	if state := s.requirementUnit.state.requirementNaming; state != nil {
		state.queue.prioritize(item)
	}
}

func (s *requirementController) cancelRequirementNamingPreparation() {
	s.state.requirementNamingStatus = nil
	if state := s.state.requirementNaming; state != nil {
		state.sprintKey = ""
		state.queue.cancel()
	}
}

func (s *app) closeRequirementNamingPreparation(ctx context.Context) error {
	var err error
	if backend, ok := s.backend.(interface{ CloseRequirementNaming(context.Context) error }); ok {
		err = backend.CloseRequirementNaming(ctx)
	}
	if state := s.requirementUnit.state.requirementNaming; state != nil {
		err = errors.Join(err, state.queue.close(ctx))
	}
	return err
}

func truncateDisplayRunes(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return string(runes)
}
