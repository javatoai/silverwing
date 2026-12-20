package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/application"
	"silverwing-go/internal/profilelaunch"
	"silverwing-go/internal/taskprogress"
)

const taskUsage = `任务和进展（支持 --task <任务目录名>、--conf-dir <目录> 和 --json）:
  sw task current                 查看当前任务
  sw task services                列出可用服务、模块及是否已关联当前任务
  sw task progress show [--full]  查看摘要，--full 包含全部历史
  sw task progress search [关键词] [--type <类型>] [--since YYYY-MM-DD] [--until YYYY-MM-DD]
    [--limit 10] [--offset 0] [--full] [--include-superseded] [--id <记录ID>]
  sw task progress update [--if-revision <版本>] [--summary <现状>] [--stage <阶段>] [--next <下一步> | --clear-next]
  sw task progress log --text <已核实的进展> [--source <来源>]
  sw task progress plan add --text <计划>
  sw task progress plan list
  sw task progress plan done --id <计划ID> [--detail <结果>]
  sw task progress decision add [--title <短主题>] --text <决定及依据> [--source <来源>]
  sw task progress conclusion add --title <结果及限制> --text <结论详情> [--source <依据>]
  sw task progress organize --file <整理文件.json>  仅整理本机主题，保留历史原文
  sw task progress discussion add --text <群聊摘要> --speaker <发言人> [--time <时间>] [--link <原消息链接>]
  sw task progress blocker add --text <卡点>
  sw task progress blocker list
  sw task progress blocker resolve --id <卡点ID> [--detail <解决方式>]
  sw task progress verify add --result <结果> --detail <验证范围及证据>
  sw task progress delivery uat --operation <本任务Tag操作ID> [--ready]
  sw task progress delivery dragon --approval <审批单ID>
  sw task progress correct --id <原记录ID> --text <修正后全文> [--source <依据>] [--result <验证结果>]
  sw task progress export         输出 Markdown 到标准输出

默认从当前任务目录或其 Worktree 识别任务。在其他目录请加 --task。
原文保存在任务根目录的 process.json，主题保存在本机配置目录，由 CLI 维护，不参与资料 Git 同步。
写进展可加 --title <单行主题，最多 42 字>，能核实发生时间时加 --occurred-at "YYYY-MM-DD HH:mm[:ss]" 或 RFC3339。
关键进展只列决策、最终结论和改变后续行动的结果。常规验证用 verify add，重要结果可加 --conclusion 和 --title。
整理文件包含 show --full --json 的 task、created_at、journal_sha256 和以记录 ID 为键的 topics 对象。
进展只记录已脱敏的内容。show 默认返回当前状态、待办、卡点及近期记录。
更新摘要时传入 show 返回的 revision，版本已变化时重新读取并核对。日志可直接追加。
写入可加 --request-id <唯一标识>，重试时复用。默认 5 分钟内相同记录只写一次。
检索按记录时间从新到旧，日期含首尾两天，关键词按字面匹配，忽略大小写。
类型为 update、log、delivery、decision、conclusion、discussion、verify、plan、done、blocker、resolve。
用 search --type delivery 查看 Silverwing 已确认的工作区、Tag、UAT 发布和青龙提测记录。
用 sw tag history --task <任务目录名> 从本机查询已推送测试 Tag 的操作 ID。
独立 genbu 或 dragon 执行后，可用 delivery 只读核验平台并补记进展。--ready 同时核对 UAT Pod 就绪。
检索默认隐藏已修正的原文。--id 查单条全文，--include-superseded 含历史版本。
`

const worktreeUsage = `Worktree（支持 --task <任务目录名>、--conf-dir <目录> 和 --json）:
  sw worktree list [--service <服务[:模块]>]    查看任务工作区和待确认申请
  sw worktree status [--service <服务[:模块]>]  本地核对仓库、分支和未提交改动
  sw worktree doctor [--service <服务[:模块]>] [--changes]  只读检查可改范围及冲突，可附文件路径和状态
  sw worktree request --service <服务[:模块]> ... [--reason <申请原因>] [--wait [--timeout 10m]]
加 --wait 等待批准、创建和 Git 检查，默认 10 分钟，--timeout 可指定 30m 等时长。
超时或中断仅结束等待。用 sw worktree list 查看原申请，重复申请复用待处理编号。
默认每次在 Silverwing「任务分支」中确认。开启自动批准后由 sw 后台创建，桌面可关闭。
同名分支默认转人工确认，可在设置中打开自动复用。不会强制占用其他工作区的分支。
可重复传 --service。不传 --wait 时提交后立即返回，可用 sw worktree doctor 核对可编辑状态。
在任务目录或其 Worktree 内可省略 --task。用 sw task services 查询可用 ID。
`

type taskFlags struct {
	json, full            bool
	changes, wait         bool
	timeout               time.Duration
	ifRevision            string
	task, service, reason string
	services              serviceFlags
	change                taskprogress.Change
	topic                 taskprogress.Topic
	conclusion            bool
	organizationFile      string
	organization          *application.ProgressOrganization
	query                 *taskprogress.Query
	delivery              *application.TaskDeliveryRequest
}

// Installed by main. Run after TaskProgress returns, outside the task lock.
var showProgressNotification func(ctx context.Context, task, kind, title, id string) error

func notifyNewProgress(ctx context.Context, result *application.TaskProgressResult) {
	e := result.Recorded
	if showProgressNotification == nil || result.Duplicate || e == nil || (e.Kind != taskprogress.Plan && e.Kind != taskprogress.Blocker) {
		return
	}
	title := taskprogress.ShortTitle(e.Text)
	if result.Topic != nil && result.Topic.Title != "" {
		title = result.Topic.Title
	}
	timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := showProgressNotification(timeout, result.Task, e.Kind, title, e.ID); err != nil {
		result.Notice = strings.TrimSpace(result.Notice + "\n进展已保存，Windows 通知未送达。" + err.Error())
	}
}

func runTaskCommand(ctx context.Context, args []string, dirs profilelaunch.DirectoryFlags, asJSON bool, out, stderr io.Writer) int {
	help := taskUsage
	if args[0] == "worktree" {
		help = worktreeUsage
	}
	cmd := args[0]
	args = args[1:]
	for len(args) > 0 && cmd != "task progress search" && !strings.HasPrefix(args[0], "-") {
		if args[0] == "help" {
			fmt.Fprint(out, help)
			return 0
		}
		cmd += " " + args[0]
		args = args[1:]
	}
	parent := cmd == "task" || cmd == "worktree" || cmd == "task progress" || cmd == "task progress delivery"
	if parent && len(args) == 0 || len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(out, help)
		return 0
	}
	f := taskFlags{json: asJSON}
	fs := newCLIFlagSet("sw " + cmd)
	dirs.Register(fs)
	fs.StringVar(&f.task, "task", "", "任务目录名")
	fs.BoolVar(&f.json, "json", asJSON, "JSON 输出")
	fail := func(err error) int { return (options{asJSON: f.json}).outputResult(out, stderr, nil, exitUsage, err) }
	switch cmd {
	case "task current", "task services":
	case "worktree list", "worktree status", "worktree doctor":
		fs.StringVar(&f.service, "service", "", "服务或服务:模块")
		if cmd == "worktree doctor" {
			fs.BoolVar(&f.changes, "changes", false, "显示文件路径和状态")
		}
	case "worktree request":
		fs.Var(&f.services, "service", "服务或服务:模块，可重复")
		fs.StringVar(&f.reason, "reason", "", "需要此工作区的原因")
		fs.BoolVar(&f.wait, "wait", false, "等待申请处理和工作区就绪")
		fs.DurationVar(&f.timeout, "timeout", application.DefaultWorktreeWait, "等待时长")
	default:
		if !f.bindProgress(fs, cmd) {
			return fail(fmt.Errorf("未知命令 sw %s，请查看 sw %s --help", cmd, strings.Fields(cmd)[0]))
		}
	}
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(out, help)
				return 0
			}
			return fail(err)
		}
		if fs.NArg() == 0 {
			break
		}
		if f.query == nil {
			return fail(errors.New("存在多余参数，请使用 --text 或 --detail 指定内容"))
		}
		// Allow flags on either side of one positional search term.
		if f.query.Keyword != "" || strings.TrimSpace(fs.Arg(0)) == "" {
			return fail(errors.New("检索只接受一个非空关键词，含空格时请用引号包裹"))
		}
		f.query.Keyword = strings.TrimSpace(fs.Arg(0))
		args = fs.Args()[1:]
	}
	var invalid error
	fs.Visit(func(v *flag.Flag) {
		if v.Name == "timeout" && (!f.wait || f.timeout <= 0) {
			invalid = errors.New("--timeout 需要同时指定 --wait 和正数时长，例如 10m")
		}
		if (v.Name == "task" || v.Name == "title" || v.Name == "occurred-at" || v.Name == "service" || v.Name == "request-id" || v.Name == "id" || v.Name == "type" || v.Name == "if-revision") && strings.TrimSpace(v.Value.String()) == "" {
			invalid = fmt.Errorf("--%s 不能为空", v.Name)
		}
	})
	if invalid != nil {
		return fail(invalid)
	}
	for _, service := range f.services {
		if strings.TrimSpace(service) == "" {
			return fail(errors.New("--service 不能为空"))
		}
	}
	if cmd == "worktree request" && len(f.services) == 0 {
		return fail(errors.New("请用 --service 指定服务"))
	}
	if cmd == "task progress export" && f.json {
		return fail(errors.New("export 仅输出 Markdown，查询 JSON 请用 show --full --json"))
	}
	if f.change.Kind != "" {
		if err := f.change.Validate(); err != nil {
			return fail(err)
		}
		if f.conclusion {
			f.topic.Highlight = taskprogress.Conclusion
		}
		if err := f.topic.Validate(); err != nil {
			return fail(err)
		}
	}
	if cmd == "task progress organize" {
		if strings.TrimSpace(f.organizationFile) == "" {
			return fail(errors.New("请用 --file 指定整理文件"))
		}
		data, err := os.ReadFile(f.organizationFile)
		if err != nil {
			return fail(err)
		}
		dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
		dec.DisallowUnknownFields()
		f.organization = &application.ProgressOrganization{}
		if !utf8.Valid(data) || dec.Decode(f.organization) != nil || dec.Decode(new(any)) != io.EOF {
			return fail(errors.New("整理文件应为 UTF-8 JSON，包含 task、created_at、journal_sha256 和 topics"))
		}
	}
	if f.query != nil {
		if err := f.query.Validate(); err != nil {
			return fail(err)
		}
	}
	if f.delivery != nil {
		if err := f.delivery.Validate(); err != nil {
			return fail(err)
		}
	}
	o := options{asJSON: f.json, command: cmd}
	commands, code, err := openCommands(ctx, dirs)
	if err != nil {
		return o.outputResult(out, stderr, nil, code, err)
	}
	loc := application.TaskLocation{TaskID: f.task}
	if loc.TaskID == "" {
		loc.Directory, err = os.Getwd()
		if err != nil {
			return o.outputResult(out, stderr, nil, exitError, err)
		}
	}
	data, err := f.execute(ctx, cmd, loc, commands.Tasks)
	if err != nil {
		return o.outputResult(out, stderr, nil, exitError, err)
	}
	code = 0
	if v, ok := data.(application.WorktreeReport); ok {
		for _, item := range v.Results {
			if !item.CanEdit {
				code = exitError
				break
			}
		}
	}
	if f.json {
		return o.outputResult(out, stderr, data, code, nil)
	}
	printTaskCommand(out, cmd, data)
	return code
}

func (f *taskFlags) bindProgress(fs *flag.FlagSet, cmd string) bool {
	c := &f.change
	switch cmd {
	case "task progress show":
		fs.BoolVar(&f.full, "full", false, "包含历史")
	case "task progress delivery uat":
		f.delivery = &application.TaskDeliveryRequest{}
		fs.StringVar(&f.delivery.UATTagOperation, "operation", "", "本任务已推送的 Tag 操作 ID")
		fs.BoolVar(&f.delivery.UATReady, "ready", false, "同时核对目标 Pod Group 就绪")
	case "task progress delivery dragon":
		f.delivery = &application.TaskDeliveryRequest{}
		fs.StringVar(&f.delivery.DragonApproval, "approval", "", "已提交的青龙审批单 ID")
	case "task progress search":
		f.query = &taskprogress.Query{}
		q := f.query
		fs.StringVar(&q.Kind, "type", "", "记录类型")
		fs.StringVar(&q.ID, "id", "", "单条完整记录")
		fs.IntVar(&q.Limit, "limit", 10, "每页数量")
		fs.IntVar(&q.Offset, "offset", 0, "跳过的命中条数")
		fs.BoolVar(&q.Full, "full", false, "命中记录全文")
		fs.BoolVar(&q.IncludeSuperseded, "include-superseded", false, "包含已被修正的记录")
		for name, target := range map[string]*time.Time{"since": &q.Since, "until": &q.Before} {
			fs.Func(name, "本地日期 YYYY-MM-DD", func(raw string) error {
				date, err := time.ParseInLocation(time.DateOnly, raw, time.Local)
				if err != nil {
					return errors.New("日期格式应为 YYYY-MM-DD")
				}
				if name == "until" {
					date = date.AddDate(0, 0, 1)
				}
				*target = date
				return nil
			})
		}
	case "task progress export":
		f.full = true
	case "task progress plan list", "task progress blocker list":
	case "task progress update":
		c.Kind = taskprogress.Update
		fs.StringVar(&f.ifRevision, "if-revision", "", "仅在摘要版本未变更时更新")
		fs.StringVar(&c.Summary, "summary", "", "现状")
		fs.StringVar(&c.Stage, "stage", "", "阶段")
		fs.StringVar(&c.Next, "next", "", "下一步")
		fs.BoolVar(&c.ClearNext, "clear-next", false, "清除下一步")
	case "task progress log":
		c.Kind = taskprogress.Log
	case "task progress organize":
		fs.StringVar(&f.organizationFile, "file", "", "已核对的进展主题 JSON 文件")
	case "task progress conclusion add":
		c.Kind = taskprogress.Log
		f.conclusion = true
	case "task progress correct":
		c.Kind = taskprogress.Correct
		fs.StringVar(&c.Supersedes, "id", "", "被修正的记录 ID")
		fs.StringVar(&c.Result, "result", "", "修正验证记录的结果")
	case "task progress plan add":
		c.Kind = taskprogress.Plan
	case "task progress plan done":
		c.Kind = taskprogress.Done
	case "task progress blocker add":
		c.Kind = taskprogress.Blocker
	case "task progress blocker resolve":
		c.Kind = taskprogress.Resolve
	case "task progress decision add":
		c.Kind = taskprogress.Decision
	case "task progress discussion add":
		c.Kind = taskprogress.Discussion
		fs.StringVar(&c.Speaker, "speaker", "", "发言人")
		fs.StringVar(&c.Link, "link", "", "原消息链接")
		fs.StringVar(&c.Time, "time", "", "原消息时间")
	case "task progress verify add":
		c.Kind = taskprogress.Verify
		fs.StringVar(&c.Result, "result", "", "验证结果")
	default:
		return false
	}
	switch c.Kind {
	case "", taskprogress.Update:
	case taskprogress.Done, taskprogress.Resolve:
		fs.StringVar(&c.Target, "id", "", "待处理记录 ID")
		fs.StringVar(&c.Text, "detail", "", "处理结果")
	case taskprogress.Verify:
		fs.StringVar(&c.Text, "detail", "", "验证详情")
	default:
		fs.StringVar(&c.Text, "text", "", "记录内容")
	}
	if c.Kind != "" {
		fs.StringVar(&f.topic.Title, "title", "", "一句话主题，最多 42 字")
		fs.StringVar(&f.topic.OccurredAt, "occurred-at", "", "事件发生的完整日期和时间")
		switch c.Kind {
		case taskprogress.Verify, taskprogress.Resolve, taskprogress.Done, taskprogress.Correct, taskprogress.Update:
			fs.BoolVar(&f.conclusion, "conclusion", false, "标记为影响后续行动的重要结论")
		}
		fs.StringVar(&c.Source, "source", "", "证据来源")
		fs.StringVar(&c.RequestID, "request-id", "", "同一操作重试时复用的唯一标识")
	}
	return true
}

func (f taskFlags) execute(ctx context.Context, cmd string, loc application.TaskLocation, api application.TaskCommands) (any, error) {
	switch cmd {
	case "task current":
		return api.CurrentTask(ctx, loc)
	case "task services":
		return api.TaskServices(ctx, loc)
	case "task progress delivery uat", "task progress delivery dragon":
		request := *f.delivery
		request.Location = loc
		return api.RecordTaskDelivery(ctx, request)
	case "worktree list", "worktree status", "worktree doctor":
		return api.Worktrees(ctx, application.WorktreeQuery{Location: loc, Service: f.service, Status: cmd == "worktree status", Doctor: cmd == "worktree doctor", Changes: f.changes})
	case "worktree request":
		return api.RequestWorktrees(ctx, application.WorktreeProposal{Location: loc, Services: f.services, Reason: f.reason, Wait: f.wait, Timeout: f.timeout, Launch: launchWorktreeBatch})
	default:
		req := application.TaskProgressRequest{Location: loc, Full: f.full, Query: f.query, IfRevision: f.ifRevision, Topic: f.topic, Organize: f.organization}
		if f.change.Kind != "" {
			req.Change = &f.change
		}
		result, err := api.TaskProgress(ctx, req)
		if err != nil {
			return nil, err
		}
		notifyNewProgress(ctx, &result)
		switch cmd {
		case "task progress plan list":
			return result.Plans, nil
		case "task progress blocker list":
			return result.Blockers, nil
		}
		return result, nil
	}
}
