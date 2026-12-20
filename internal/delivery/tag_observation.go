package delivery

import (
	"context"
	"errors"
	"fmt"

	"silverwing-go/internal/domain"
)

type TagPushStatus struct {
	State string `json:"state"`
	SHA   string `json:"sha,omitempty"`
	Error string `json:"error,omitempty"`
}

type TagObservation struct {
	TagOperationReport
	Git TagPushStatus `json:"git"`
}

func (t *TagTask) Preflight(ctx context.Context, selection string) (TagPreflight, error) {
	return t.service.preflightTask(ctx, t.task, selection)
}

// ObserveGit checks the remote ref without changing stored pipeline history.
func (t *TagTask) ObserveGit(ctx context.Context, operationID string) (TagObservation, error) {
	operation, err := t.service.store.load(t.task.directory, operationID)
	if err != nil {
		return TagObservation{}, err
	}
	operation.GenbuStatus = initialGenbuStatus()
	return TagObservation{
		TagOperationReport: operationReport(operation, t.task.manifest.TaskDirectoryName),
		Git:                t.PushStatus(ctx, operation),
	}, ctx.Err()
}

// CheckLiveTagBuild requires this query's result even if another reader won
// the cache update. Cached success alone cannot authorize sending a notice.
func (s *Service) CheckLiveTagBuild(ctx context.Context, taskFolder string, expected domain.TagOperation) error {
	task, err := s.resolveTask(taskFolder)
	if err != nil {
		return err
	}
	var observed domain.GenbuTagProbeStatus
	current, err := s.probeOperation(ctx, task, expected.OperationID, &observed)
	if err != nil {
		return err
	}
	if current.State != domain.TagOperationSuccess || current.GroupServiceID != expected.GroupServiceID ||
		value(current.Tag) != value(expected.Tag) {
		return errors.New("核对编译期间 Tag 记录已变化，请重试通知")
	}
	if observed.Build != domain.GenbuSuccess || observed.NotFound || observed.FailureReason != nil {
		return errors.New("本批次的 Genbu 编译尚未全部成功，请刷新构建状态")
	}
	return nil
}

func (t *TagTask) PushStatus(ctx context.Context, operation domain.TagOperation) TagPushStatus {
	if value(operation.Tag) == "" {
		return TagPushStatus{State: "NOT_CREATED"}
	}
	sha, err := t.remoteTagCommit(ctx, operation)
	if err != nil {
		return TagPushStatus{State: "UNKNOWN", Error: err.Error()}
	}
	if sha == "" {
		return TagPushStatus{State: "NOT_PUSHED"}
	}
	expected := value(operation.TargetSHA)
	if operation.TagMode == domain.TagBuildCurrentBranch {
		expected = value(operation.SourceSHA)
	}
	if sha != expected {
		return TagPushStatus{State: "MISMATCH", SHA: sha, Error: fmt.Sprintf("远端 Tag 指向 %s，记录提交为 %s", sha, expected)}
	}
	return TagPushStatus{State: "PUSHED", SHA: sha}
}

func (t *TagTask) remoteTagCommit(ctx context.Context, operation domain.TagOperation) (string, error) {
	target, err := domain.ResolveHistoricalTagTarget(t.task.config, t.task.manifest, operation)
	if err != nil {
		return "", err
	}
	validated, err := t.service.validateForMutation(ctx, t.task, target.Workspace)
	if err != nil {
		return "", err
	}
	return t.service.remoteTagSHA(ctx, validated.repository, target.Remote, value(operation.Tag))
}
