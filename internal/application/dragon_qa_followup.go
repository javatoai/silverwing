package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/dragon"
	"silverwing-go/internal/snowball/dragonapi"
)

func dragonQAServiceOptions(services []DragonQAService) []DragonQAServiceOption {
	options := make([]DragonQAServiceOption, 0, len(services))
	seen := make(map[string]string, len(services))
	for _, service := range services {
		option := DragonQAServiceOption{Service: service}
		apps, err := dragonapi.ResolveApplications([]string{service.Name})
		if err != nil {
			option.Unavailable = "无匹配的青龙应用"
		} else {
			app := apps[0]
			option.Application, option.AppID = app.Alias, app.AppID
			if first := seen[app.AppID]; first != "" {
				option.Unavailable = "与 " + first + " 对应同一青龙应用"
			} else {
				seen[app.AppID] = service.Name
			}
		}
		options = append(options, option)
	}
	return options
}

func dragonQASubmissionServices(available []DragonQAServiceOption, selected []DragonQAService) ([]DragonQAService, []string, error) {
	if len(selected) == 0 {
		return nil, nil, errors.New("请至少选择一个可提测服务")
	}
	byID := make(map[string]DragonQAServiceOption, len(available))
	for _, option := range available {
		byID[option.Service.ID] = option
	}
	services := make([]DragonQAService, 0, len(selected))
	appIDs := make([]string, 0, len(selected))
	seen := make(map[string]bool, len(selected))
	for _, service := range selected {
		option, ok := byID[service.ID]
		if !ok || option.Service != service {
			return nil, nil, errors.New("提测服务已变化，请重新打开提测弹框")
		}
		if option.AppID == "" {
			return nil, nil, fmt.Errorf("%s 无匹配的青龙应用，请调整提测选择", service.Name)
		}
		if !seen[option.AppID] {
			services, appIDs = append(services, service), append(appIDs, option.AppID)
			seen[option.AppID] = true
		}
	}
	return services, appIDs, nil
}

func (r dragonQARecord) applicationIDs() ([]string, error) {
	if len(r.AppIDs) != 0 {
		return r.AppIDs, nil
	}
	_, ids, err := dragonQASubmissionServices(dragonQAServiceOptions(r.Services), r.Services)
	return ids, err
}

// approvalReceipt locates a confirmed receipt within the current task's chain.
// The head follows all stored history entries.
func (r *dragonQARecord) approvalReceipt(id string) (*dragonQARecord, int) {
	if id == "" {
		return nil, -1
	}
	if r.Phase == DragonQAApproved && id == r.ApprovalID {
		return r, len(r.Prior)
	}
	for i := range r.Prior {
		if r.Prior[i].ApprovalID == id {
			return &r.Prior[i], i
		}
	}
	return nil, -1
}

func (r dragonQARecord) followupChoices(form DragonQAState, mode string, index int, denied bool) ([]DragonQAServiceOption, string) {
	if r.Phase != DragonQAApproved {
		return nil, "最新提测结果待核实，请先核查审批"
	}
	if r.RequirementURL == "" || r.RequirementURL != form.RequirementURL {
		return nil, "任务关联需求已变化，请核对原提测回执"
	}
	switch mode {
	case DragonQAReapply:
		if !denied {
			return nil, "青龙尚未确认指定审批被驳回"
		}
		if index < 0 || index > len(r.Prior) {
			return nil, "无法定位要重新提测的审批"
		}
		chain := append(slices.Clone(r.Prior), r)
		apps, err := chain[index].applicationIDs()
		if err != nil {
			return nil, "无法核对指定审批的应用，暂不能重新提测"
		}
		covered := make(map[string]bool)
		for _, later := range chain[index+1:] {
			ids, err := later.applicationIDs()
			if err != nil {
				return nil, "无法核对后续审批已覆盖的应用"
			}
			for _, id := range ids {
				covered[id] = true
			}
		}
		return dragonQAEligibleOptions(form.Options, func(option DragonQAServiceOption) bool {
			return slices.Contains(apps, option.AppID) && !covered[option.AppID]
		}), ""
	case DragonQASupplement:
		if denied {
			return nil, "上次审批已驳回，请先修正并重新提测"
		}
		original := r.TaskServicesAtSubmission
		if len(r.Prior) > 0 {
			original = r.Prior[0].TaskServicesAtSubmission
		}
		if len(original) == 0 {
			return nil, "旧回执缺少提交时的任务服务清单，无法确认新增范围"
		}
		originalIDs, submittedApps := make(map[string]bool, len(original)), make(map[string]bool)
		for _, service := range original {
			originalIDs[service.ID] = true
		}
		for _, previous := range append(slices.Clone(r.Prior), r) {
			ids, err := previous.applicationIDs()
			if err != nil {
				return nil, "无法核对历史提测的应用，暂不能补充"
			}
			for _, id := range ids {
				submittedApps[id] = true
			}
		}
		return dragonQAEligibleOptions(form.Options, func(option DragonQAServiceOption) bool {
			return !originalIDs[option.Service.ID] && !submittedApps[option.AppID]
		}), ""
	default:
		return nil, "无法识别后续提测类型"
	}
}

func dragonQAEligibleOptions(options []DragonQAServiceOption, allow func(DragonQAServiceOption) bool) []DragonQAServiceOption {
	var eligible []DragonQAServiceOption
	for _, option := range options {
		if option.Unavailable == "" && option.AppID != "" && allow(option) {
			eligible = append(eligible, option)
		}
	}
	return eligible
}

func (r *dragonQARecord) observeApproval(approval dragon.Approval) {
	r.ApprovalStatus, r.ApprovalHandlers = approval.Status, slices.Clone(approval.Handlers)
	r.ApprovalDenied, r.ApprovalCheckedAt = approval.Denied, time.Now().UTC()
}

func (a *App) RefreshDragonQAApproval(ctx context.Context, task DragonQATask, id string) (DragonQAState, error) {
	return a.withDragonQA(ctx, task, func(cfg domain.AppConfig, form DragonQAState, store dragonQAStore, record dragonQARecord) (DragonQAState, error) {
		current := record.view(form)
		receipt, _ := record.approvalReceipt(id)
		if receipt == nil || form.RequirementURL != receipt.RequirementURL {
			return current, errors.New("无法确认指定审批与此任务的关联")
		}
		ctx, err := a.platformIntegrationContext(ctx, cfg, "dragon")
		if err != nil {
			return current, err
		}
		approval, err := a.readDragonQAApproval(ctx, cfg, *receipt)
		if err != nil {
			return current, err
		}
		_, active, err := a.dragonQATaskForm(ctx, task)
		if err != nil || active.RequirementURL != record.RequirementURL {
			return current, errors.New("任务关联需求已变化，请重新读取提测状态")
		}
		// While reconciling a crash, withDragonQA projects submitting to
		// unknown. Updating a historical read must preserve that hold.
		receipt.observeApproval(approval)
		if err := store.save(record); err != nil {
			return current, err
		}
		return record.view(active), nil
	})
}

func (a *App) readDragonQAApproval(ctx context.Context, cfg domain.AppConfig, record dragonQARecord) (dragon.Approval, error) {
	if err := a.checkDragonQAAccount(ctx, cfg, record.Account); err != nil {
		return dragon.Approval{}, err
	}
	approval, err := a.dragonQADetail(ctx, cfg, record.ApprovalID)
	if err != nil {
		return approval, err
	}
	if approval.ID != record.ApprovalID || approval.URL != record.ApprovalURL ||
		!record.matchesApproval(approval) || !record.matchesApplications(approval) {
		return dragon.Approval{}, errors.New("查询到的审批编号、需求或提测应用与任务回执不一致")
	}
	if err := a.checkDragonQAAccount(ctx, cfg, record.Account); err != nil {
		return dragon.Approval{}, err
	}
	return approval, nil
}

func (r dragonQARecord) matchesApplications(approval dragon.Approval) bool {
	expected, err := r.applicationIDs()
	if err != nil {
		return false
	}
	apps, err := dragonapi.ResolveApplications(approval.Apps)
	if err != nil || len(apps) != len(expected) {
		return false
	}
	for _, app := range apps {
		if !slices.Contains(expected, app.AppID) {
			return false
		}
	}
	return true
}
