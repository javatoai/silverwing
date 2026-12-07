package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestMaterialsPreviewFallbackExplicitClickAndBusy(t *testing.T) {
	const fileName = "中文 名称.unknown"
	const openLabel = "使用系统应用打开"
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%v", width, dark), func(t *testing.T) {
				s, _, _ := materialsTextPreviewFixture(t, fileName, []byte{0, 1})
				s.snapshot.Home = t.TempDir()
				calls := make(chan application.Action, 2)
				release := make(chan struct{})
				s.backend = materialsLaneTestBackend{dispatch: func(ctx context.Context, action application.Action) (application.ActionResult, error) {
					calls <- action
					select {
					case <-release:
						return application.ActionResult{}, nil
					case <-ctx.Done():
						return application.ActionResult{}, ctx.Err()
					}
				}}
				t.Cleanup(func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					if err := s.closeSystemOpenJobs(ctx); err != nil {
						t.Error(err)
					}
				})
				tester := ui.NewTester(func() {
					s.renderMaterialsPreviewFallback(setTheme(dark), "此格式暂不支持预览")
				}, float32(width), 650)
				nameBounds, nameVisible := tester.Find(fileName)
				if s.systemOpenJobs != nil || !nameVisible {
					t.Fatal("render opened a file or omitted its name")
				}
				if err := tester.Click(openLabel); err != nil {
					t.Fatal(err)
				}
				select {
				case action := <-calls:
					if action.Kind != "document.open" || action.Path != s.materialsUnit.state.documentPath || action.TaskID != s.taskUnit.currentTask().id {
						t.Fatalf("explicit click dispatched the wrong action: %+v", action)
					}
				case <-time.After(time.Second):
					t.Fatal("explicit click did not dispatch system open")
				}
				busy, ok := tester.AccessByRole(ui.RoleButton, openLabel)
				if !ok || !busy.Disabled {
					t.Fatalf("system open button was not disabled while its job ran: %+v", busy)
				}
				tester.ClickAt(busy.Bounds.Center())
				if len(calls) != 0 {
					t.Fatal("busy control launched again")
				}
				jobs := s.systemOpenJobs
				jobs.mu.Lock()
				request := jobs.opening
				jobs.mu.Unlock()
				if request == nil {
					t.Fatal("system open job ended before the fixture released it")
				}
				close(release)
				select {
				case <-request.done:
				case <-time.After(time.Second):
					t.Fatal("system open job did not finish")
				}
				s.refreshDesktop()
				tester.Frame()
				if ready, ok := tester.AccessByRole(ui.RoleButton, openLabel); !ok || ready.Disabled {
					t.Fatalf("system open button did not re-enable: %+v", ready)
				}
				if now, ok := tester.Find(fileName); !ok || now != nameBounds {
					t.Fatalf("busy state moved the preview file name: %+v -> %+v", nameBounds, now)
				}
			})
		}
	}
}

func TestMaterialsExternalOpenCapturesIdentityAndRejectsDuplicate(t *testing.T) {
	s, _, _ := materialsTextPreviewFixture(t, "中文 资料.unknown", []byte{0, 1})
	s.snapshot.Home = t.TempDir()
	s.taskUnit.state.tasks[0].createdAt = "original"
	action := application.Action{Kind: "document.open", TaskID: s.taskUnit.state.tasks[0].id, Path: s.materialsUnit.state.documentPath}
	request, err := s.beginSystemOpenJob(action)
	if err != nil || request == nil {
		t.Fatalf("begin: %v", err)
	}
	defer s.completeSystemOpenJob(request)
	if request.action.Payload["draftTaskPath"] != s.taskUnit.state.tasks[0].path || request.action.Payload["materialsHome"] != s.snapshot.Home || request.action.Payload["desktopRenameTaskCreatedAt"] != "original" {
		t.Fatal("missing backend identity guards")
	}
	if duplicate, err := s.beginSystemOpenJob(action); err != nil || duplicate != nil {
		t.Fatal("duplicate launched")
	}
	if !s.systemOpenJobRelevant(request) {
		t.Fatal("current open rejected")
	}
	s.settingsUnit.state.configJSON = `{"changed":true}`
	if s.systemOpenJobRelevant(request) {
		t.Fatal("late result applied after configuration change")
	}
	s.settingsUnit.state.configJSON = ""
	s.taskUnit.state.tasks[0].materialsPath = filepath.Join(t.TempDir(), "changed")
	if s.systemOpenJobRelevant(request) {
		t.Fatal("late result applied to new materials directory")
	}
}

func TestFailedMediaUsesSharedMaterialsFallback(t *testing.T) {
	for _, kind := range []string{"image", "pdf"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _ := materialsTextPreviewFixture(t, "broken."+kind, []byte{0, 1})
			s.materialsUnit.state.nativeMedia = &nativeMediaState{kind: kind, path: s.materialsUnit.state.documentPath, previewError: "文件损坏"}
			tester := ui.NewTester(func() {
				s.renderNativeMedia(setTheme(false), ui.Rect{W: 960, H: 650})
			}, 960, 650)
			if !tester.HasText("使用系统应用打开") || !tester.HasText("无法预览此文件：文件损坏") {
				t.Fatal("media failure omitted shared fallback")
			}
			if s.systemOpenJobs != nil {
				t.Fatal("render started an external open")
			}
		})
	}
}
