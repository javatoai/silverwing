package desktop

import (
	"context"

	"silverwing-go/internal/application"
	"silverwing-go/internal/platform"
)

// Keep the guide independent of the settings page's combined CLI + Skill installer.
type firstRunCLIState struct {
	home, path, target, external          string
	checking, installing, skipped         bool
	checkError, installError, pathMessage string
}

func (s *app) checkFirstRunCLI() {
	previous := s.settingsUnit.state.firstRunCLI
	if s.page != firstRunPage || (previous != nil && previous.installing) {
		return
	}
	lease := s.beginPlatformRequest(false)
	if lease == nil {
		return
	}
	state := &firstRunCLIState{home: s.snapshot.Home, checking: true}
	if previous != nil && previous.home == state.home {
		state.skipped = previous.skipped
	}
	s.settingsUnit.state.firstRunCLI = state
	backend := s.backend
	s.runPlatformRequest(lease, func(ctx context.Context) (application.ActionResult, error) {
		return backend.Dispatch(ctx, application.Action{Kind: "cli.bundle.status", Payload: map[string]any{"artifact": "cli"}})
	}, state.finishCheck)
}

// Each visit owns its read, so a late response cannot overwrite a newer visit.
func (state *firstRunCLIState) finishCheck(result application.ActionResult, err error) {
	state.checking = false
	if err != nil {
		state.checkError = err.Error()
		return
	}
	status, ok := result.Data.(platform.CLIBundleStatus)
	if !ok || status.DefaultCLIPath == "" {
		state.checkError = "未能确定 sw 的安装位置。"
		return
	}
	state.path, state.target, state.external = status.CLIPath, status.DefaultCLIPath, status.ExternalCLIPath
}

func (s *app) firstRunCLIChoice() *firstRunCLIState {
	state := s.settingsUnit.state.firstRunCLI
	if s.page != firstRunPage || state == nil || state.home != s.snapshot.Home || state.checking || state.installing ||
		state.checkError != "" || state.path != "" || state.target == "" {
		return nil
	}
	return state
}

func (s *app) skipFirstRunCLI() {
	if state := s.firstRunCLIChoice(); state != nil {
		state.skipped, state.installError = true, ""
		s.refreshDesktop()
	}
}

func (s *app) installFirstRunCLI(expected string) {
	state := s.firstRunCLIChoice()
	if state == nil {
		return
	}
	lease := s.beginPlatformRequest(true)
	if lease == nil {
		return
	}
	state.installing, state.skipped, state.installError = true, false, ""
	action := application.Action{Kind: "cli.bundle.install", Payload: map[string]any{"artifact": "cli", "confirmed": true}}
	if expected != "" {
		action.Payload["expectedReplacement"] = expected
	}
	backend := s.backend
	s.runPlatformRequest(lease, func(ctx context.Context) (application.ActionResult, error) {
		return backend.Dispatch(ctx, action)
	}, func(result application.ActionResult, err error) {
		s.finishFirstRunCLIInstall(state, result, err)
	})
}

func (s *app) finishFirstRunCLIInstall(state *firstRunCLIState, result application.ActionResult, err error) {
	state.installing = false
	if err != nil {
		state.installError = err.Error()
		return
	}
	installed, ok := result.Data.(platform.CLIBundleInstallResult)
	if !ok || installed.Path == "" {
		state.checkError = "无法确认安装结果，请重新检测。"
		return
	}
	if installed.Replacement != "" {
		if s.firstRunCLIChoice() != state {
			return
		}
		s.confirmNative("替换已有 sw 命令行", "安装位置已有不同的文件，是否用随附的 sw 替换？", installed.Path, func() {
			if s.firstRunCLIChoice() == state {
				s.installFirstRunCLI(installed.Replacement)
			}
		})
		return
	}
	state.path, state.pathMessage = installed.Path, installed.PATHMessage
	if installed.Status != nil {
		state.external = installed.Status.ExternalCLIPath
	}
}
