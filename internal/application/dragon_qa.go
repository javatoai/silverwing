package application

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/dragon"
	"silverwing-go/internal/storage"
)

var errDragonPreflightStale = errors.New("预检编号无效，或任务、服务、账号及提测参数已变化，请重新预检")

const (
	DragonQASubmitting = "submitting"
	DragonQAUnknown    = "unknown"
	DragonQAApproved   = "approved"
	DragonQAFailed     = "failed"

	DragonQACommentPending = "pending"
	DragonQACommentSynced  = "synced"
	DragonQACommentFailed  = "failed"
	DragonQACommentUnknown = "unknown"
)

type DragonQATask struct {
	TaskID, TaskPath, TaskCreatedAt string
}

type DragonQAService struct {
	ID, Name string
}

type DragonQAServiceOption struct {
	Service     DragonQAService
	Application string
	AppID       string
	Unavailable string
}

const (
	DragonQASupplement = "supplement"
	DragonQAReapply    = "reapply"
)

type DragonQASubmitRequest struct {
	DragonQATask
	RequirementURL string
	Services       []DragonQAService
	Remark         string
	SyncComment    bool
	Followup       string
	AfterApproval  string // The head receipt the caller reviewed.
	OriginApproval string // The receipt being retried. Blank selects the head.
}

type DragonQACandidate struct {
	ApprovalID, ApprovalURL, CreatedAt string
	Apps                               []string
}

type DragonQAServiceChanges struct {
	Added, Removed, Unselected, LegacyCurrentOnly []DragonQAService
	Renamed                                       []DragonQAServiceRename
	ObservedAt                                    time.Time
	Unavailable                                   bool
}

type DragonQAServiceRename struct {
	Before, After DragonQAService
}

type DragonQAState struct {
	TaskID, RequirementURL, Phase, ApprovalID, ApprovalURL string
	CommentStatus, Message, CommentError                   string
	Services                                               []DragonQAService
	ApprovalStatus                                         string                     `json:",omitempty"`
	ApprovalHandlers                                       []string                   `json:",omitempty"`
	ApprovalCheckedAt                                      time.Time                  `json:",omitzero"`
	ServiceChanges                                         DragonQAServiceChanges     `json:"-"`
	Candidates                                             []DragonQACandidate        `json:"-"`
	Options                                                []DragonQAServiceOption    `json:"-"`
	Supplement, Reapply                                    []DragonQAServiceOption    `json:"-"`
	FollowupNotice                                         string                     `json:"-"`
	Previous                                               []DragonQAPreviousApproval `json:"-"`
}

type DragonQAPreviousApproval struct {
	ID, URL, Status, CommentStatus string
	AttemptedAt, CheckedAt         time.Time
	Services                       []DragonQAService
	Handlers                       []string
	Reapply                        []DragonQAServiceOption
}

type DragonQABackend interface {
	DragonQAStatus(context.Context, DragonQATask) (DragonQAState, error)
	SubmitDragonQA(context.Context, DragonQASubmitRequest) (DragonQAState, error)
	RecheckDragonQA(context.Context, DragonQATask, string) (DragonQAState, error)
	RetryDragonQAComment(context.Context, DragonQATask) (DragonQAState, error)
}

type DragonQAApprovalReader interface {
	RefreshDragonQAApproval(context.Context, DragonQATask, string) (DragonQAState, error)
}

type dragonQAClient interface {
	AccountIdentity(context.Context, domain.AppConfig) (string, error)
	Create(context.Context, domain.AppConfig, string, string, []string) (dragon.Approval, error)
	Query(context.Context, domain.AppConfig, string) ([]dragon.Summary, error)
	Detail(context.Context, domain.AppConfig, string) (dragon.Approval, error)
}

type dragonQACommentClient interface {
	ResolveDragonRequirementCommentScope(context.Context, string) (string, error)
	SyncDragonRequirementComment(context.Context, string, string, string, string) (string, error)
	CheckDragonRequirementComment(context.Context, string, string, string, string) (string, error)
}

func (a *App) DragonQAStatus(ctx context.Context, task DragonQATask) (DragonQAState, error) {
	store := a.dragonQAStore(task)
	_, form, err := a.dragonQATaskForm(ctx, task)
	if err != nil {
		return store.receiptWithoutTaskScope(), err
	}
	record, err := store.load()
	if err != nil {
		return DragonQAState{}, err
	}
	if record.Phase != DragonQASubmitting {
		return record.status(form), nil
	}
	unlock, err := store.lock()
	if errors.Is(err, storage.ErrLockBusy) {
		return record.status(form), nil
	}
	if err != nil {
		return DragonQAState{}, err
	}
	defer unlock()
	// If no process owns the lock, a saved submission may have been interrupted.
	record, err = store.load()
	if record.Phase == DragonQASubmitting {
		record.Phase = DragonQAUnknown
		record.Message = "提测提交中断，请先核对审批结果"
	}
	return record.status(form), err
}

func (a *App) SubmitDragonQA(ctx context.Context, request DragonQASubmitRequest) (DragonQAState, error) {
	return a.withDragonQA(ctx, request.DragonQATask, func(cfg domain.AppConfig, form DragonQAState, store dragonQAStore, record dragonQARecord) (DragonQAState, error) {
		return a.submitDragonQA(ctx, request, cfg, form, store, record, "")
	})
}

func (a *App) submitDragonQA(ctx context.Context, request DragonQASubmitRequest, cfg domain.AppConfig, form DragonQAState, store dragonQAStore, record dragonQARecord, expectedAccount string) (DragonQAState, error) {
	followup := request.Followup != "" || request.AfterApproval != "" || request.OriginApproval != ""
	current := record.view(form)
	if followup {
		if record.Phase != DragonQAApproved || request.AfterApproval == "" || record.ApprovalID != request.AfterApproval {
			return current, errors.New("上次审批已变化或提交结果仍待核实，请重新读取")
		}
	} else if record.Phase != "" && record.Phase != DragonQAFailed {
		return current, nil
	}
	link := domain.ParseFeishuWorkItemLink(form.RequirementURL)
	if link == nil {
		return current, errors.New("请先为任务关联有效的飞书项目需求")
	}
	if form.RequirementURL != request.RequirementURL {
		return current, errors.New("任务关联需求已变化，请重新打开提测弹框")
	}
	selected, appIDs, err := dragonQASubmissionServices(form.Options, request.Services)
	if err != nil {
		return current, err
	}
	ctx, err = a.platformIntegrationContext(ctx, cfg, "dragon")
	if err != nil {
		return record.view(form), err
	}
	account, err := a.dragonQAClient.AccountIdentity(ctx, cfg)
	if err != nil {
		return current, err
	}
	if expectedAccount != "" {
		active, err := loadPlatformAccount()
		if err != nil || active.Fingerprint() != expectedAccount {
			return current, errDragonPreflightStale
		}
	}
	previous := record.Prior
	if followup {
		if account != record.Account || form.RequirementURL != record.RequirementURL {
			return current, errors.New("请使用原需求和原青龙账号处理后续提测")
		}
		originID := request.OriginApproval
		if originID == "" {
			originID = request.AfterApproval
		}
		if request.Followup == DragonQASupplement && originID != request.AfterApproval {
			return current, errors.New("请从最新审批发起补充提测")
		}
		record.Prior = slices.Clone(record.Prior)
		origin, index := record.approvalReceipt(originID)
		if origin == nil {
			return current, errors.New("指定审批不属于当前任务的已确认历史")
		}
		approval, err := a.readDragonQAApproval(ctx, cfg, *origin)
		if err != nil {
			return current, err
		}
		choices, reason := record.followupChoices(form, request.Followup, index, approval.Denied)
		if len(choices) == 0 {
			if reason == "" {
				reason = "当前审批和任务范围不支持此次后续提测"
			}
			return current, errors.New(reason)
		}
		for _, service := range selected {
			if !slices.ContainsFunc(choices, func(option DragonQAServiceOption) bool { return option.Service == service }) {
				return current, errors.New("所选服务已不符合后续提测范围，请刷新审批和任务")
			}
		}
		origin.observeApproval(approval)
		prior := record
		prior.Prior = nil
		previous = append(slices.Clone(record.Prior), prior)
	}
	if err := commandruntime.CheckAdmission(ctx); err != nil {
		return record.view(form), err
	}
	original := record
	record = dragonQARecord{
		DragonQAState: DragonQAState{TaskID: form.TaskID, RequirementURL: form.RequirementURL, Services: selected,
			Phase: DragonQASubmitting, Message: "正在提交提测审批…"},
		Account: account, RequirementID: link.WorkItemID, Remark: request.Remark,
		AttemptedAt: time.Now().UTC(), SyncComment: request.SyncComment, TaskServicesAtSubmission: form.Services,
		AppIDs: appIDs, Prior: previous,
	}
	if err := store.save(record); err != nil {
		return current, err
	}
	var approval dragon.Approval
	writeCtx := commandruntime.WithAdmission(ctx, func(requestCtx context.Context) error {
		if err := commandruntime.CheckAdmission(ctx); err != nil {
			return err
		}
		_, active, err := a.dragonQATaskForm(requestCtx, request.DragonQATask)
		if err != nil {
			return err
		}
		if active.RequirementURL != form.RequirementURL || !slices.Equal(active.Options, form.Options) {
			return errors.New("任务或提测应用已变化，请重新确认提测范围")
		}
		return nil
	})
	if err = commandruntime.CheckAdmission(writeCtx); err != nil {
		err = &dragon.CreateError{Err: err}
	} else {
		names := make([]string, 0, len(selected))
		for _, service := range selected {
			names = append(names, service.Name)
		}
		approval, err = a.dragonQAClient.Create(writeCtx, cfg, record.RequirementURL, record.Remark, names)
	}
	if err != nil {
		var createErr *dragon.CreateError
		record.Phase = DragonQAUnknown
		record.ApprovalID = approval.ID
		if errors.As(err, &createErr) {
			if createErr.ApprovalID != "" {
				record.ApprovalID = createErr.ApprovalID
			}
			if !createErr.PossiblyCreated && record.ApprovalID == "" {
				record.Phase = DragonQAFailed
			}
		}
		record.Message = err.Error()
		if followup && record.Phase == DragonQAFailed {
			// A definite pre-submission rejection leaves the original receipt
			// active. An ambiguous write stays active for reconciliation.
			return original.view(form), errors.Join(err, store.save(original))
		}
		return record.view(form), store.save(record)
	}
	return a.finishDragonQA(ctx, store, record, approval)
}

func (a *App) withDragonQA(ctx context.Context, task DragonQATask, run func(domain.AppConfig, DragonQAState, dragonQAStore, dragonQARecord) (DragonQAState, error)) (DragonQAState, error) {
	store := a.dragonQAStore(task)
	unlock, err := store.lock()
	if errors.Is(err, storage.ErrLockBusy) {
		return a.DragonQAStatus(ctx, task)
	}
	if err != nil {
		return DragonQAState{}, err
	}
	defer unlock()
	cfg, form, err := a.dragonQATaskForm(ctx, task)
	if err != nil {
		return store.receiptWithoutTaskScope(), err
	}
	record, err := store.load()
	if err != nil {
		return form, err
	}
	if record.Phase == DragonQASubmitting {
		record.Phase = DragonQAUnknown
		record.Message = "提测提交中断，请先核对审批结果"
	}
	result, err := run(cfg, form, store, record)
	if result.Phase != DragonQAApproved && result.Phase != DragonQAUnknown {
		return result, err
	}
	saved, loadErr := store.load()
	if loadErr == nil && saved.Phase == result.Phase && saved.ApprovalID == result.ApprovalID {
		record = saved
	}
	// The task can change while Dragon or Meego is processing the write.
	// Revalidate its identity before comparing scope, even when an approval is already saved.
	_, current, scopeErr := a.dragonQATaskForm(ctx, task)
	if scopeErr != nil {
		result = record.present(result, DragonQAState{})
		result.ServiceChanges = DragonQAServiceChanges{Unavailable: true}
		return result, err
	}
	return record.present(result, current), err
}

// The receipt is stored by the original task's creation identity and can be
// read even when the current task cannot be verified for an operation.
func (s dragonQAStore) receiptWithoutTaskScope() DragonQAState {
	state := DragonQAState{TaskID: s.taskID}
	if s.taskID != "" && s.task.TaskCreatedAt != "" && s.task.TaskPath != "" {
		if record, err := s.load(); err == nil && record.Phase == DragonQAApproved {
			state = record.present(record.DragonQAState, DragonQAState{})
		}
	}
	state.ServiceChanges = DragonQAServiceChanges{Unavailable: true}
	return state
}

func (a *App) dragonQATaskForm(ctx context.Context, task DragonQATask) (domain.AppConfig, DragonQAState, error) {
	if err := ctx.Err(); err != nil {
		return domain.AppConfig{}, DragonQAState{}, err
	}
	cfg, err := a.Config.LoadForPreview(ctx)
	if err != nil {
		return cfg, DragonQAState{}, err
	}
	observedAt := time.Now()
	manifest, path, err := a.taskInConfig(Action{TaskID: task.TaskID}, cfg)
	if err != nil {
		return cfg, DragonQAState{}, err
	}
	if task.TaskCreatedAt == "" || task.TaskCreatedAt != manifest.CreatedAt || task.TaskPath == "" ||
		!sameTaskContextPath(task.TaskPath, path) || manifest.LifecycleStatus == domain.TaskArchived {
		return cfg, DragonQAState{}, errors.New("提测所属任务已变化，请重新打开")
	}
	form := DragonQAState{
		TaskID: task.TaskID, RequirementURL: manifest.RequirementLink,
		ServiceChanges: DragonQAServiceChanges{ObservedAt: observedAt},
	}
	seen := make(map[string]bool)
	for _, workspace := range manifest.Services {
		id := workspace.GroupServiceID
		if id == "" {
			id = workspace.RepositoryID
		}
		if id != "" && !seen[id] && strings.TrimSpace(workspace.ServiceName) != "" {
			form.Services = append(form.Services, DragonQAService{ID: id, Name: workspace.ServiceName})
			seen[id] = true
		}
	}
	form.Options = dragonQAServiceOptions(form.Services)
	return cfg, form, nil
}
