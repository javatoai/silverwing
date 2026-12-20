package main

import (
	"fmt"
	"io"

	"silverwing-go/internal/application"
	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

func (o options) printResult(out io.Writer, data any, code int) {
	switch result := data.(type) {
	case []application.CLITagTarget:
		if len(result) > 0 || code == 0 {
			printTagList(out, result)
		}
	case []application.CLITagReceipt:
		if code == 0 {
			fmt.Fprintf(out, "本机已推送的测试 Tag（%d 条）\n", len(result))
			for _, receipt := range result {
				fmt.Fprintln(out)
				printTagField(out, receipt.Service, receipt.Tag)
				printTagDetail(out, "模块", receipt.ModuleID)
				printTagDetail(out, "分支", receipt.Branch)
				printTagDetail(out, "创建时间", receipt.CreatedAt)
				printTagDetail(out, "操作 ID", receipt.OperationID)
			}
		}
	case application.CLITagPreflightResult:
		printTagPreflight(out, result, code == 0)
	case application.CLITagJobResult:
		printTagJob(out, result)
	case []delivery.TagObservation:
		if len(result) > 0 || code == 0 {
			printTagStatus(out, result, o.batch, code == 0)
		}

	}
}

func printTagList(out io.Writer, targets []application.CLITagTarget) {
	selectable := 0
	for _, target := range targets {
		if target.Selectable {
			selectable++
		}
	}
	fmt.Fprintf(out, "服务列表: %d 项（%d 项可选）\n", len(targets), selectable)
	for _, target := range targets {
		fmt.Fprintln(out)
		state := "可选"
		remote := target.Remote
		if !target.Selectable {
			state = "不可选"
			remote = "" // An unresolved target still contains its configured ref.
		}
		printTagField(out, tagTargetName(target), state)
		printTagDetail(out, "服务选择值", target.SelectionKey)
		printTagBranches(out, target.SourceBranch, remote, target.TargetBranch)
		printTagDetail(out, "原因", target.Error)
	}
}

func tagTargetName(target application.CLITagTarget) string {
	if target.Module != "" {
		return target.Service + " / " + target.Module
	}
	return target.Service
}

func printTagBranches(out io.Writer, source, remote, target string) {
	printTagDetail(out, "源分支", source)
	if target != "" {
		if remote != "" {
			target = remote + "/" + target
		}
		printTagDetail(out, "目标分支", target)
	}
}

func printTagPreflight(out io.Writer, result application.CLITagPreflightResult, complete bool) {
	items := result.Items
	printTagField(out, "预检编号", result.ID)
	if complete && len(items) > 0 {
		fmt.Fprintf(out, "预检结果: 预检全部通过（%d 项）\n", len(items))
	} else {
		printTagField(out, "预检结果", "预检未全部通过")
	}
	for _, item := range items {
		fmt.Fprintln(out)
		preview := item.Preview
		state := "预检通过"
		if item.BlockedBy != "" {
			state = "等待前序预检"
		} else if len(preview.ConflictFiles) > 0 {
			state = "预检发现合并冲突"
		} else if item.Error != "" {
			state = "预检失败"
		}
		printTagField(out, tagTargetName(item.Target), state)
		printTagDetail(out, "服务选择值", item.Target.SelectionKey)
		printTagBranches(out, preview.SourceBranch, preview.Remote, tagTextValue(preview.TargetBranch))
		printTagDetail(out, "预估 Tag", preview.EstimatedTag)
		printTagDetail(out, "原因", item.Error)
		if item.Error != "" {
			printTagDetail(out, "操作 ID", item.OperationID)
			printTagDetail(out, "冲突工作区", item.Worktree)
		}
		printTagConflict(out, nil, preview.ConflictFiles, item.BlockedBy)
	}
}

func printTagJob(out io.Writer, job application.CLITagJobResult) {
	printTagField(out, "批次 ID", job.BatchID)
	for i, item := range job.Items {
		if job.BatchID != "" || i > 0 {
			fmt.Fprintln(out)
		}
		record := item.Record
		name := "操作结果"
		if record != nil && record.ServiceName != "" {
			name = record.ServiceName
		}
		printTagField(out, name, tagJobText(item))
		printTagDetail(out, "操作 ID", item.OperationID)
		printTagDetail(out, "服务选择值", item.SelectionKey)
		printTagDetail(out, "原因", item.Error)
		if record == nil {
			continue
		}
		printTagDetail(out, "Tag", record.Tag)
		printTagDetail(out, "保留工作区", record.PreflightWorktree)
		if unresolvedConflict(record.State, record.Conflict) {
			printTagDetail(out, "合并提示", record.ConflictSummary)
		} else if item.Error == "" && record.State != string(domain.TagOperationSuccess) {
			printTagDetail(out, "说明", record.Detail)
		}
		printTagConflict(out, record.Conflict, record.ConflictFiles, record.BlockedBy)
	}
}

func tagJobText(item application.CLITagJobItem) string {
	if item.Record != nil && unresolvedConflict(item.Record.State, item.Record.Conflict) {
		return "合并冲突"
	}
	switch item.Phase {
	case application.TagJobPhaseBlocked:
		return "等待关联操作"
	case application.TagJobPhaseCanceled:
		return "已取消"
	case application.TagJobPhaseFailed:
		return "构建失败"
	case application.TagJobPhaseCompleted:
		if item.Record != nil && item.Record.State == string(domain.TagOperationSuccess) && item.Error == "" {
			return "Tag 已推送"
		}
	}
	return "构建未完成"
}

func printTagStatus(out io.Writer, rows []delivery.TagObservation, batchID string, complete bool) {
	printTagField(out, "批次 ID", batchID)
	pushesReady := complete && len(rows) > 0
	for i, row := range rows {
		op := row.Operation
		pushesReady = pushesReady && row.Git.State == "PUSHED"
		if batchID != "" || i > 0 {
			fmt.Fprintln(out)
		}
		printTagField(out, "服务", op.ServiceName)
		printTagDetail(out, "操作 ID", op.OperationID)
		printTagDetail(out, "Tag", tagTextValue(op.Tag))
		printTagDetail(out, "Tag 推送", gitPushText(row.Git.State))
		printTagDetail(out, "远端提交", row.Git.SHA)
		printTagDetail(out, "远端校验", row.Git.Error)
		printTagDetail(out, "保留工作区", op.PreflightWorktree)
		if op.PreflightID != "" && op.State != domain.TagOperationSuccess {
			printTagDetail(out, "上次执行结果", tagTextValue(op.Message))
		}
		if unresolvedConflict(string(op.State), op.Conflict) {
			printTagDetail(out, "合并提示", row.ConflictSummary())
		} else if op.BlockedBy == "" {
			printTagDetail(out, "说明", tagTextValue(row.Guidance))
		}
		printTagConflict(out, op.Conflict, op.ConflictFiles, op.BlockedBy)
	}
	if batchID == "" {
		return
	}
	fmt.Fprintln(out, "\n批次汇总:")
	if pushesReady {
		printTagDetail(out, "Tag 推送", "整批 Tag 已推送且提交一致")
	} else {
		printTagDetail(out, "Tag 推送", "Tag 推送尚未全部确认成功")
	}
}

func gitPushText(state string) string {
	switch state {
	case "PUSHED":
		return "已推送且提交一致"
	case "NOT_CREATED":
		return "无 Tag 记录"
	case "NOT_PUSHED":
		return "远端暂无 Tag"
	case "MISMATCH":
		return "远端 Tag 指向不同提交"
	default:
		return "查询未确认"
	}
}

func printTagConflict(out io.Writer, conflict *domain.TagConflict, files []string, blocker string) {
	if conflict != nil {
		printTagDetail(out, "冲突工作区", conflict.Worktree)
	}
	for _, file := range files {
		printTagDetail(out, "冲突文件", file)
	}
	printTagDetail(out, "阻塞操作 ID", blocker)
}

func printTagDetail(out io.Writer, label, value string) {
	printTagField(out, "  "+label, value)
}

func printTagField(out io.Writer, label, value string) {
	if value != "" {
		fmt.Fprintf(out, "%s: %s\n", label, value)
	}
}

func tagTextValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
