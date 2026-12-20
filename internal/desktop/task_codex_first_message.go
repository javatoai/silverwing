package desktop

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
)

type taskCodexFirstMessageJobs struct {
	lifecycle asyncjob.Group
	// Notices and the batch queue are only accessed on the window thread.
	next         uint64
	notices      []*taskCodexFirstMessageNotice
	batchPending []taskCodexFirstMessageBatchJob
	batchRunning bool
}

type taskCodexFirstMessageTarget struct {
	home, profile string
	post          func(func()) bool
	current       func() bool
}

type taskCodexFirstMessageBatchJob struct {
	job    application.TaskCodexFirstMessageJob
	target taskCodexFirstMessageTarget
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
	target, ok := s.taskCodexFirstMessageTarget()
	if !ok {
		return nil
	}
	jobs := &s.taskUnit.state.codexFirstMessages
	return func(job application.TaskCodexFirstMessageJob) {
		jobs.lifecycle.Post(target.post, func() {
			if target.current() && job.Run != nil {
				jobs.start(job, target, nil)
			}
		})
	}
}

func (s *app) taskBatchCodexFirstMessageScheduler() func(application.TaskCodexFirstMessageJob) {
	target, ok := s.taskCodexFirstMessageTarget()
	if !ok {
		return nil
	}
	return s.taskUnit.state.codexFirstMessages.batchScheduler(target)
}

func (s *app) taskCodexFirstMessageTarget() (taskCodexFirstMessageTarget, bool) {
	window := s.win
	if window == nil || window.IsDestroyed() {
		return taskCodexFirstMessageTarget{}, false
	}
	home, profile := s.snapshot.Home, s.snapshot.ProfileID
	post := func(callback func()) bool {
		if window.IsDestroyed() {
			return false
		}
		s.postDesktop(window, callback)
		return true
	}
	current := func() bool {
		return s.win == window && !window.IsDestroyed() && s.snapshot.Home == home && s.snapshot.ProfileID == profile
	}
	return taskCodexFirstMessageTarget{home: home, profile: profile, post: post, current: current}, true
}

func (j *taskCodexFirstMessageJobs) batchScheduler(target taskCodexFirstMessageTarget) func(application.TaskCodexFirstMessageJob) {
	type taskInstance struct{ path, createdAt string }
	seen := make(map[taskInstance]struct{})
	return func(job application.TaskCodexFirstMessageJob) {
		if job.Run == nil {
			return
		}
		j.lifecycle.Post(target.post, func() {
			if !target.current() {
				return
			}
			key := taskInstance{job.TaskPath, job.TaskCreatedAt}
			if _, exists := seen[key]; exists {
				return
			}
			seen[key] = struct{}{}
			j.batchPending = append(j.batchPending, taskCodexFirstMessageBatchJob{job: job, target: target})
			j.startNextBatchJob()
		})
	}
}

func (j *taskCodexFirstMessageJobs) startNextBatchJob() {
	for !j.batchRunning && len(j.batchPending) > 0 {
		next := j.batchPending[0]
		j.batchPending[0] = taskCodexFirstMessageBatchJob{}
		j.batchPending = j.batchPending[1:]
		if next.target.current() {
			j.batchRunning = j.start(next.job, next.target, func() {
				j.batchRunning = false
				j.startNextBatchJob()
			})
		}
	}
}

func (j *taskCodexFirstMessageJobs) start(job application.TaskCodexFirstMessageJob, target taskCodexFirstMessageTarget, onFinished func()) bool {
	home, profile, post, current := target.home, target.profile, target.post, target.current
	for _, notice := range j.notices {
		if notice.home == home && notice.profile == profile && notice.path == job.TaskPath && notice.createdAt == job.TaskCreatedAt {
			return false
		}
	}
	lease, err := j.lifecycle.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return false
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
			if onFinished != nil {
				defer onFinished()
			}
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
	return true
}

func (j *taskCodexFirstMessageJobs) reopen(notice *taskCodexFirstMessageNotice, open func(context.Context) error, post func(func()) bool, current func() bool) {
	// The toast button clears its displayed failure before invoking the action.
	if !current() || notice.progress != "" || notice.reopen == nil || !slices.Contains(j.notices, notice) {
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

func (s *app) renderTaskCodexFirstMessageNotifications() {
	jobs := &s.taskUnit.state.codexFirstMessages
	jobs.batchPending = slices.DeleteFunc(jobs.batchPending, func(pending taskCodexFirstMessageBatchJob) bool {
		return !pending.target.current()
	})
	retained := jobs.notices[:0]
	for _, notice := range jobs.notices {
		if notice.home != s.snapshot.Home || notice.profile != s.snapshot.ProfileID {
			notice.lease.Cancel()
			notice.progress, notice.message, notice.failure, notice.reopen = "", "", "", nil
		}
		s.operationNotifications.progress(notice.scope+"-progress", notice.withTitle(notice.progress), "", "", nil)
		var reopen func()
		if notice.reopen != nil {
			lease := notice.lease
			reopen = func() {
				if notice.lease != lease || notice.reopen == nil {
					return
				}
				notice.reopen()
				if notice.lease != lease {
					s.refreshDesktop()
				}
			}
		}
		s.operationNotifications.presentWithErrorAction(notice.scope, &notice.message, &notice.failure, "success", "打开原聊天", reopen)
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
