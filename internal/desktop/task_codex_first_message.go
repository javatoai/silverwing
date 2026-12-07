package desktop

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
)

type taskCodexFirstMessageJobs struct {
	lifecycle asyncjob.Group
	// Notices are only accessed on the window thread.
	next    uint64
	notices []*taskCodexFirstMessageNotice
}

type taskCodexFirstMessageNotice struct {
	scope, title, path, createdAt string
	home, profile                 string
	lease                         *asyncjob.Lease
	progress, message, failure    string
	reopen                        func()
}

func (n *taskCodexFirstMessageNotice) withTitle(text string) string {
	if n.title == "" || text == "" {
		return text
	}
	return n.title + " · " + text
}

func (s *app) taskCodexFirstMessageScheduler() func(application.TaskCodexFirstMessageJob) {
	window := s.win
	if window == nil || window.IsDestroyed() {
		return nil
	}
	jobs := &s.taskUnit.state.codexFirstMessages
	home, profile := s.snapshot.Home, s.snapshot.ProfileID
	post := func(callback func()) bool {
		if window.IsDestroyed() {
			return false
		}
		window.Update(callback)
		return true
	}
	current := func() bool {
		return s.win == window && !window.IsDestroyed() && s.snapshot.Home == home && s.snapshot.ProfileID == profile
	}
	return func(job application.TaskCodexFirstMessageJob) {
		jobs.lifecycle.Post(post, func() {
			if current() && job.Run != nil {
				jobs.start(job, home, profile, post, current)
			}
		})
	}
}

func (j *taskCodexFirstMessageJobs) start(job application.TaskCodexFirstMessageJob, home, profile string, post func(func()) bool, current func() bool) {
	for _, notice := range j.notices {
		if notice.home == home && notice.profile == profile && notice.path == job.TaskPath && notice.createdAt == job.TaskCreatedAt {
			return
		}
	}
	lease, err := j.lifecycle.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	j.next++
	notice := &taskCodexFirstMessageNotice{
		scope: "task-codex-first-message-" + strconv.FormatUint(j.next, 10), title: job.TaskTitle,
		path: job.TaskPath, createdAt: job.TaskCreatedAt, home: home, profile: profile, lease: lease,
		progress: "正在登记 Codex 项目，若有提示请确认文件夹…",
	}
	j.notices = append(j.notices, notice)
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		result, err := job.Run(lease.Context(), func() {
			j.lifecycle.Post(post, func() {
				if current() && notice.lease == lease && notice.progress != "" {
					notice.progress = "Codex 首条消息已排队，正在打开任务聊天…"
				}
			})
		})
		j.lifecycle.Post(post, func() {
			if !current() {
				return
			}
			notice.progress = ""
			if err != nil {
				notice.failure = notice.withTitle(strings.TrimSpace(result.Message + "\n" + err.Error()))
				if result.Reopen != nil {
					notice.reopen = func() { j.reopen(notice, result.Reopen, post, current) }
				}
				return
			}
			notice.message = notice.withTitle(result.Message)
		})
	}()
}

func (j *taskCodexFirstMessageJobs) reopen(notice *taskCodexFirstMessageNotice, open func(context.Context) error, post func(func()) bool, current func() bool) {
	if !current() || notice.progress != "" || notice.failure == "" {
		return
	}
	lease, err := j.lifecycle.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	notice.lease = lease
	notice.progress, notice.failure = "正在打开 Codex 原聊天…", ""
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		err := open(lease.Context())
		j.lifecycle.Post(post, func() {
			if !current() {
				return
			}
			notice.progress = ""
			if err != nil {
				notice.failure = notice.withTitle("未能打开 Codex 原聊天。" + err.Error())
				return
			}
			notice.reopen = nil
			notice.message = notice.withTitle("已请求打开 Codex 原聊天")
		})
	}()
}

func (s *app) renderTaskCodexFirstMessageNotifications(c *ui.Context) {
	jobs := &s.taskUnit.state.codexFirstMessages
	retained := jobs.notices[:0]
	for _, notice := range jobs.notices {
		if notice.home != s.snapshot.Home || notice.profile != s.snapshot.ProfileID {
			notice.lease.Cancel()
			notice.progress, notice.message, notice.failure, notice.reopen = "", "", "", nil
		}
		s.operationNotifications.progress(c, notice.scope+"-progress", notice.withTitle(notice.progress), "", "", nil)
		s.operationNotifications.presentWithErrorAction(c, notice.scope, &notice.message, &notice.failure, "success", "打开原聊天", notice.reopen)
		if notice.progress != "" || notice.message != "" || notice.failure != "" {
			retained = append(retained, notice)
		} else {
			delete(s.operationNotifications.shown, notice.scope)
		}
	}
	clear(jobs.notices[len(retained):])
	jobs.notices = retained
}

func (s *taskController) closeTaskCodexFirstMessages(ctx context.Context) error {
	jobs := &s.state.codexFirstMessages
	jobs.lifecycle.Close()
	return jobs.lifecycle.Wait(ctx)
}
