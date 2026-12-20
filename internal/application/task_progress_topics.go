package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"silverwing-go/internal/storage"
	"silverwing-go/internal/taskprogress"
)

// ProgressOrganization comes from a reviewed full snapshot. The summary
// revision alone cannot guard this import: logs do not advance it.
type ProgressOrganization struct {
	Task          string                        `json:"task"`
	CreatedAt     string                        `json:"created_at"`
	JournalSHA256 string                        `json:"journal_sha256"`
	Topics        map[string]taskprogress.Topic `json:"topics"`
}

type indexedTopic struct {
	Digest string `json:"entry_sha256"`
	taskprogress.Topic
}

type progressIndex struct {
	Version int                     `json:"version"`
	TaskKey string                  `json:"task_key"`
	Entries map[string]indexedTopic `json:"entries"`
}

func progressDigest(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func indexTopic(e taskprogress.Entry, topic taskprogress.Topic) indexedTopic {
	// SupersededBy is a read projection. Corrections never change the original.
	e.SupersededBy = ""
	data, _ := json.Marshal(e)
	return indexedTopic{progressDigest(data), topic}
}

func (t commandTask) progressIndexPath() string {
	root := filepath.Clean(t.Path)
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	key := progressDigest([]byte(root + "\x00" + t.Manifest.CreatedAt))
	return filepath.Join(t.profileHome, "progress-topics", key+".json")
}

func (t commandTask) loadProgressIndex() (progressIndex, error) {
	path := t.progressIndexPath()
	var idx progressIndex
	if !filepath.IsAbs(t.profileHome) {
		return idx, errors.New("无法确定任务进展主题目录")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return progressIndex{1, filepath.Base(path), make(map[string]indexedTopic)}, nil
	}
	if err != nil {
		return idx, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if !utf8.Valid(data) || dec.Decode(&idx) != nil || dec.Decode(new(any)) != io.EOF || idx.Version != 1 || idx.Entries == nil || idx.TaskKey != filepath.Base(path) {
		return idx, errors.New("任务进展主题索引异常，已保留原文件")
	}
	return idx, nil
}

func (t commandTask) progressTopics(j taskprogress.Journal) (map[string]taskprogress.Topic, string) {
	if len(j.Entries) == 0 || t.profileHome == "" {
		return nil, ""
	}
	idx, err := t.loadProgressIndex()
	if err != nil {
		return nil, fmt.Sprintf("无法读取短主题，可在全部记录查看原文。%v", err)
	}
	if len(idx.Entries) == 0 {
		return nil, ""
	}
	topics := make(map[string]taskprogress.Topic, len(idx.Entries))
	var stale []string
	for _, e := range j.Entries {
		item, ok := idx.Entries[e.ID]
		if !ok {
			continue
		}
		if item.Topic.Validate() != nil || item.Digest != indexTopic(e, item.Topic).Digest {
			stale = append(stale, e.ID)
			continue
		}
		topics[e.ID] = item.Topic
	}
	if len(stale) > 0 {
		return topics, fmt.Sprintf("有 %d 条主题需重新核对，可在全部记录查看原文。记录 ID %s", len(stale), strings.Join(stale[:min(3, len(stale))], "、"))
	}
	return topics, ""
}

func visibleTopics(topics map[string]taskprogress.Topic, groups ...[]taskprogress.Entry) map[string]taskprogress.Topic {
	if len(topics) == 0 {
		return nil
	}
	visible := make(map[string]taskprogress.Topic)
	for _, entries := range groups {
		for _, e := range entries {
			if topic, ok := topics[e.ID]; ok {
				visible[e.ID] = topic
			}
		}
	}
	return visible
}

func (t commandTask) writeProgressIndex(ctx context.Context, idx progressIndex) error {
	path := t.progressIndexPath()
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return storage.WriteFileAtomic(path, append(data, '\n'), 0600)
}

// Commit the topic first, under the same task lock. Readers only use a topic
// when BOTH its random entry ID and content digest match the durable journal.
// A failed journal write therefore cannot display a phantom event.
func (t commandTask) saveProgressTopic(ctx context.Context, e taskprogress.Entry, topic taskprogress.Topic, duplicate bool) error {
	idx, err := t.loadProgressIndex()
	if err != nil {
		return err
	}
	if topic.Historical || topic.Highlight != "" && (e.Kind == taskprogress.Decision || e.Kind == taskprogress.Plan || e.Kind == taskprogress.Blocker || e.Kind == taskprogress.Discussion) {
		return errors.New("请将决策、讨论、卡点和待办与结论分开记录")
	}
	item := indexTopic(e, topic)
	if duplicate {
		if idx.Entries[e.ID] != item {
			return fmt.Errorf("已有记录 %s 的主题或时间不同，请核对原记录后再整理", e.ID)
		}
		return nil
	}
	idx.Entries[e.ID] = item
	return t.writeProgressIndex(ctx, idx)
}

func (t commandTask) organizeProgress(ctx context.Context, j taskprogress.Journal, baseline []byte, input ProgressOrganization) (TaskProgressResult, error) {
	out := TaskProgressResult{Task: t.Manifest.TaskDirectoryName, Storage: "local"}
	if input.Task != out.Task || input.CreatedAt != t.Manifest.CreatedAt || input.JournalSHA256 != progressDigest(baseline) {
		return out, errors.New("任务或进展原文已变化，请重新读取 show --full --json 并核对主题")
	}
	if len(input.Topics) == 0 {
		return out, errors.New("没有需要整理的主题")
	}
	idx, err := t.loadProgressIndex()
	if err != nil {
		return out, err
	}
	for _, e := range j.Entries {
		topic, ok := input.Topics[e.ID]
		if !ok {
			continue
		}
		if err := topic.Validate(); err != nil {
			return out, fmt.Errorf("记录 %s 的主题不合法：%w", e.ID, err)
		}
		if topic.Title == "" {
			return out, fmt.Errorf("记录 %s 缺少短主题", e.ID)
		}
		idx.Entries[e.ID] = indexTopic(e, topic)
		out.Organized++
	}
	if out.Organized != len(input.Topics) {
		return TaskProgressResult{}, errors.New("整理文件包含不属于该任务的记录 ID，未写入")
	}
	if err := t.writeProgressIndex(ctx, idx); err != nil {
		return TaskProgressResult{}, err
	}
	return out, nil
}
