package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

func TestWorkspaceTemporaryIDEUsesOnlyThisLaunch(t *testing.T) {
	for _, mode := range []string{"disabled", "enabled", "changed"} {
		t.Run(mode, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			s.taskUnit.state.selected = 1
			s.tab = 0
			item := s.taskUnit.currentTask()
			w := item.workspaces[0]
			w.Record.DevelopmentTool = domain.DevelopmentToolIntelliJIdea
			item.workspaces[0] = w
			if mode != "disabled" {
				s.settingsUnit.state.configJSON = strings.Replace(s.settingsUnit.state.configJSON, "\"allowTemporaryDevelopmentToolSelection\":false", "\"allowTemporaryDevelopmentToolSelection\":true", 1)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := s.closeSystemOpenJobs(ctx); err != nil {
					t.Error(err)
				}
			})
			original := s.settingsUnit.state.configJSON
			view := ui.NewTester(func() {
				ui.Row().Children(func() { s.workspaceActions(setTheme(false), item, w, w.Name, "fixture", false) })
			}, 960, 460)
			if mode == "disabled" {
				if view.HasText("临时选择开发工具") {
					t.Fatal("picker visible despite disabled preference")
				}
				return
			}
			navigationClick(t, view, "临时选择开发工具")
			if mode == "changed" {
				s.taskUnit.state.selected = 0
			}
			if err := view.ChooseMenuItem(domain.DevelopmentToolVisualStudioCode.DisplayName()); err != nil {
				t.Fatal(err)
			}
			if mode == "changed" {
				if len(backend.calls) > 0 || s.lastError == "" {
					t.Fatal("reused stale workspace")
				}
				return
			}
			select {
			case action := <-backend.calls:
				if action.Kind != "system.ide" || action.Path != w.Path || action.Payload["tool"] != "VISUAL_STUDIO_CODE" || action.TaskID != item.id {
					t.Fatal(action)
				}
			case <-time.After(time.Second):
				t.Fatal("missing IDE launch")
			}
			if original != s.settingsUnit.state.configJSON || s.taskUnit.currentTask().workspaces[0].Record.DevelopmentTool != domain.DevelopmentToolIntelliJIdea {
				t.Fatal("one-shot selection changed defaults")
			}
		})
	}
}
