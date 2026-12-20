package desktop

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/supervision"
)

func TestSettingsDeepSeekTabOnlyShowsStatus(t *testing.T) {
	for _, width := range []int{860, 1340} {
		s := newSettingsCLITabsTestApp(t)
		s.dark = width == 860
		s.supervisor = supervision.New(supervision.Options{Directory: filepath.Join(s.snapshot.Home, "codex")})
		t.Cleanup(s.supervisor.Close)
		matches := settingsSearch("DeepSeek 状态")
		if len(matches) == 0 || matches[0].page != "cli-deepseek" {
			t.Fatal("DeepSeek missing from settings search")
		}
		s.openSettingsSearchResult(matches[0])
		view := ui.NewTester(func() { s.settingsScreen(setTheme(s.dark)) }, float32(width), 640)
		if !view.HasExactText("DeepSeek 状态") || !view.HasExactText("未检测") || s.currentSettingsCLITool() != "deepseek" {
			t.Fatal("wrong page", view.Texts())
		}
		req, err := s.beginCLIJob(application.Action{Kind: "cli.status", Payload: map[string]any{"tool": "deepseek"}})
		if err != nil || req == nil {
			t.Fatal(err)
		}
		req.complete(nil)
		s.finishCLIJob(req, application.ActionResult{Data: map[string]any{
			"installed": true, "harnessReady": true, "command": `C:\Users\Example\AppData\Local\Programs\DeepSeek Harness\DeepSeek Harness.exe`,
			"model": "deepseek-flash", "version": "0.2.2.0",
		}}, application.Snapshot{}, nil)
		s.publishSettingsView()
		view.Frame()
		if !view.HasText("已检测到登录") || !view.HasText("deepseek-flash") || !view.HasText("0.2.2.0") || s.supervisor.Provider() != supervision.ProviderCodex {
			t.Fatal("account check or default provider", view.Texts())
		}
		checkStatusOnly := func() {
			t.Helper()
			if !view.HasExactText("重新检测") || !view.HasText("DeepSeek Harness.exe") {
				t.Fatal("missing account status controls", view.Texts())
			}
			for _, text := range []string{"独立监督", "监督设置", "设为审查模型", "当前审查模型", "当前使用 Codex CLI"} {
				if view.HasText(text) {
					t.Fatalf("unexpected reviewer control %q on account page", text)
				}
			}
		}
		checkStatusOnly()
		s.navigateSettingsPage("supervision", "")
		view.Frame()
		if err := view.Click("DeepSeek"); err != nil || s.supervisor.Provider() != supervision.ProviderDeepSeek || s.supervisor.Enabled() {
			t.Fatal("cannot independently select DeepSeek from supervision settings", err)
		}
		s.navigateSettingsPage("cli-deepseek", "")
		view.Frame()
		checkStatusOnly()
		captureDesktopTestFrame(t, view, fmt.Sprintf("supervision-deepseek-%d", width))
		if err := s.closeCLIJobs(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
