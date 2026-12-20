package desktop

import (
	"encoding/json"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/ui"
)

func TestTaskEmptyStateFollowsLoadedProfileTaskRoot(t *testing.T) {
	appState := newApp(nil, Options{Page: "tasks", CapturePath: "fixture"})
	tester := ui.NewTester(func() { appState.emptyTask(setTheme(false)) }, 640, 520)
	const title = "还没有任务"
	const guidance = "请在需求列表中创建任务。"
	home := t.TempDir()
	config := domain.DefaultAppConfig()
	for _, root := range []*string{nil, &home, nil} {
		config.TaskRoot = root
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		appState.applySnapshot(application.Snapshot{Home: home, ProfileID: "fixture", ConfigJSON: string(data)})
		tester.Frame()
		if !tester.HasText(title) || tester.HasText(guidance) != (root != nil) {
			t.Fatalf("empty state did not follow the loaded task root %v: %v", root != nil, tester.Texts())
		}
	}
}
