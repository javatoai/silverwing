package desktop

import (
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

func (s *app) productionReviewCurrent(v *productionView, b production.Batch, review production.Merge) bool {
	if v == nil || s.page != "production" || s.releaseUnit.state.production == nil || s.productionView() != v || v.BatchID != b.ID {
		return false
	}
	current := s.productionBatch(v)
	if current == nil || current.Ended || current.Target != b.Target {
		return false
	}
	m := current.PendingMainReview()
	return m != nil && m.ID == review.ID && m.AfterSHA == review.AfterSHA && m.ReviewURL == review.ReviewURL
}

func (s *app) requestProductionReview(v *productionView, b production.Batch, m production.Merge) {
	if !s.productionReviewCurrent(v, b, m) || v.Busy {
		return
	}
	s.productionRequestFor(v, application.Action{Kind: "production.resume", Payload: map[string]any{
		"batchId": b.ID, "confirmed": true, "reviewMergeId": m.ID, "reviewUrl": m.ReviewURL,
	}}, "")
}

func (s *app) renderProductionReviewActions(p palette, v *productionView, b production.Batch, m production.Merge) {
	if m.ReviewURL == "" {
		if v.Preview != nil && b.CanReconfirmMainReview(*v.Preview) {
			productionButton("production-review-baseline", "重新确认生产基线", p, false, v.Busy).OnClick(s.productionAction(func() {
				if s.productionReviewCurrent(v, b, m) && !v.Busy {
					s.confirmProductionMain(v)
				}
			}))
		}
		productionButton("production-review-create", "创建 MR", p, true, v.Busy).OnClick(s.productionAction(func() {
			if s.productionReviewCurrent(v, b, m) && !v.Busy {
				s.confirmProductionResume(v, b)
			}
		}))
		return
	}
	c := ui.Current()
	link := m.ReviewURL
	canOpen := ui.SafeToOpen(link) && domain.IsHTTPURL(link)
	productionButton("production-review-open", "打开 MR", p, false, !canOpen).OnClick(func() {
		if !canOpen || !s.productionReviewCurrent(v, b, m) {
			return
		}
		c.OpenURLThen(link, func(err error) {
			if err != nil {
				s.lastError = "未能打开 MR，请复制链接后在浏览器查看。"
				s.refreshDesktop()
			}
		})
	})
	productionButton("production-review-copy", "复制 MR 链接", p, false, false).OnClick(func() {
		if s.productionReviewCurrent(v, b, m) {
			s.copyTextToClipboard(c, link, "MR 链接已复制")
		}
	})
	productionButton("production-review-check", "检查合并结果", p, true, v.Busy).OnClick(s.productionAction(func() {
		s.requestProductionReview(v, b, m)
	}))
}
