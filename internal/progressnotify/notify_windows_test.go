//go:build windows

package progressnotify

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"testing"
)

func TestToastContent(t *testing.T) {
	const name = "通知验证 & 归档"
	const title = "中文、<确认>、\"引号\"、'单引号' 和 $(示例) 🚀"
	tags := map[string]bool{}
	for _, test := range []struct{ kind, id, label string }{
		{"plan", "first", "新增待办"}, {"blocker", "first", "新增卡点"}, {"plan", "second", "新增待办"},
	} {
		raw, tag, err := toastContent(name, test.kind, title, test.id)
		if err != nil || len(tag) != 16 || tags[tag] {
			t.Fatal(tag, err)
		}
		tags[tag] = true
		var toast struct {
			Binding struct {
				Template string   `xml:"template,attr"`
				Text     []string `xml:"text"`
			} `xml:"visual>binding"`
		}
		if err := xml.Unmarshal([]byte(raw), &toast); err != nil {
			t.Fatal(err)
		}
		b := toast.Binding
		if b.Template != "ToastGeneric" || len(b.Text) != 2 || b.Text[0] != test.label+" · "+name || b.Text[1] != title {
			t.Fatal(raw)
		}
		if strings.Contains(powershellToastScript, title) {
			t.Fatal("user data in script")
		}
	}
	if _, _, err := toastContent(name, "done", title, "done"); err == nil {
		t.Fatal("completion should not notify")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Show(ctx, name, "plan", title, "id"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
