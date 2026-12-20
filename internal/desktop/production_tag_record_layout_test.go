package desktop

import (
	"math"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

func TestProductionTagRecordUsesAvailableDesktopCardWidth(t *testing.T) {
	s, v, batch := productionFixture(t)
	batch.Target.ServiceName = "android-transit-service"
	pushed := time.Date(2026, time.December, 3, 11, 14, 0, 0, time.UTC)
	tag := production.Tag{
		Name:     "3.11.92",
		PushedAt: pushed.Format(time.RFC3339),
		Status:   domain.BuildStatus{Build: domain.StageSuccess},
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
		"Tag 服务与版本 " + tag.Name,
		"复制 Tag 记录 " + tag.Name,
	} {
		bounds := productionAlignmentRect(t, tester, name)
		if math.Abs(float64(bounds.Y+bounds.H/2-timeBounds.Y-timeBounds.H/2)) > 1 || bounds.X+bounds.W > records.X+records.W+1 {
			t.Errorf("%s is outside the first row: timestamp=%+v control=%+v records=%+v", name, timeBounds, bounds, records)
		}
	}
	captureProductionSummary(t, tester, "production-tag-record-desktop")
}
