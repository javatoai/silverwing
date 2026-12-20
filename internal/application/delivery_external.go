package application

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

type TaskDeliveryRequest struct {
	Location        TaskLocation
	UATTagOperation string
	UATReady        bool
	DragonApproval  string
}

func (r TaskDeliveryRequest) Validate() error {
	if (r.UATTagOperation == "") == (r.DragonApproval == "") {
		return errors.New("请指定任务的 Tag 操作 ID 或青龙审批单号")
	}
	if r.UATTagOperation != "" {
		if len(r.UATTagOperation) > 128 || strings.ContainsAny(r.UATTagOperation, " \t\r\n/\\\x00") {
			return errors.New("Tag 操作 ID 不合法")
		}
		return nil
	}
	if r.UATReady {
		return errors.New("--ready 仅适用于 UAT 回执")
	}
	id, err := strconv.ParseInt(r.DragonApproval, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != r.DragonApproval {
		return errors.New("青龙审批 ID 必须是正整数")
	}
	return nil
}

// RecordTaskDelivery accepts only identities. The evidence is read through
// the task profile's platform clients and cannot be supplied by the caller.
func (a *App) RecordTaskDelivery(ctx context.Context, request TaskDeliveryRequest) (TaskProgressResult, error) {
	if err := request.Validate(); err != nil {
		return TaskProgressResult{}, err
	}
	task, err := a.commandTask(ctx, request.Location)
	if err != nil {
		return TaskProgressResult{}, err
	}
	if task.Manifest.LifecycleStatus == domain.TaskArchived {
		return TaskProgressResult{}, errors.New("任务已归档，只能查询")
	}
	if request.UATTagOperation != "" {
		return a.recordExternalUAT(ctx, task, request.UATTagOperation, request.UATReady)
	}
	return a.recordExternalDragon(ctx, task, request.DragonApproval)
}

// The read can finish after the user has changed tasks, accounts or service
// mappings. Pin the scope again under the same lock as the journal write.
func (a *App) saveExternalDelivery(ctx context.Context, task commandTask, verify func(commandTask) error, facts []taskprogress.Change) (TaskProgressResult, error) {
	result := TaskProgressResult{}
	err := a.withCommandTask(ctx, TaskLocation{TaskID: task.Manifest.TaskDirectoryName}, func(live commandTask) error {
		if !task.owner().matches(live) || value(task.config.TaskRoot) != value(live.config.TaskRoot) ||
			task.progressRequirementID() != live.progressRequirementID() {
			return errors.New("核对交付期间任务或关联需求已变化")
		}
		if err := commandruntime.CheckAdmission(ctx); err != nil {
			return err
		}
		if err := verify(live); err != nil {
			return err
		}
		for _, fact := range facts {
			var err error
			result, err = live.recordVerifiedDelivery(ctx, fact)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

func (t commandTask) recordVerifiedDelivery(ctx context.Context, fact taskprogress.Change) (TaskProgressResult, error) {
	// One approval may be first recorded through the desktop and later
	// verified via CLI, or in the reverse order. The platform approval ID is
	// the receipt key for submission regardless of the adapter's wording.
	if fact.Source == "青龙提测" {
		result, err := t.progress(ctx, TaskProgressRequest{Full: true})
		if err != nil {
			return result, err
		}
		index := slices.IndexFunc(result.History, func(entry taskprogress.Entry) bool {
			return entry.RequestID == fact.RequestID && entry.Source == fact.Source && entry.Kind == taskprogress.Delivery
		})
		if index >= 0 {
			old := result.History[index]
			return TaskProgressResult{Task: result.Task, Storage: result.Storage, Recorded: &old, Duplicate: true}, nil
		}
	}
	return t.progress(ctx, TaskProgressRequest{Change: &fact})
}
