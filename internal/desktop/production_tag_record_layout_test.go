package desktop

import (
	"fmt"
	"math"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestProductionTagRecordUsesAvailableDesktopCardWidth(t *testing.T) {
	s, v, batch := productionFixture(t)
	batch.Target.ServiceName = "android-transit-service"
	batch.Target.GenbuService = "fixture-service"
	pushed := time.Date(2026, time.December, 3, 11, 14, 0, 0, time.UTC)
	tag := production.Tag{
		Name:     "3.11.92",
		PushedAt: pushed.Format(time.RFC3339),
		Status:   domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess},
	}
	batch.Tags = []production.Tag{tag}
	v.Preview.Target = batch.Target
	s.releaseUnit.state.production.batches[0] = batch

	tester := productionCardsTester(s, 1440, false)
	card := productionAlignmentRect(t, tester, "构建生产 Tag卡片")
	records := productionAlignmentRect(t, tester, "Tag 记录")
	if records.W < card.W-35 {
		t.Errorf("tag records did not use the available card width: records=%+v card=%+v", records, card)
	}
	dateText := pushed.Local().Format("2006-01-02 15:04")
	recordText := productionTagRecordText(batch, tag)
	for _, text := range []string{dateText, recordText} {
		if !productionExactText(tester, text) {
			t.Errorf("missing complete %q", text)
		}
	}
	timeBounds := productionAlignmentRect(t, tester, "Tag 推送时间 "+tag.Name)
	for _, name := range []string{
		"Tag 服务与版本 " + tag.Name, "Tag 构建状态 " + tag.Name,
		"Tag 生产状态 " + tag.Name, "复制 Tag 记录 " + tag.Name, "构建日志", productionTagRebuildLabel,
	} {
		bounds := productionAlignmentRect(t, tester, name)
		if math.Abs(float64(bounds.Y+bounds.H/2-timeBounds.Y-timeBounds.H/2)) > 1 || bounds.X+bounds.W > records.X+records.W+1 {
			t.Errorf("%s is outside the first row: timestamp=%+v control=%+v records=%+v", name, timeBounds, bounds, records)
		}
	}
	captureProductionSummary(t, tester, "production-tag-record-desktop")
}

func TestProductionTagRecordLayoutStaysStableDuringStatusReads(t *testing.T) {
	const wide = 750
	for _, width := range []int{155, 490, wide} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s, _, batch := productionFixture(t)
			batch.Target.ServiceName = "android-transit-service"
			batch.Target.GenbuService = "fixture-service"
			tag := production.Tag{Name: "3.11.92", PushedAt: "2026-12-03T11:14:00Z", Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}
			batch.Tags = []production.Tag{tag}
			runtime := productionTagRuntime{request: &productionWorker{}}
			changed := ui.NewSignal(uint64(0))
			tester := ui.NewTesterWith(func() {
				p := setTheme(false)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					ui.Dynamic(func() {
						changed.Get()
						s.renderProductionTagRecord(p, "production", batch, tag, func() *production.Batch { return &batch }, runtime.status(tag.Name))
					})
				})
			}, float32(width), float32(240), ui.TesterOptions{Now: time.Now()})

			names := []string{"Tag 推送时间 " + tag.Name, "Tag 服务与版本 " + tag.Name,
				"Tag 构建状态 " + tag.Name, "Tag 生产状态 " + tag.Name, "复制 Tag 记录 " + tag.Name, "构建日志", productionTagRebuildLabel}
			bounds := func(viewWidth int) ([]ui.Rect, bool) {
				t.Helper()
				rects := make([]ui.Rect, len(names))
				firstRow := true
				for i, name := range names {
					rects[i] = productionAlignmentRect(t, tester, name)
					if math.Abs(float64(rects[i].Y+rects[i].H/2-rects[0].Y-rects[0].H/2)) > 1 {
						firstRow = false
					}
					if rects[i].W <= 0 || rects[i].H <= 0 || rects[i].X+rects[i].W > float32(viewWidth)+1 {
						t.Errorf("%s is clipped: bounds=%+v width=%d", name, rects[i], viewWidth)
					}
				}
				return rects, firstRow
			}
			pending, firstRow := bounds(width)
			if firstRow != (width == wide) {
				t.Errorf("unexpected first row placement at width %d: bounds=%+v", width, pending)
			}
			if width == 155 && pending[1].H <= 28 {
				t.Errorf("the long service and Tag must wrap within their own box: %+v", pending[1])
			}
			captureProductionSummary(t, tester, fmt.Sprintf("production-tag-record-%d", width))
			runtime.request = nil
			runtime.result = &application.TaskServicePodsResult{Pods: []production.RuntimePod{{Version: tag.Name, Ready: true}}}
			tag.Status.Build = ""
			changed.Set(1)
			tester.Frame()
			loaded, _ := bounds(width)
			if !productionExactText(tester, "生产在线") || !productionExactText(tester, "构建状态待查询") {
				t.Fatal("updated status text was not rendered")
			}
			for i, name := range names {
				if pending[i] != loaded[i] {
					t.Errorf("%s moved after status refresh: pending=%+v loaded=%+v", name, pending[i], loaded[i])
				}
			}
			tester.Resize(float32(wide), float32(240))
			expanded, firstRow := bounds(wide)
			if !firstRow {
				t.Errorf("full Tag record did not return to one line after resize: %+v", expanded)
			}
			for i, name := range names {
				if i != 1 && expanded[i].W != loaded[i].W {
					t.Errorf("%s lost width when wrapped: narrow=%+v wide=%+v", name, loaded[i], expanded[i])
				}
			}
		})
	}
}
