package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

type TaskProgressRequest struct {
	Location   TaskLocation
	Change     *taskprogress.Change
	Topic      taskprogress.Topic
	Organize   *ProgressOrganization
	Query      *taskprogress.Query
	IfRevision string
	Full       bool
}

type TaskProgressResult struct {
	Task          string              `json:"task"`
	Storage       string              `json:"storage"`
	Notice        string              `json:"notice,omitempty"`
	Recorded      *taskprogress.Entry `json:"recorded,omitempty"`
	Topic         *taskprogress.Topic `json:"topic,omitempty"`
	Organized     int                 `json:"organized,omitempty"`
	JournalSHA256 string              `json:"journal_sha256,omitempty"`
	CreatedAt     string              `json:"created_at,omitempty"`
	Duplicate     bool                `json:"duplicate,omitempty"`
	Revision      string              `json:"revision,omitempty"`
	*taskprogress.View
	*taskprogress.SearchResult
}

// TaskProgressTarget pins the task selected by the desktop, including when
// its directory name is reused or the active workspace changes.
type TaskProgressTarget struct {
	TaskID, Path, CreatedAt, Requirement string
}

func (a *App) ReadTaskProgress(ctx context.Context, target TaskProgressTarget) (TaskProgressResult, error) {
	t, err := a.commandTask(ctx, TaskLocation{TaskID: target.TaskID})
	if err != nil {
		return TaskProgressResult{}, err
	}
	return t.readProgressFor(ctx, target)
}

func (t commandTask) readProgressFor(ctx context.Context, target TaskProgressTarget) (TaskProgressResult, error) {
	if target.TaskID != t.Manifest.TaskDirectoryName || !sameTaskContextPath(target.Path, t.Path) ||
		target.CreatedAt != t.Manifest.CreatedAt || target.Requirement != t.Manifest.RequirementLink {
		return TaskProgressResult{}, errors.New("任务已变化，请重新选择任务")
	}
	return t.progress(ctx, TaskProgressRequest{Full: true})
}

func (a *App) TaskProgress(ctx context.Context, req TaskProgressRequest) (result TaskProgressResult, err error) {
	if req.Organize != nil {
		if req.Change != nil || req.Query != nil || req.IfRevision != "" || req.Topic != (taskprogress.Topic{}) {
			return result, errors.New("整理主题不能同时修改或检索任务进展")
		}
		err = a.withLockedTask(ctx, req.Location, func(t commandTask) error {
			var e error
			result, e = t.progress(ctx, req)
			return e
		})
		return result, err
	}
	if err := req.Topic.Validate(); err != nil {
		return result, err
	}
	if req.Change == nil && req.Topic != (taskprogress.Topic{}) {
		return result, errors.New("主题需要随进展写入")
	}
	if req.IfRevision != "" && (req.Change == nil || req.Change.Kind != taskprogress.Update) {
		return result, errors.New("--if-revision 仅适用于更新任务摘要")
	}
	if req.Query != nil && req.Change != nil {
		return result, errors.New("不能在检索任务进展时修改记录")
	}
	if req.Change == nil {
		t, err := a.commandTask(ctx, req.Location)
		if err != nil {
			return result, err
		}
		return t.progress(ctx, req)
	}
	if req.Change.Kind == taskprogress.Delivery {
		return result, errors.New("交付记录仅由已确认的操作生成")
	}
	if err := req.Change.Validate(); err != nil {
		return result, err
	}
	err = a.withCommandTask(ctx, req.Location, func(t commandTask) error {
		var e error
		result, e = t.progress(ctx, req)
		return e
	})
	if err != nil {
		return TaskProgressResult{}, err
	}
	return result, nil
}

func decodeTaskJournal(data []byte) (taskprogress.Journal, error) {
	var j taskprogress.Journal
	if !utf8.Valid(data) {
		return j, errors.New("文件不是 UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&j); err != nil {
		return j, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return j, errors.New("进展文件包含多余内容")
	}
	return j, nil
}

func (t commandTask) progress(ctx context.Context, req TaskProgressRequest) (TaskProgressResult, error) {
	out := TaskProgressResult{Task: t.Manifest.TaskDirectoryName, Storage: "local"}
	baseline, err := documents.ReadTaskProgress(t.Path)
	if err != nil {
		return out, err
	}
	var journals []taskprogress.Journal
	if baseline != nil {
		j, err := decodeTaskJournal(baseline)
		if err != nil {
			return out, fmt.Errorf("读取任务进展失败，已保留 %s：%w", filepath.Join(t.Path, documents.TaskProgressFile), err)
		}
		journals = append(journals, j)
	}
	journal, err := taskprogress.Merge(t.progressRequirementID(), journals...)
	if err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if req.Organize != nil {
		return t.organizeProgress(ctx, journal, baseline, *req.Organize)
	}
	if req.Change == nil {
		topics, notice := t.progressTopics(journal)
		out.Notice = notice
		if req.Query != nil {
			page, err := journal.SearchWithTopics(*req.Query, topics)
			if err != nil {
				return out, err
			}
			out.SearchResult = &page
			return out, nil
		}
		view := journal.Snapshot(req.Full)
		if req.Full {
			out.JournalSHA256 = progressDigest(baseline)
			out.CreatedAt = t.Manifest.CreatedAt
			view.Topics = topics
		} else {
			view.Topics = visibleTopics(topics, view.Plans, view.Blockers, view.Recent)
		}
		out.Revision = journal.Revision()
		out.View = &view
		return out, nil
	}
	// An exact replay still gets its original receipt if another writer
	// advanced the summary after the original write. No stale write is saved.
	stale := req.IfRevision != "" && req.IfRevision != journal.Revision()
	event, duplicate, err := journal.Record(*req.Change, time.Now())
	if err != nil {
		return out, err
	}
	if stale && !duplicate {
		return out, errors.New("任务摘要已被其他会话更新，请运行 sw task progress show --json 核对最新内容后再决定是否更新")
	}
	if req.Change.Kind == taskprogress.Update {
		out.Revision = journal.Revision()
	}
	out.Recorded, out.Duplicate = &event, duplicate
	if req.Topic != (taskprogress.Topic{}) {
		if err := t.saveProgressTopic(ctx, event, req.Topic, duplicate); err != nil {
			return out, err
		}
		out.Topic = &req.Topic
	}
	if duplicate {
		return out, nil
	}
	data, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return out, err
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if err := documents.SaveTaskProgress(t.Path, baseline, append(data, '\n')); err != nil {
		return out, fmt.Errorf("保存任务进展失败：%w", err)
	}
	return out, nil
}

func (t commandTask) progressRequirementID() string {
	if link := domain.ParseFeishuWorkItemLink(t.Manifest.RequirementLink); link != nil {
		return link.WorkItemID
	}
	return value(t.Manifest.RequirementID)
}
