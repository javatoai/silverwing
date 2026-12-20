package taskprogress

import (
	"strings"
	"testing"
)

func TestSentencePreview(t *testing.T) {
	for _, test := range []struct{ text, query, want string }{
		{"  版本 3.11.94 核对 1.25 元差额。随后回归。", "", "版本 3.11.94 核对 1.25 元差额。"},
		{"\n等待样本\r\n第二行", "", "等待样本"},
		{"vivo 圈存原因待核实。已联系渠道。", "VIVO", "vivo 圈存原因待核实。"},
		{"是否可以复测？准备中。", "", "是否可以复测？"},
		{"Check api.example.com?q=1. Then verify.", "", "Check api.example.com?q=1."},
		{"done! Pending tests.", "", "done!"},
		{"\t\r\n ", "", ""},
	} {
		if got := SentencePreview(test.text, test.query, 64); got != test.want {
			t.Errorf("%q / %q: %q, want %q", test.text, test.query, got, test.want)
		}
	}
	text := "等待复测。" + strings.Repeat("详情", 70) + "需要 CPLC 测试样本"
	if got := SentencePreview(text, "cplc", 16); !strings.Contains(got, "CPLC") || !strings.HasPrefix(got, "…") || len([]rune(got)) > 18 {
		t.Fatalf("late match %q", got)
	}
	if got := SentencePreview("等待补充回归样本", "", 4); got != "等待补充…" {
		t.Fatal(got)
	}
}
