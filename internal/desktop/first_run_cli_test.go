package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/platform"
)

func TestFirstRunCLIOptIn(t *testing.T) {
	s := newApp(nil, Options{Page: firstRunPage, CapturePath: "isolated-cli"})
	s.snapshot.Home, s.loading, s.win = t.TempDir(), false, &mygo.Window{}
	calls := watchCLIBundleTestDispatch(s)
	defer s.stopDesktopFeatures()
	s.checkFirstRunCLI()
	action := nextCLIBundleTestAction(t, calls)
	if action.Kind != "cli.bundle.status" || action.Payload["artifact"] != "cli" || action.Payload["confirmed"] != nil {
		t.Fatalf("opening the guide must be read-only: %+v", action)
	}
	view := ui.NewTester(func() { s.renderFirstRunPage(setTheme(false), s.desktopState()) }, 960, 760)
	refresh := func() { s.refreshDesktop(); view.Frame() }
	click := func(name string) {
		t.Helper()
		navigationClick(t, view, name)
		view.Frame()
	}
	state := s.settingsUnit.state.firstRunCLI
	if !view.HasText("检测中") || view.HasExactText("安装 sw") {
		t.Fatal("install control available before the check finished", view.Texts())
	}
	state.finishCheck(application.ActionResult{}, errors.New("无法读取安装目录"))
	refresh()
	if !view.HasText("无法读取安装目录") || view.HasExactText("安装 sw") {
		t.Fatal("check failure was treated as an absent CLI", view.Texts())
	}
	click("重新检测")
	if action := nextCLIBundleTestAction(t, calls); action.Kind != "cli.bundle.status" {
		t.Fatal(action)
	}
	state = s.settingsUnit.state.firstRunCLI
	const target = "C:/test/.local/bin/sw.exe"
	state.finishCheck(application.ActionResult{Data: platform.CLIBundleStatus{DefaultCLIPath: target, SkillPath: "SKILL.md"}}, nil)
	refresh()
	click("暂不安装")
	if !view.HasText("已跳过") || view.HasExactText("暂不安装") || len(calls) != 0 || s.page != firstRunPage {
		t.Fatal("skip must stay in the guide without installing", view.Texts())
	}
	click("安装 sw")
	action = nextCLIBundleTestAction(t, calls)
	if action.Kind != "cli.bundle.install" || action.Payload["artifact"] != "cli" || action.Payload["confirmed"] != true || action.Payload["expectedReplacement"] != nil {
		t.Fatalf("unexpected CLI installation: %+v", action)
	}
	if !view.HasText("安装中") || view.HasExactText("安装 sw") || s.firstRunCLIChoice() != nil {
		t.Fatal("install can be triggered twice", view.Texts())
	}
	s.finishFirstRunCLIInstall(state, application.ActionResult{}, errors.New("文件占用"))
	refresh()
	if !view.HasText("文件占用") || !view.HasExactText("暂不安装") {
		t.Fatal("installation failure left no alternative", view.Texts())
	}
	click("重试安装")
	if action := nextCLIBundleTestAction(t, calls); action.Kind != "cli.bundle.install" || action.Payload["artifact"] != "cli" {
		t.Fatal(action)
	}
	s.finishFirstRunCLIInstall(state, application.ActionResult{Data: platform.CLIBundleInstallResult{
		Path: target, PATHMessage: "请重新打开终端后运行 sw。",
	}}, nil)
	refresh()
	if !view.HasText(target) || !view.HasText("请重新打开终端") || !view.HasExactText("管理 CLI") || view.HasExactText("安装 sw") || s.firstRunCLIChoice() != nil {
		t.Fatal("missing installation result", view.Texts())
	}
}

func TestFirstRunCLIReplacementRequiresCurrentConfirmation(t *testing.T) {
	s := newApp(nil, Options{Page: firstRunPage, CapturePath: "isolated-cli"})
	s.snapshot.Home, s.loading, s.win = t.TempDir(), false, &mygo.Window{}
	calls := watchCLIBundleTestDispatch(s)
	defer s.stopDesktopFeatures()
	state := &firstRunCLIState{home: s.snapshot.Home, target: "C:/test/.local/bin/sw.exe", installing: true}
	s.settingsUnit.state.firstRunCLI = state
	view := ui.NewTester(func() { s.renderConfirmationDialog(setTheme(false)) }, 680, 440)
	show := func() {
		s.finishFirstRunCLIInstall(state, application.ActionResult{Data: platform.CLIBundleInstallResult{
			Path: state.target, Replacement: "one-file",
		}}, nil)
		s.publishConfirmationDialog()
		view.Frame()
		if s.confirmationDialog == nil || s.confirmationDialog.Detail != state.target || !view.Focused("取消") {
			t.Fatal("replacement must default to cancel and show only sw", view.Texts())
		}
	}
	show()
	if err := view.Click("取消"); err != nil || len(calls) != 0 {
		t.Fatal("cancel attempted a replacement", err)
	}
	show()
	if err := view.Click("继续"); err != nil {
		t.Fatal(err)
	}
	action := nextCLIBundleTestAction(t, calls)
	if action.Kind != "cli.bundle.install" || action.Payload["artifact"] != "cli" || action.Payload["expectedReplacement"] != "one-file" {
		t.Fatalf("replacement did not keep CLI scope: %+v", action)
	}
	s.settingsUnit.state.firstRunCLI = &firstRunCLIState{home: s.snapshot.Home, target: state.target}
	s.finishFirstRunCLIInstall(state, application.ActionResult{Data: platform.CLIBundleInstallResult{
		Path: state.target, Replacement: "stale",
	}}, nil)
	if s.confirmationDialog != nil || len(calls) != 0 {
		t.Fatal("an obsolete visit reopened the replacement prompt")
	}
}
