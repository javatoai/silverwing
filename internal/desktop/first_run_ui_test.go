package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func newFirstRunTester(p palette, dark bool, width, height float32, v firstRunView) *ui.Tester {
	return ui.NewTester(func() {
		ui.Current().SetTheme(newDesktopTheme(p, dark))
		renderFirstRun(p, v)
	}, width, height)
}

func TestFirstRunRendersEmptyAndPopulatedStatesWithoutAutoCallbacks(t *testing.T) {
	calls := 0
	bump := func() { calls++ }

	emptyTester := newFirstRunTester(colors(false), false, 960, 760, firstRunView{
		TaskRoot:         "",
		GitStatus:        "未检测到 Git，可手动指定路径",
		GitReady:         false,
		Repositories:     0,
		OpenTaskRoot:     bump,
		OpenGit:          bump,
		OpenRepositories: bump,
		InstallCLI:       bump,
		SkipCLI:          bump,
		Finish:           bump,
	})
	if calls != 0 {
		t.Fatalf("mounting renderFirstRun invoked callbacks %d times; want 0", calls)
	}
	captureDesktopTestFrame(t, emptyTester, "first-run-empty")
	for _, expected := range []string{
		"欢迎使用 Silverwing",
		"尚未选择任务根目录",
		"待选择",
		"选择任务根目录",
		"未检测到 Git，可手动指定路径",
		"可跳过",
		"尚未连接本地仓库",
		"是否安装 sw 命令行？",
		"暂不安装",
		"安装 sw",
		"跳过引导",
	} {
		if !emptyTester.HasText(expected) {
			t.Fatalf("empty state missing expected text %q; got %v", expected, emptyTester.Texts())
		}
	}
	if emptyTester.HasText("开始使用") {
		t.Fatal("an empty profile must only offer skip until the task root is set")
	}

	longPath := `D:\workspace\organization\department\projects\silverwing-enterprise-tasks\developer-worktrees-root`
	readyTester := newFirstRunTester(colors(false), false, 960, 760, firstRunView{
		TaskRoot:         longPath,
		GitStatus:        "git version 2.47.1.windows.1",
		GitReady:         true,
		Repositories:     4,
		CLI:              firstRunCLIState{path: "C:/Users/test/.local/bin/sw.exe"},
		ManageCLI:        bump,
		OpenTaskRoot:     bump,
		OpenGit:          bump,
		OpenRepositories: bump,
		Finish:           bump,
	})
	if calls != 0 {
		t.Fatalf("mounting ready renderFirstRun invoked callbacks %d times; want 0", calls)
	}
	if !readyTester.HasExactText(longPath) {
		t.Fatalf("long task root path was truncated or missing from rendered text: %v", readyTester.Texts())
	}
	captureDesktopTestFrame(t, readyTester, "first-run-long")
	for _, expected := range []string{
		"git version 2.47.1.windows.1",
		"已连接 4 个本地仓库",
		"已安装",
		"C:/Users/test/.local/bin/sw.exe",
		"管理 CLI",
		"更改任务根目录",
		"开始使用",
	} {
		if !readyTester.HasText(expected) {
			t.Fatalf("ready state missing expected text %q", expected)
		}
	}
	if readyTester.HasText("跳过引导") {
		t.Fatal("a configured profile must have a single finish action")
	}
}

func TestFirstRunClickCallbacksAreIndependent(t *testing.T) {
	var taskRootClicks, gitClicks, repoClicks, finishClicks int
	tester := newFirstRunTester(colors(false), false, 960, 760, firstRunView{
		TaskRoot:         `D:\dev\silverwing-tasks`,
		GitStatus:        "git version 2.46.0",
		GitReady:         true,
		Repositories:     2,
		OpenTaskRoot:     func() { taskRootClicks++ },
		OpenGit:          func() { gitClicks++ },
		OpenRepositories: func() { repoClicks++ },
		Finish:           func() { finishClicks++ },
	})

	if err := tester.Click("更改任务根目录"); err != nil {
		t.Fatalf("click task root action: %v", err)
	}
	if taskRootClicks != 1 || gitClicks != 0 || repoClicks != 0 || finishClicks != 0 {
		t.Fatalf("unexpected counts after task root click: root=%d git=%d repo=%d finish=%d", taskRootClicks, gitClicks, repoClicks, finishClicks)
	}

	if err := tester.Click("打开 Git 设置"); err != nil {
		t.Fatalf("click git action: %v", err)
	}
	if taskRootClicks != 1 || gitClicks != 1 || repoClicks != 0 || finishClicks != 0 {
		t.Fatalf("unexpected counts after git click: root=%d git=%d repo=%d finish=%d", taskRootClicks, gitClicks, repoClicks, finishClicks)
	}

	if err := tester.Click("前往服务页添加本地仓库"); err != nil {
		t.Fatalf("click repositories action: %v", err)
	}
	if taskRootClicks != 1 || gitClicks != 1 || repoClicks != 1 || finishClicks != 0 {
		t.Fatalf("unexpected counts after repositories click: root=%d git=%d repo=%d finish=%d", taskRootClicks, gitClicks, repoClicks, finishClicks)
	}

	if err := tester.Click("开始使用"); err != nil {
		t.Fatalf("click primary finish action: %v", err)
	}
	if finishClicks != 1 {
		t.Fatalf("primary finish click count = %d; want 1", finishClicks)
	}

	unconfigured := newFirstRunTester(colors(false), false, 960, 760, firstRunView{Finish: func() { finishClicks++ }})
	if err := unconfigured.Click("跳过引导"); err != nil {
		t.Fatalf("click skip action: %v", err)
	}
	if finishClicks != 2 || taskRootClicks != 1 || gitClicks != 1 || repoClicks != 1 {
		t.Fatalf("unexpected counts after skip click: root=%d git=%d repo=%d finish=%d", taskRootClicks, gitClicks, repoClicks, finishClicks)
	}
}

func TestFirstRunKeyboardFocusAndActivation(t *testing.T) {
	var triggered []string
	tester := newFirstRunTester(colors(false), false, 960, 760, firstRunView{
		TaskRoot:         "",
		GitStatus:        "未检测到 Git",
		GitReady:         false,
		Repositories:     0,
		OpenTaskRoot:     func() { triggered = append(triggered, "root") },
		OpenGit:          func() { triggered = append(triggered, "git") },
		OpenRepositories: func() { triggered = append(triggered, "repo") },
		SkipCLI:          func() { triggered = append(triggered, "skip-cli") },
		InstallCLI:       func() { triggered = append(triggered, "install-cli") },
		Finish:           func() { triggered = append(triggered, "finish") },
	})

	orderedLabels := []string{
		"选择任务根目录",
		"打开 Git 设置",
		"前往服务页添加本地仓库",
		"暂不安装",
		"安装 sw",
		"跳过引导",
	}
	for _, label := range orderedLabels {
		tester.Key(0, ui.KeyTab)
		if !tester.Focused(label) {
			t.Fatalf("Tab did not focus %q", label)
		}
	}
	if len(triggered) != 0 {
		t.Fatalf("Tab navigation triggered callbacks: %v", triggered)
	}

	tester.Key(0, ui.KeyEnter)
	if strings.Join(triggered, ",") != "finish" {
		t.Fatalf("Enter on 跳过引导 triggered %v; want [finish]", triggered)
	}

	tester.Key(ui.Shift, ui.KeyTab)
	if !tester.Focused("安装 sw") {
		t.Fatal("Shift+Tab did not move focus back to sw")
	}
	tester.Key(0, ui.KeySpace)
	tester.Key(ui.Shift, ui.KeyTab)
	tester.Key(0, ui.KeyEnter)
	if strings.Join(triggered, ",") != "finish,install-cli,skip-cli" {
		t.Fatalf("unexpected CLI actions: %v", triggered)
	}
	tester.Key(ui.Shift, ui.KeyTab)
	if !tester.Focused("前往服务页添加本地仓库") {
		t.Fatal("Shift+Tab did not move focus back to the repositories step")
	}
	tester.Key(0, ui.KeySpace)
	if strings.Join(triggered, ",") != "finish,install-cli,skip-cli,repo" {
		t.Fatalf("Space on the repositories step triggered %v", triggered)
	}
	ready := newFirstRunTester(colors(false), false, 960, 760, firstRunView{
		TaskRoot: "D:/tasks", Finish: func() { triggered = append(triggered, "start") },
	})
	for range orderedLabels {
		ready.Key(0, ui.KeyTab)
	}
	if !ready.Focused("开始使用") {
		t.Fatal("the final tab stop must now be 开始使用")
	}
	ready.Key(0, ui.KeyEnter)
	if strings.Join(triggered, ",") != "finish,install-cli,skip-cli,repo,start" {
		t.Fatalf("Enter on 开始使用 triggered %v", triggered)
	}
}

func TestFirstRunThemesAndResponsiveLayout(t *testing.T) {
	themes := []struct {
		name string
		p    palette
		dark bool
	}{
		{"light", colors(false), false},
		{"classic-white", classicWhitePalette, false},
		{"dark", colors(true), true},
	}

	for _, th := range themes {
		t.Run(th.name+"-960x760", func(t *testing.T) {
			tester := newFirstRunTester(th.p, th.dark, 960, 760, firstRunView{
				TaskRoot:     `D:\dev\silverwing-tasks`,
				GitStatus:    "git version 2.47.0",
				GitReady:     true,
				Repositories: 1,
			})
			captureDesktopTestFrame(t, tester, "first-run-"+th.name)
			for _, control := range []string{
				"更改任务根目录",
				"打开 Git 设置",
				"前往服务页添加本地仓库",
				"暂不安装",
				"安装 sw",
				"开始使用",
			} {
				bounds, ok := tester.Find(control)
				if !ok {
					t.Fatalf("control %q not found", control)
				}
				if bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.W > 960 || bounds.Y+bounds.H > 760 {
					t.Fatalf("control %q out of 960x760 first screen: %+v", control, bounds)
				}
			}
		})

		t.Run(th.name+"-1600x960-centered", func(t *testing.T) {
			tester := newFirstRunTester(th.p, th.dark, 1600, 960, firstRunView{
				TaskRoot:     `D:\dev\silverwing-tasks`,
				GitStatus:    "git version 2.47.0",
				GitReady:     true,
				Repositories: 3,
			})
			captureDesktopTestFrame(t, tester, "first-run-large-"+th.name)
			steps, ok := tester.Find("初始配置步骤")
			if !ok {
				t.Fatal("steps container not found")
			}
			if steps.W > 682 {
				t.Fatalf("large screen did not constrain content width: got %.1f, want <= 680", steps.W)
			}
			leftMargin := steps.X
			rightMargin := 1600 - (steps.X + steps.W)
			if diff := leftMargin - rightMargin; diff < -24 || diff > 24 {
				t.Fatalf("content not centered horizontally on wide screen: left=%.1f right=%.1f", leftMargin, rightMargin)
			}
		})
	}
}
