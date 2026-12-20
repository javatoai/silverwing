package delivery

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"silverwing-go/internal/domain"
)

// ApprovedTagBatch lets the desktop queue schedule independent repositories
// concurrently without re-planning a merge or dropping the approved Git pins.
type ApprovedTagBatch struct {
	*TagTask
	plan    TagBatchPreflight
	keys    []string
	reports []TagOperationReport
}

func (t *TagTask) ApprovedBatch(ctx context.Context, id string, keys []string) (*ApprovedTagBatch, error) {
	canonical, err := t.SelectionKeys(keys, false)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(canonical, keys) {
		return nil, errors.New("服务选择已变化，请重新预检")
	}
	plan, err := t.loadTagPlan(ctx, id, keys, false)
	if err != nil {
		return nil, err
	}
	if !plan.Ready {
		return nil, errors.New("预检未全部通过，请处理原因并复检")
	}
	return &ApprovedTagBatch{TagTask: t, plan: plan, keys: slices.Clone(keys)}, nil
}

func (b *ApprovedTagBatch) Plan(ctx context.Context, key, operationID, batchID string) (TagTaskItem, error) {
	i := slices.Index(b.keys, key)
	if i < 0 || operationID != "" || batchID != b.plan.ID {
		return TagTaskItem{}, errors.New("构建请求与预检范围不一致")
	}
	item, err := b.TagTask.Plan(ctx, key, "", batchID)
	if err != nil {
		return TagTaskItem{}, err
	}
	if item.planFailure != nil {
		return TagTaskItem{}, item.planFailure
	}
	item.Operation, err = b.approvedTagOperation(b.plan, b.plan.Items[i])
	if err != nil {
		return TagTaskItem{}, err
	}
	b.applyQueueConstraints(&item, i)
	return item, nil
}

func (b *ApprovedTagBatch) applyQueueConstraints(item *TagTaskItem, i int) {
	approved := b.plan.Items[i]
	// Use the verified Git endpoints in addition to the legacy queue keys.
	// Relative URLs in different clones can name the same remote.
	item.Resources = appendUnique(item.Resources, "tag-remote:"+approved.Pins.RemoteKey)
	item.DependsOn = slices.Clone(approved.DependsOn)
	// Keep same-namespace numbering in preview order, even if another
	// job occupies a predecessor's other resources. Only real branch
	// dependencies need a successful predecessor in runApprovedTag.
	for _, earlier := range approved.tagNamespace(b.plan.Items) {
		if earlier.OperationID == approved.OperationID {
			break
		}
		item.DependsOn = appendUnique(item.DependsOn, earlier.OperationID)
	}
}

// Begin is called once, under the task lease, before releasing any queued work.
func (b *ApprovedTagBatch) Begin(ctx context.Context) error {
	current, err := b.loadTagPlan(ctx, b.plan.ID, b.keys, false)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, b.plan) {
		return errors.New("预检内容已变化，请重新预检")
	}
	b.reports, err = b.startApprovedBatch(ctx, current)
	return err
}

func (b *ApprovedTagBatch) Run(ctx context.Context, kind string, item TagTaskItem, progress func(TagProgress)) (domain.TagOperation, *TagWorkspaceCheckReport, error) {
	i := slices.Index(b.keys, item.SelectionKey)
	if kind != "tag.build" || i < 0 || len(b.reports) != len(b.keys) || b.plan.Items[i].OperationID != item.Operation.OperationID {
		return domain.TagOperation{}, nil, errors.New("构建任务未通过批次预检")
	}
	service := *b.service
	service.lockedTask, service.progress = b.task.directory, progress
	t := TagTask{service: &service, task: b.task}
	op := b.reports[i].Operation
	err := t.runApprovedTag(ctx, b.plan, b.plan.Items[i], &op, false)
	return op, nil, err
}
