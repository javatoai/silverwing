package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestTaskCreationDialogFixedGeometry(t *testing.T) {
	for _, size := range [][2]int{{960, 760}, {1440, 900}} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d-dark-%t", size[0], size[1], dark), func(t *testing.T) {
				s, tester := taskCreationLeftFixture(t, size[0], dark)
				form := s.taskUnit.state.taskCreation
				for i := 0; i < 24; i++ {
					service := form.config.Services[0]
					service.ID, service.DisplayName = fmt.Sprintf("synthetic-%02d", i), fmt.Sprintf("合成服务 %02d", i)
					form.config.Services = append(form.config.Services, service)
				}

				tester.Resize(float32(size[0]), float32(size[1]))
				tester.Publish()
				tester.Frame()
				panel, panelFound := tester.Find("创建任务表单")
				footer, _ := tester.Find("检查并创建任务")
				header, _ := tester.Find(form.title)
				left, _ := tester.Find("任务基本信息")
				right, _ := tester.Find("任务服务与模块")
				serviceViewport, _ := tester.Find("任务服务列表")
				if !panelFound || serviceViewport.H <= 0 || serviceViewport.X < right.X || serviceViewport.X+serviceViewport.W > right.X+right.W || panel.H != min(float32(900), float32(size[1]-24)) || panel.X < 0 || panel.Y < 0 || panel.X+panel.W > float32(size[0]) || panel.Y+panel.H > float32(size[1]) || footer.Y+footer.H > panel.Y+panel.H || header.Y < panel.Y || footer.Y < left.Y+left.H || left.Y != right.Y || right.W < left.W*0.95 || right.W > left.W*1.05 {
					t.Fatalf("fixed-height panel/header/footer/1:1 and service scroll escaped viewport: panel=%+v header=%+v footer=%+v left=%+v right=%+v services=%+v", panel, header, footer, left, right, serviceViewport)
				}
				assertStable := func() {
					t.Helper()
					tester.Publish()
					tester.Frame()
					actual, _ := tester.Find("创建任务表单")
					actualFooter, foundFooter := tester.Find("检查并创建任务")
					if !foundFooter {
						actualFooter, _ = tester.Find("创建任务")
					}
					actualHeader, _ := tester.Find(form.title)
					actualLeft, _ := tester.Find("任务基本信息")
					actualRight, _ := tester.Find("任务服务与模块")
					if actual != panel || actualFooter.Y != footer.Y || actualFooter.H != footer.H || actualFooter.X+actualFooter.W != footer.X+footer.W || actualHeader != header || actualLeft != left || actualRight != right {
						t.Fatalf("content changed panel/footer geometry: panel=%+v footer=%+v header=%+v left=%+v right=%+v", actual, actualFooter, actualHeader, actualLeft, actualRight)
					}
				}
				for _, query := range []string{"合成-不存在", "合成-一组甲", "合成-一组", ""} {
					form.serviceSearch = query
					assertStable()
				}
				s.toggleTaskCreationService("service")
				assertStable()
				s.toggleTaskCreationService("service")
				assertStable()
				form.aiError = strings.Repeat("合成长提示自然滚动。", 80)
				assertStable()
				beforeRight, _ := tester.Find("任务服务与模块")
				tester.Scroll(ui.Point{X: left.X + left.W/2, Y: left.Y + left.H/2}, 0, 10000)
				assertStable()
				afterRight, _ := tester.Find("任务服务与模块")
				if beforeRight != afterRight {
					t.Fatal("left scrolling moved the independent right pane")
				}
				beforeLeft, _ := tester.Find("任务基本信息")
				beforeListScroll := form.serviceListScroll.Y()
				tester.Scroll(ui.Point{X: serviceViewport.X + serviceViewport.W*.75, Y: serviceViewport.Y + serviceViewport.H*.65}, 0, 10000)
				assertStable()
				afterLeft, _ := tester.Find("任务基本信息")
				if beforeLeft != afterLeft || form.serviceListScroll.Y() <= beforeListScroll {
					t.Fatalf("right service scrolling should move only its list: leftBefore=%+v leftAfter=%+v scrollBefore=%v scrollAfter=%+v", beforeLeft, afterLeft, beforeListScroll, form.serviceListScroll.Y())
				}
				form.aiError = ""
				tester.Scroll(ui.Point{X: left.X + left.W/2, Y: left.Y + left.H/2}, 0, -10000)
				tester.Publish()
				tester.Frame()
				captureTaskCreationLeft(t, tester, fmt.Sprintf("fixed-dialog-%dx%d-dark-%t", size[0], size[1], dark))
			})
		}
	}
}

func TestTaskCreationProgressFollowsTaskFields(t *testing.T) {
	const preflightError = "创建前预检失败：分支已在其他工作树检出。"
	for _, size := range [][2]int{{960, 640}, {1440, 900}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			s, tester := taskCreationLeftFixture(t, size[0], false)
			form := s.taskUnit.state.taskCreation
			form.creationProgress = newTaskCreationProgressState(s, form, form.progressGeneration)
			form.creationProgress.mode = "preflight"
			form.creationProgress.finished = true
			form.inlineError, form.creationProgress.failure = preflightError, preflightError
			tester.Resize(float32(size[0]), float32(size[1]))
			tester.Publish()
			tester.Frame()
			fields, fieldsFound := tester.Find("任务基本信息")
			branch, branchFound := tester.Find("任务分支输入")
			progress, progressFound := tester.Find("任务创建进度")
			footer, footerFound := tester.Find("检查并创建任务")
			if !fieldsFound || !branchFound || !progressFound || !footerFound ||
				progress.Y < fields.Y+fields.H || progress.Y-branch.Y-branch.H > 60 ||
				progress.H <= 0 || progress.Y+progress.H > footer.Y {
				t.Fatalf("progress should follow the fields and stay above the footer: fields=%+v branch=%+v progress=%+v footer=%+v", fields, branch, progress, footer)
			}
			captureTaskCreationLeft(t, tester, fmt.Sprintf("progress-below-fields-%dx%d", size[0], size[1]))
		})
	}
}

func TestTaskCreationDialogDismissesDirectly(t *testing.T) {
	for _, way := range []string{"cancel", "close", "backdrop", "escape"} {
		t.Run(way, func(t *testing.T) {
			s, tester := taskCreationLeftFixture(t, 960, false)
			old := s.taskUnit.state.taskCreation
			readCtx, readCancel := context.WithCancel(context.Background())
			old.readRequest = &taskCreationReadRequest{kind: "task.materials-preview", cancel: readCancel}
			preCtx, preCancel := context.WithCancel(context.Background())
			request := &taskCreationPreflightRequest{form: old, token: old.token, ctx: preCtx, cancel: preCancel}
			old.preflight = request
			aiCtx, aiCancel := context.WithCancel(context.Background())
			old.aiNaming.request = &taskCreationAINamingRequest{ctx: aiCtx, cancel: aiCancel}
			candidateCtx, candidateCancel := context.WithCancel(context.Background())
			old.requirements.candidateRequest = &taskCreationRequirementRequest{ctx: candidateCtx, cancel: candidateCancel}
			old.previewScheduleTimer = time.AfterFunc(time.Hour, func() {})
			old.pendingPreflight = true
			switch way {
			case "cancel":
				if err := tester.Click("取消"); err != nil {
					t.Fatal(err)
				}
			case "close":
				s.requestTaskCreationDismiss()
				tester.Publish()
				tester.Frame()
			case "backdrop":
				tester.ClickAt(ui.Point{X: 2, Y: 2})
			case "escape":
				tester.Key(0, ui.KeyEscape)
			}
			if s.taskUnit.state.taskCreation != nil || s.dialogOpen || s.form.mode != "" || tester.HasText("放弃创建任务") || readCtx.Err() == nil || preCtx.Err() == nil || aiCtx.Err() == nil || candidateCtx.Err() == nil || old.previewScheduleTimer != nil {
				t.Fatal("closing must discard directly and retire only the old form's work")
			}
			s.dialogOpen, s.form.mode = true, "task-create"
			s.initTaskCreation("新建合成任务", "全新需求标题", "https://example.invalid/new-requirement")
			fresh := s.taskUnit.state.taskCreation
			s.lastMessage = "new-form-feedback"
			for _, kind := range []string{"task.create", "task.create-preview", "task.materials-preview", "requirements.ai-name"} {
				action := application.Action{Kind: kind, Payload: map[string]any{"taskCreateToken": old.token}}
				s.taskCreationActionResult(action, application.ActionResult{Message: "late-success"})
				s.taskCreationActionError(action, errors.New("late-error"))
			}
			s.finishTaskCreationPreflight(request, application.ActionResult{}, nil)
			tester.Publish()
			tester.Frame()
			if s.taskUnit.state.taskCreation != fresh || fresh.token == old.token || fresh.draft.TaskName != "全新需求标题" || s.lastMessage != "new-form-feedback" || !s.dialogOpen || tester.HasText("放弃创建任务") {
				t.Fatal("retired callbacks reopened or polluted the new form")
			}
		})
	}
}

func TestTaskCreationDialogClosePreservesOtherLifecycles(t *testing.T) {
	s, tester := taskCreationLeftFixture(t, 960, false)
	form := s.taskUnit.state.taskCreation
	form.preview = &taskCreationPreview{signature: s.taskCreationSignature()}
	form.phase = "creating"
	form.progressGeneration++
	form.creationProgress = newTaskCreationProgressState(s, form, form.progressGeneration)
	s.busy, s.operationKind = true, "task.create"
	operationCtx, operationCancel := context.WithCancel(context.Background())
	defer operationCancel()
	s.cancelOperation = operationCancel
	tester.Publish()
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Publish()
	tester.Frame()
	if s.taskUnit.state.taskCreation != form || !s.dialogOpen || !s.busy || s.operationKind != "task.create" || operationCtx.Err() != nil || !tester.HasText("中断创建") {
		t.Fatal("Escape must keep the busy creation form open and expose its explicit interrupt action")
	}
	if err := tester.Click("中断创建"); err != nil {
		t.Fatal(err)
	}
	tester.Publish()
	tester.Frame()
	if s.taskUnit.state.taskCreation != form || !s.dialogOpen || !s.busy || !s.operationCancelling || operationCtx.Err() == nil {
		t.Fatal("interrupt must cancel the operation while keeping the form open until its result arrives")
	}
	documentApp, draft := taskLocalNoteFixture(t)
	loadTaskLocalNote(documentApp, draft, "已保存", true)
	draft.view.Buffer.Set("未保存的本地说明")
	if documentApp.documentCloseReady() == nil {
		t.Fatal("fixture must begin with the existing document close gate")
	}
	documentApp.taskUnit.state.taskCreation = &taskCreationState{token: "temporary-form", phase: "editing"}
	documentApp.dialogOpen, documentApp.form.mode = true, "task-create"
	documentApp.requestTaskCreationDismiss()
	if documentApp.documentCloseReady() == nil || draft.text() != "未保存的本地说明" || !draft.dirty() {
		t.Fatal("form dismissal bypassed the unrelated unsaved-document close gate")
	}
}
