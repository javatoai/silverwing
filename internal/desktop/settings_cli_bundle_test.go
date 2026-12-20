package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/platform"
)

func newSettingsCLIBundleTestApp(t *testing.T) (*app, map[string]any) {
	t.Helper()
	s := newSettingsCLITabsTestApp(t)
	s.navigateSettingsPage("sw-install", "")
	s.settingsUnit.state.settingsLoaded = "sw-install"
	return s, map[string]any{"settingsCLIBundleHome": s.snapshot.Home}
}

func TestSettingsCLIBundleReflectsBothInstallations(t *testing.T) {
	s, payload := newSettingsCLIBundleTestApp(t)
	defaultPath := filepath.Join(s.snapshot.Home, ".local", "bin", "sw.exe")
	externalPath := filepath.Join(s.snapshot.Home, "external", "sw.exe")
	skillPath := filepath.Join(s.snapshot.Home, ".agents", "skills", "silverwing-tag", "SKILL.md")
	statusAction := application.Action{Kind: "cli.bundle.status", Payload: payload}
	view := ui.NewTester(func() { s.settingsScreen(setTheme(false)) }, 880, 540)
	status := platform.CLIBundleStatus{DefaultCLIPath: defaultPath, DefaultSkillPath: skillPath, ExternalCLIPath: externalPath}
	s.applyCLIBundleStatus(statusAction, application.ActionResult{Data: status})
	s.publishSettingsView()
	view.Frame()
	if !view.HasText(defaultPath) || !view.HasText(skillPath) || !view.HasText(externalPath) || !view.HasExactText("安装") ||
		view.HasExactText("重新安装") || view.HasText("已安装") || view.HasText("安装 Skill") {
		t.Fatal("PATH-only command was treated as an installed tool", view.Texts())
	}
	s.confirmCLIBundleUninstall()
	if s.confirmationDialog != nil || s.busy {
		t.Fatal("PATH-only command was offered for uninstall")
	}

	status.CLIPath = defaultPath
	status.BundleUninstallToken = "cli-only"
	status.UninstallTargets = []string{defaultPath}
	s.applyCLIBundleStatus(statusAction, application.ActionResult{Data: status})
	s.publishSettingsView()
	view.Frame()
	if !view.HasText("已安装") || !view.HasText("未安装") || !view.HasExactText("重新安装") || !view.HasExactText("卸载") ||
		view.HasExactText("安装") || view.HasText("安装 Skill") {
		t.Fatal("a partial installation did not use the shared actions", view.Texts())
	}

	status.SkillPath = skillPath
	status.BundleUninstallToken = "both"
	status.UninstallTargets = []string{defaultPath, skillPath}
	s.ensureSkillsBrowser().catalogStale = false
	s.applyCLIBundleInstall(application.Action{Kind: "cli.bundle.install", Payload: map[string]any{
		"artifact": "all", "settingsCLIBundleHome": s.snapshot.Home,
	}}, application.ActionResult{Data: platform.CLIBundleInstallResult{
		Path: defaultPath, PATHMessage: "加入用户 PATH 后请重新打开终端。", Status: &status,
	}})
	s.publishSettingsView()
	view.Frame()
	if !view.HasText("加入用户 PATH 后请重新打开终端。") ||
		!view.HasText("已安装") || view.HasText("未安装") || !s.ensureSkillsBrowser().catalogStale {
		t.Fatal("installation did not refresh both tool cards and the Skill catalog", view.Texts())
	}

	payload["artifact"] = "all"
	s.ensureSkillsBrowser().catalogStale = false
	s.applySettingsActionResult(application.Action{Kind: "cli.bundle.uninstall", Payload: payload}, application.ActionResult{
		Message: "已卸载 Silverwing 工具",
		Data: platform.CLIBundleUninstallResult{
			Status: platform.CLIBundleStatus{DefaultCLIPath: defaultPath, DefaultSkillPath: skillPath, ExternalCLIPath: externalPath},
		},
	})
	s.publishSettingsView()
	view.Frame()
	if !view.HasExactText("安装") || !view.HasText(defaultPath) || !view.HasText(externalPath) ||
		!view.HasText(skillPath) || view.HasText("已安装") || !view.HasText("已卸载 Silverwing 工具") ||
		!s.ensureSkillsBrowser().catalogStale {
		t.Fatal("uninstall did not refresh both tool cards and the Skill catalog", view.Texts())
	}
}

func watchCLIBundleTestDispatch(s *app) <-chan application.Action {
	calls := make(chan application.Action, 2)
	s.backend = &asyncLifecycleBackend{dispatch: func(_ context.Context, action application.Action) (application.ActionResult, error) {
		calls <- action
		return application.ActionResult{}, nil
	}}
	return calls
}

func nextCLIBundleTestAction(t *testing.T, calls <-chan application.Action) application.Action {
	t.Helper()
	select {
	case action := <-calls:
		return action
	case <-time.After(time.Second):
		t.Fatal("no action reached the application backend")
		return application.Action{}
	}
}

func TestSettingsCLIBundleInstallsBothWithoutSelectingDirectory(t *testing.T) {
	for _, existingSkill := range []bool{false, true} {
		t.Run(fmt.Sprintf("existingSkill=%t", existingSkill), func(t *testing.T) {
			s, payload := newSettingsCLIBundleTestApp(t)
			status := platform.CLIBundleStatus{
				DefaultCLIPath:   filepath.Join(s.snapshot.Home, ".local", "bin", "sw.exe"),
				DefaultSkillPath: filepath.Join(s.snapshot.Home, "SKILL.md"),
			}
			clickLabel := "安装 "
			if existingSkill {
				clickLabel = "重新安装 "
				status.SkillPath = status.DefaultSkillPath
				status.BundleUninstallToken = "skill-only"
				status.UninstallTargets = []string{status.SkillPath}
			}
			s.applyCLIBundleStatus(application.Action{Payload: payload}, application.ActionResult{Data: status})
			calls := watchCLIBundleTestDispatch(s)
			view := ui.NewTester(func() { s.settingsCLIBundle(setTheme(false)) }, 680, 440)
			if err := view.Click(clickLabel + cliBundleComponents); err != nil {
				t.Fatal(err)
			}
			action := nextCLIBundleTestAction(t, calls)
			if s.settingsUnit.state.settingsPickerBusy || action.Kind != "cli.bundle.install" || action.Path != "" ||
				action.Payload["artifact"] != "all" || action.Payload["confirmed"] != true || !s.cliBundleActionRelevant(action) {
				t.Fatalf("install did not target both backend defaults: %+v", action)
			}
		})
	}
}

func TestSettingsCLIBundleUninstallConfirmsBothTargetsAndDefaultsToCancel(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			s, payload := newSettingsCLIBundleTestApp(t)
			s.win = &mygo.Window{}
			defaultPath := filepath.Join(s.snapshot.Home, ".local", "bin", "sw.exe")
			skillPath := filepath.Join(s.snapshot.Home, ".agents", "skills", "silverwing-tag", "SKILL.md")
			status := platform.CLIBundleStatus{
				DefaultCLIPath: defaultPath, CLIPath: defaultPath, DefaultSkillPath: skillPath, SkillPath: skillPath,
				ExternalCLIPath:      filepath.Join(s.snapshot.Home, "external", "sw.exe"),
				BundleUninstallToken: "current-files", UninstallTargets: []string{defaultPath, skillPath},
			}
			action := application.Action{Kind: "cli.bundle.status", Payload: payload}
			s.applyCLIBundleStatus(action, application.ActionResult{Data: status})
			calls := watchCLIBundleTestDispatch(s)
			width := float32(960)
			if dark {
				width = 460
			}
			view := ui.NewTester(func() {
				p := setTheme(dark)
				ui.Column().Style(style.Width(style.Fill), style.Gap(14)).Children(func() {
					s.settingsCLIBundle(p)
				})
				s.renderConfirmationDialog(p)
			}, width, 540)
			view.Frame()
			uninstallLabel, installLabel := "卸载 "+cliBundleComponents, "重新安装 "+cliBundleComponents
			uninstallRect, hasUninstall := view.Find(uninstallLabel)
			installRect, hasInstall := view.Find(installLabel)
			skillPathRect, hasSkill := view.Find(skillPath)
			if !hasUninstall || !hasInstall || !hasSkill || uninstallRect.Y <= skillPathRect.Y ||
				installRect.Y != uninstallRect.Y || installRect.X <= uninstallRect.X || installRect.X+installRect.W > width {
				t.Fatal("shared actions did not follow both cards in the requested order", view.Texts())
			}
			captureDesktopTestFrame(t, view, fmt.Sprintf("sw-bundle-actions-dark-%t", dark))
			open := func() *confirmationDialogState {
				t.Helper()
				if err := view.Click(uninstallLabel); err != nil {
					t.Fatal(err)
				}
				s.publishConfirmationDialog()
				view.Frame()
				if s.confirmationDialog == nil || s.confirmationDialog.Detail != strings.Join(status.UninstallTargets, "\n") ||
					!view.HasText("卸载 Silverwing 工具") || !view.HasText(defaultPath) || !view.HasText(skillPath) || !view.Focused("取消") {
					t.Fatal("uninstall confirmation omitted a managed target or safe focus", view.Texts())
				}
				return s.confirmationDialog
			}
			open()
			captureDesktopTestFrame(t, view, fmt.Sprintf("sw-bundle-confirm-uninstall-dark-%t", dark))
			view.Key(0, ui.KeyEnter)
			if s.confirmationDialog != nil || s.busy {
				t.Fatal("Enter on Cancel dispatched an uninstall")
			}
			dialog := open()
			status.BundleUninstallToken = "changed-files"
			s.applyCLIBundleStatus(action, application.ActionResult{Data: status})
			s.finishConfirmationDialog(dialog, 0)
			if s.confirmationDialog != nil || s.busy {
				t.Fatal("stale confirmation dispatched an uninstall")
			}
			s.publishSettingsView()
			view.Frame()
			open()
			if err := view.Click("确认卸载"); err != nil {
				t.Fatal(err)
			}
			request := nextCLIBundleTestAction(t, calls)
			if request.Kind != "cli.bundle.uninstall" || request.Path != "" || request.Payload["expectedUninstall"] != status.BundleUninstallToken ||
				request.Payload["artifact"] != "all" || request.Payload["confirmed"] != true || !s.cliBundleActionRelevant(request) {
				t.Fatalf("unexpected combined uninstall request: %+v", request)
			}
		})
	}
}

func TestSettingsCLIBundleReinstallUsesOneReplacementConfirmation(t *testing.T) {
	s, payload := newSettingsCLIBundleTestApp(t)
	s.win = &mygo.Window{}
	payload["artifact"] = "all"
	status := platform.CLIBundleStatus{
		DefaultCLIPath:   filepath.Join(s.snapshot.Home, "sw.exe"),
		DefaultSkillPath: filepath.Join(s.snapshot.Home, "SKILL.md"),
	}
	calls := watchCLIBundleTestDispatch(s)
	view := ui.NewTester(func() { s.renderConfirmationDialog(setTheme(false)) }, 680, 440)
	s.applyCLIBundleInstall(application.Action{Kind: "cli.bundle.install", Payload: payload}, application.ActionResult{
		Data: platform.CLIBundleInstallResult{Replacement: "bundle-replacement", Status: &status},
	})
	s.publishConfirmationDialog()
	view.Frame()
	if s.confirmationDialog == nil || s.confirmationDialog.Detail != status.DefaultCLIPath+"\n"+status.DefaultSkillPath || !view.Focused("取消") {
		t.Fatal("replacement prompt did not cover both destinations", view.Texts())
	}
	if err := view.Click("继续"); err != nil {
		t.Fatal(err)
	}
	request := nextCLIBundleTestAction(t, calls)
	if request.Kind != "cli.bundle.install" || request.Payload["artifact"] != "all" ||
		request.Payload["expectedReplacement"] != "bundle-replacement" || request.Payload["confirmed"] != true {
		t.Fatalf("replacement did not resume the bundle operation: %+v", request)
	}
}

func TestSettingsCLIBundleRefreshesAfterRejectedOperation(t *testing.T) {
	for _, kind := range []string{"cli.bundle.install", "cli.bundle.uninstall"} {
		t.Run(kind, func(t *testing.T) {
			s, payload := newSettingsCLIBundleTestApp(t)
			payload["artifact"] = "all"
			s.ensureSkillsBrowser().catalogStale = false
			calls := watchCLIBundleTestDispatch(s)
			err := errors.New("操作目标已变化，请重新确认")
			if !s.applyCLIBundleFailure(application.Action{Kind: kind, Payload: payload}, err) ||
				s.settingsUnit.state.settingsOutput != err.Error() || !s.ensureSkillsBrowser().catalogStale {
				t.Fatal("operation failure was not retained for the user")
			}
			if action := nextCLIBundleTestAction(t, calls); action.Kind != "cli.bundle.status" || !s.cliBundleActionRelevant(action) {
				t.Fatalf("operation failure did not refresh the current cards: %+v", action)
			}
		})
	}
}
