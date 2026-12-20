package desktop

import (
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
)

type badgePair struct{ bg, fg s.Color }
type workItemPalette struct {
	submission, queued, testing, acceptance badgePair
}

var lightWorkItems = &workItemPalette{
	submission: badgePair{s.Hex("#F5D3B9"), s.Hex("#8B350B")},
	queued:     badgePair{s.Hex("#D4DFE8"), s.Hex("#445970")},
	testing:    badgePair{s.Hex("#CBDFF9"), s.Hex("#214F92")},
	acceptance: badgePair{s.Hex("#ECD9E5"), s.Hex("#87345F")},
}

var whiteWorkItems = &workItemPalette{
	submission: badgePair{s.Hex("#FFE1C7"), s.Hex("#9C3E0E")},
	queued:     badgePair{s.Hex("#E6EDF3"), s.Hex("#475A6E")},
	testing:    badgePair{s.Hex("#D7E9FF"), s.Hex("#1D55A6")},
	acceptance: badgePair{s.Hex("#FBE4F0"), s.Hex("#93386D")},
}

var darkWorkItems = &workItemPalette{
	submission: badgePair{s.Hex("#53321E"), s.Hex("#FFB777")},
	queued:     badgePair{s.Hex("#29394B"), s.Hex("#B8C9D9")},
	testing:    badgePair{s.Hex("#1E385E"), s.Hex("#93C5FD")},
	acceptance: badgePair{s.Hex("#4B2840"), s.Hex("#F9ABD3")},
}

func adaptiveBadge(light, dark badgePair) badgePair {
	return badgePair{s.LightDark(light.bg, dark.bg), s.LightDark(light.fg, dark.fg)}
}

var adaptiveWorkItems = &workItemPalette{
	submission: adaptiveBadge(lightWorkItems.submission, darkWorkItems.submission),
	queued:     adaptiveBadge(lightWorkItems.queued, darkWorkItems.queued),
	testing:    adaptiveBadge(lightWorkItems.testing, darkWorkItems.testing),
	acceptance: adaptiveBadge(lightWorkItems.acceptance, darkWorkItems.acceptance),
}

// Only requirement and task lists distinguish these stages. Operational
// badges keep the shared colors for reviews, builds and connections.
func workItemStatusColors(text string, p palette) (s.Color, s.Color) {
	category := statusColorCategory(text)
	var pair badgePair
	switch category {
	case "awaiting-submission":
		pair = p.workItems.submission
	case "awaiting-test":
		pair = p.workItems.queued
	case "testing":
		pair = p.workItems.testing
	case "awaiting-acceptance":
		pair = p.workItems.acceptance
	default:
		return categoryBadgeColors(category, p)
	}
	return pair.bg, pair.fg
}

// Keep business stages separate from read failures, and match unfinished
// stages before completion: "开发完成，待测试" is still waiting for testing.
func statusColorCategory(status string) string {
	text := strings.ToLower(strings.TrimSpace(status))
	has := func(values ...string) bool {
		for _, value := range values {
			if strings.Contains(text, value) {
				return true
			}
		}
		return false
	}
	switch {
	case has("取消", "暂停", "挂起", "拒绝", "不做", "终止", "cancelled", "canceled", "paused", "archived", "已归档"):
		return "neutral"
	case has("失败", "错误") || text == "failed" || text == "error":
		return "failed"
	case has("评审", "review"):
		return "review"
	case has("待提测"):
		return "awaiting-submission"
	case has("待测试"):
		return "awaiting-test"
	case has("测试中") || text == "testing":
		return "testing"
	case has("待验收"):
		return "awaiting-acceptance"
	case has("待确认", "提测", "验收中", "testing"):
		return "review"
	case has("技术设计", "设计中", "开发中", "研发中", "进行中", "实现中", "编码中", "in progress", "developing") || text == "开发" || text == "研发":
		return "development"
	case has("待排期", "排期中", "规划中", "待开始", "未开始", "待开发") || text == "todo" || text == "to do" || text == "pending":
		return "planning"
	case has("未完成", "未验收", "未发布", "未关闭", "未成功", "不成功", "not done", "not completed", "not resolved", "unresolved", "incomplete", "unfinished", "undone"):
		return "neutral"
	case has("已完成", "已验收", "已发布", "已关闭") || strings.HasSuffix(text, "完成") || strings.HasSuffix(text, "成功") || text == "干净" || text == "已就绪" || text == "就绪" || text == "success" || text == "ready":
		return "done"
	}
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) }) {
		switch word {
		case "done", "closed", "resolved", "completed":
			return "done"
		}
	}
	return "neutral"
}
