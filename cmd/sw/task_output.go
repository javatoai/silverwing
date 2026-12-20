package main

import (
	"fmt"
	"io"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"
)

func printTaskCommand(out io.Writer, cmd string, data any) {
	switch v := data.(type) {
	case application.TaskInfo:
		fmt.Fprintf(out, "%s · %d 个工作区\n%s\n", v.Task, v.Worktrees, v.Path)
		if v.Archived {
			fmt.Fprintln(out, "已归档")
		}
		if v.Branch != "" {
			fmt.Fprintln(out, v.Branch)
		}
		if v.Requirement != "" {
			fmt.Fprintln(out, v.Requirement)
		}
	case application.TaskCatalog:
		mode := "每次确认"
		if v.WorktreeAutoApprove {
			mode = "自动批准，同名分支需确认"
			if v.WorktreeAutoReuse {
				mode = "自动批准，自动复用同名分支"
			}
		}
		fmt.Fprintln(out, "Worktree 申请 · "+mode)
		if len(v.Services) == 0 {
			fmt.Fprintln(out, "未配置可用服务")
		}
		for _, s := range v.Services {
			if s.ReadOnlyPath != "" {
				fmt.Fprintf(out, "%s · 只读 %s\n", s.Name, s.ReadOnlyPath)
			}
			for _, m := range s.Modules {
				state := "可申请"
				if m.InTask {
					state = "已关联"
				}
				fmt.Fprintf(out, "%s:%s · %s · %s\n", s.ID, m.ID, moduleLabel(s.Name, m.Name), state)
			}
		}
	case application.WorktreeReport:
		fmt.Fprintln(out, v.Task)
		if len(v.Worktrees) == 0 && cmd != "worktree request" {
			switch {
			case v.Archived:
				fmt.Fprintln(out, "已归档，任务只读")
			case cmd == "worktree doctor" && len(v.Pending) > 0:
				fmt.Fprintln(out, "暂无可改工作区，等待在「任务分支」确认添加")
			case cmd == "worktree doctor":
				fmt.Fprintln(out, "暂无可改工作区，使用 sw task services 查看可申请的服务")
			default:
				fmt.Fprintln(out, "未关联工作区")
			}
		}
		for _, w := range v.Worktrees {
			if d := w.Diagnosis; d != nil {
				label := "不可改"
				if d.CanEdit {
					label = "可改"
				}
				fmt.Fprintf(out, "%s · ", label)
			}
			fmt.Fprintf(out, "%s · %s · %s\n", moduleLabel(w.Service, w.Module), w.Branch, w.Path)
			if d := w.Diagnosis; d != nil {
				if w.Status.Message != "" {
					fmt.Fprintln(out, " ", w.Status.Message)
				}
				if w.Status.Changed != nil {
					fmt.Fprintf(out, "  %d 个改动文件\n", *w.Status.Changed)
				}
				for _, file := range w.Changes {
					fmt.Fprintf(out, "  %s  %s\n", file.Status, file.Path)
				}
				if len(d.Conflicts) > 0 && w.Changes == nil {
					fmt.Fprintln(out, "  冲突文件", strings.Join(d.Conflicts, "、"))
				}
				if d.Advice != "" {
					fmt.Fprintln(out, " ", d.Advice)
				}
				continue
			}
			if h := w.Status; h != nil {
				if h.Changed == nil {
					fmt.Fprintf(out, "  %s · %s\n", h.State, h.Message)
					continue
				}
				fmt.Fprintf(out, "  %d 个改动文件", *h.Changed)
				if h.Ahead != nil {
					fmt.Fprintf(out, " · 领先 %d · 落后 %d", *h.Ahead, *h.Behind)
				} else {
					fmt.Fprintf(out, " · %s", h.Push)
				}
				fmt.Fprintln(out)
			}
		}
		manual := false
		for _, r := range v.Pending {
			state := "自动创建中"
			if !r.Automatic {
				manual = true
				state = "待确认"
			}
			fmt.Fprintf(out, "%s · %s", state, moduleLabel(r.Service, r.Module))
			if r.ReviewReason != "" {
				fmt.Fprintf(out, " · %s", r.ReviewReason)
			}
			if r.Reason != "" {
				fmt.Fprintf(out, " · %s", r.Reason)
			}
			fmt.Fprintln(out)
		}
		for _, r := range v.Results {
			fmt.Fprintf(out, "%s:%s · %s · %s", r.ServiceID, r.ModuleID, r.ID, r.Message)
			if r.Path != "" {
				fmt.Fprintf(out, " · %s", r.Path)
			}
			if r.Branch != "" {
				fmt.Fprintf(out, " · %s", r.Branch)
			}
			fmt.Fprintln(out)
		}
		if manual && cmd == "worktree request" && len(v.Results) == 0 {
			fmt.Fprintln(out, "请在 Silverwing 的「任务分支」中确认添加。")
		}
	case []taskprogress.Entry:
		if len(v) == 0 {
			fmt.Fprintln(out, "无待处理记录")
		}
		for _, e := range v {
			printProgressEntry(out, e)
		}
	case application.TaskProgressResult:
		if v.Organized > 0 {
			fmt.Fprintf(out, "%s · 已整理 %d 条主题，进展原文未变\n", v.Task, v.Organized)
			return
		}
		if v.Notice != "" {
			fmt.Fprintln(out, v.Notice)
		}
		if v.SearchResult != nil {
			if len(v.Matches) == 0 {
				fmt.Fprintln(out, "未找到匹配的任务进展")
			}
			for _, e := range v.Matches {
				printProgressTopic(out, e, v.MatchTopics[e.ID])
			}
			if v.NextOffset > 0 {
				fmt.Fprintf(out, "还有更多结果，可加 --offset %d 继续查询。\n", v.NextOffset)
			}
			return
		}
		if v.Recorded != nil {
			label := "已记录"
			if v.Duplicate {
				label = "已存在，沿用原记录"
			}
			fmt.Fprintf(out, "%s · %s · %s\n", label, v.Task, v.Recorded.ID)
			if strings.HasPrefix(cmd, "task progress delivery ") {
				fmt.Fprintln(out, v.Recorded.Text)
			}
			if id := v.Recorded.SupersededBy; id != "" {
				fmt.Fprintf(out, "原记录已被修正 → %s\n", id)
			}
			return
		}
		if cmd == "task progress export" {
			fmt.Fprint(out, "# ")
		}
		fmt.Fprintf(out, "%s · 任务进展\n\n", v.Task)
		if cmd == "task progress show" {
			fmt.Fprintf(out, "摘要版本 %s\n", v.Revision)
		}
		if v.Updated == nil {
			fmt.Fprintln(out, "暂无进展记录")
		}
		for _, item := range []struct{ label, value string }{{"阶段", v.Stage}, {"现状", v.Summary}, {"下一步", v.Next}} {
			if item.value != "" {
				fmt.Fprintf(out, "- %s · %s\n", item.label, item.value)
			}
		}
		for _, group := range []struct {
			title string
			items []taskprogress.Entry
		}{
			{"当前卡点", v.Blockers}, {"未完成计划", v.Plans}, {"近期记录", v.Recent}, {"完整记录", v.History},
		} {
			if len(group.items) == 0 {
				continue
			}
			if cmd == "task progress export" {
				fmt.Fprint(out, "\n## ")
			}
			fmt.Fprintln(out, group.title)
			for _, e := range group.items {
				printProgressTopic(out, e, v.Topics[e.ID])
			}
		}
		if v.HasMore {
			fmt.Fprintln(out, "完整记录可用 sw task progress show --full 查看。")
		}
	}
}

func moduleLabel(service, module string) string {
	if module == "" || module == service {
		return service
	}
	return service + " / " + module
}

func printProgressEntry(out io.Writer, e taskprogress.Entry) {
	printProgressTopic(out, e, taskprogress.Topic{})
}

func printProgressTopic(out io.Writer, e taskprogress.Entry, topic taskprogress.Topic) {
	label := e.Label()
	if topic.Highlight != "" {
		label = (taskprogress.Entry{Change: taskprogress.Change{Kind: topic.Highlight}}).Label()
	}
	parts := []string{e.Recorded.Local().Format("2006-01-02 15:04"), label, e.ID}
	if topic.Title != "" {
		parts = append(parts, topic.Title)
	}
	if topic.OccurredAt != "" {
		parts = append(parts, "发生时间 "+topic.OccurredAt)
	}
	if e.Supersedes != "" {
		parts = append(parts, "修正 "+e.Supersedes)
	}
	if e.SupersededBy != "" {
		parts = append(parts, "已被修正 → "+e.SupersededBy)
	}
	if e.Target != "" {
		parts = append(parts, e.Target)
	}
	parts = append(parts, e.Details()...)
	fmt.Fprintf(out, "- %s\n", strings.Join(parts, " · "))
}
