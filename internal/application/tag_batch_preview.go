package application

import (
	"context"
	"errors"
	"slices"
)

type TagBatchPreviewer interface {
	PreviewTagBatch(context.Context, TagJobScope, []string, string) (TagBatchPreview, error)
}

type TagBatchPreview struct {
	ID    string
	Ready bool
	Items []TagBatchPreviewItem
}

type TagBatchPreviewItem struct {
	SelectionKey, EstimatedTag                   string
	Source, SourceSHA, Remote, Target, TargetSHA string
	MergeMode                                    string
	CommitCount, Ahead                           int
	NewBranch                                    bool
	Error, Worktree                              string
	ConflictFiles                                []string
}

// PreviewTagBatch reads the saved task targets, without contacting Genbu or
// submitting work to the job manager. Only the review fields reach the UI.
func (a *App) PreviewTagBatch(ctx context.Context, scope TagJobScope, keys []string, previousID string) (TagBatchPreview, error) {
	config, err := a.validateTagJobScope(ctx, scope)
	if err != nil {
		return TagBatchPreview{}, err
	}
	task, err := a.gitTagService(config).OpenTagTask(scope.TaskID)
	if err != nil {
		return TagBatchPreview{}, err
	}
	if !tagTaskMatchesScope(task, scope) {
		return TagBatchPreview{}, errors.New("任务已变化，请重新打开预检")
	}
	canonical, err := task.SelectionKeys(keys, false)
	if err != nil {
		return TagBatchPreview{}, err
	}
	if !slices.Equal(canonical, keys) {
		return TagBatchPreview{}, errors.New("预检需要完整且不重复的模块选择")
	}
	plan, err := task.PrepareDesktopBatch(ctx, previousID, keys)
	if err != nil {
		return TagBatchPreview{}, err
	}
	out := TagBatchPreview{ID: plan.ID, Ready: plan.Ready}
	for _, item := range plan.Items {
		p := item.Preview
		out.Items = append(out.Items, TagBatchPreviewItem{
			SelectionKey: item.SelectionKey, EstimatedTag: p.EstimatedTag,
			Source: p.SourceBranch, SourceSHA: p.SourceSHA, Remote: p.Remote, Target: value(p.TargetBranch), TargetSHA: value(p.TargetSHA),
			MergeMode: value(p.MergeMode), CommitCount: len(p.CommitList), Ahead: p.SourceSync.Ahead, NewBranch: !p.SourceSync.RemoteExists,
			Error: item.Error, Worktree: item.Worktree, ConflictFiles: slices.Clone(p.ConflictFiles),
		})
	}
	return out, nil
}
