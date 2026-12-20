package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

func TestTagTextListGroupsSelectableAndUnavailableServices(t *testing.T) {
	var out bytes.Buffer
	o := options{command: "list"}
	o.outputResult(&out, io.Discard, []application.CLITagTarget{
		{Service: "支付", Module: "api", SelectionKey: "payment:api", Selectable: true, SourceBranch: "feature/x", Remote: "origin", TargetBranch: "uat"},
		{Service: "支付", Module: "worker", SelectionKey: "payment:worker", SourceBranch: "feature/x", Remote: "origin", TargetBranch: "origin/uat", Error: "模块未启用 Tag"},
	}, 0, nil)
	want := `服务列表: 2 项（1 项可选）

支付 / api: 可选
  服务选择值: payment:api
  源分支: feature/x
  目标分支: origin/uat

支付 / worker: 不可选
  服务选择值: payment:worker
  源分支: feature/x
  目标分支: origin/uat
  原因: 模块未启用 Tag
`
	if got := out.String(); got != want {
		t.Fatalf("unexpected service list:\n%s", got)
	}
}

func TestTagTextPreflightShowsDecisionAndBranches(t *testing.T) {
	target, version := "uat", "1.2.3.beta-1"
	item := application.CLITagPreflightItem{
		Target: application.CLITagTarget{Service: "支付", Module: "api", SelectionKey: "payment:api"},
		Preview: delivery.TagPreflight{
			SourceBranch: "feature/x", Remote: "origin", TargetBranch: &target, EstimatedTag: version,
		},
	}
	var out bytes.Buffer
	o := options{command: "build", dryRun: true}
	o.outputResult(&out, io.Discard, application.CLITagPreflightResult{ID: "preview-1", Items: []application.CLITagPreflightItem{item}}, 0, nil)
	checkTagText(t, out.String(), "预检编号: preview-1\n预检结果: 预检全部通过（1 项）\n\n支付 / api: 预检通过",
		"  服务选择值: payment:api", "  源分支: feature/x", "  目标分支: origin/uat", "  预估 Tag: "+version)

	out.Reset()
	item.Preview.ConflictFiles = []string{"dir/测试.txt"}
	item.OperationID = "op-preview"
	item.Error, item.Worktree = "需要解决冲突", "D:/temp/冲突 目录"
	o.outputResult(&out, io.Discard, application.CLITagPreflightResult{ID: "preview-1", Items: []application.CLITagPreflightItem{item}}, exitConflict, nil)
	checkTagText(t, out.String(), "预检结果: 预检未全部通过", "支付 / api: 预检发现合并冲突", "  操作 ID: op-preview",
		"  原因: 需要解决冲突", "  冲突文件: dir/测试.txt", "  冲突工作区: D:/temp/冲突 目录")
	if strings.Contains(out.String(), "预检全部通过") {
		t.Fatal(out.String())
	}
}

func TestTagTextStatusReportsOnlyGitEvidence(t *testing.T) {
	var out bytes.Buffer
	o := options{command: "status", batch: "batch-a"}
	tag := "1.2.3.beta-1"
	row := delivery.TagObservation{
		TagOperationReport: delivery.TagOperationReport{Operation: domain.TagOperation{
			OperationID: "op-a", ServiceName: "支付", Tag: &tag, State: domain.TagOperationSuccess,
			GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess, UAT: domain.GenbuSuccess},
		}},
		Git: delivery.TagPushStatus{State: "PUSHED", SHA: "deadbeef"},
	}
	o.outputResult(&out, io.Discard, []delivery.TagObservation{row}, 0, nil)
	checkTagText(t, out.String(), "批次 ID: batch-a\n\n服务: 支付\n  操作 ID: op-a", "  Tag: "+tag, "远端提交: deadbeef", "整批 Tag 已推送且提交一致")
	if strings.Contains(out.String(), "Genbu") || strings.Contains(out.String(), "UAT") {
		t.Fatal(out.String())
	}
	out.Reset()
	row.Git = delivery.TagPushStatus{State: "MISMATCH", Error: "提交不一致"}
	o.outputResult(&out, io.Discard, []delivery.TagObservation{row}, exitError, nil)
	checkTagText(t, out.String(), "提交不一致", "Tag 推送尚未全部确认成功")
}

func TestTagTextConflictKeepsActionDetails(t *testing.T) {
	var out bytes.Buffer
	o := options{command: "build"}
	o.outputResult(&out, io.Discard, application.CLITagJobResult{BatchID: "batch-a", Items: []application.CLITagJobItem{
		{OperationID: "op-a", SelectionKey: "payment:api", Phase: application.TagJobPhaseConflict, Record: &application.TagRecord{
			ServiceName: "支付", State: string(domain.TagOperationConflict), ConflictSummary: "禁止将 B 分支合并到 A 分支",
			Conflict: &domain.TagConflict{Worktree: "D:/temp/冲突 目录"}, ConflictFiles: []string{"README.md"},
		}},
		{OperationID: "op-b", Phase: application.TagJobPhaseBlocked, Record: &application.TagRecord{ServiceName: "账单", BlockedBy: "op-a"}},
	}}, exitConflict, nil)
	checkTagText(t, out.String(), "批次 ID: batch-a\n\n支付: 合并冲突\n  操作 ID: op-a", "  服务选择值: payment:api",
		"  合并提示: 禁止将 B 分支合并到 A 分支", "  冲突工作区: D:/temp/冲突 目录", "  冲突文件: README.md",
		"\n\n账单: 等待关联操作\n  操作 ID: op-b\n  阻塞操作 ID: op-a")

}

func TestTagTextRetryShowsOperationAndPushedTag(t *testing.T) {
	var out bytes.Buffer
	o := options{command: "retry", operation: "op-a"}
	o.outputResult(&out, io.Discard, application.CLITagJobResult{BatchID: "batch-a", Items: []application.CLITagJobItem{
		{OperationID: "op-a", SelectionKey: "payment:api", Phase: application.TagJobPhaseCompleted, Record: &application.TagRecord{
			ServiceName: "支付", State: string(domain.TagOperationSuccess), Tag: "1.2.3.beta-1",
		}},
	}}, 0, nil)
	want := "批次 ID: batch-a\n\n支付: Tag 已推送\n  操作 ID: op-a\n  服务选择值: payment:api\n  Tag: 1.2.3.beta-1\n"
	if got := out.String(); got != want {
		t.Fatalf("unexpected retry output:\n%s", got)
	}
}

func TestTagCLIRemovesBatchNotification(t *testing.T) {
	var out, stderr bytes.Buffer
	code := run(context.Background(), []string{"tag", "notify", "--batch", "sample"}, &out, &stderr)
	if code != exitUsage || out.Len() != 0 || !strings.Contains(stderr.String(), "未知 Tag 命令") ||
		strings.Contains(stderr.String(), "sw tag notify") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out.String(), stderr.String())
	}
}

func checkTagText(t *testing.T, output string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(output, fragment) {
			t.Fatalf("missing %q in:\n%s", fragment, output)
		}
	}
}
