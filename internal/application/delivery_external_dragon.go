package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/dragon"
	"silverwing-go/internal/snowball/dragonapi"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/taskprogress"
)

func (a *App) recordExternalDragon(ctx context.Context, task commandTask, id string) (TaskProgressResult, error) {
	link := domain.ParseFeishuWorkItemLink(task.Manifest.RequirementLink)
	if link == nil {
		return TaskProgressResult{}, errors.New("请先为任务关联有效的飞书项目需求")
	}
	// Task locks alone cannot serialize two tasks claiming the same approval.
	// Read under this narrow lock so a slower, older response cannot land last.
	var unlock func()
	if err := waitForTaskLock(ctx, func() error {
		var err error
		unlock, err = storage.AcquireLock(filepath.Join(a.Paths.Locks, "dragon-delivery-"+id+".lock"))
		return err
	}); err != nil {
		return TaskProgressResult{}, err
	}
	defer unlock()
	ctx, err := a.platformIntegrationContext(ctx, task.config, "dragon")
	if err != nil {
		return TaskProgressResult{}, err
	}
	account, err := a.dragonQAClient.AccountIdentity(ctx, task.config)
	if err != nil {
		return TaskProgressResult{}, err
	}
	// Query uses the bound account's own approvals. Details can be visible
	// to other accounts too, so the detail result alone is insufficient.
	rows, err := a.dragonQAClient.Query(ctx, task.config, link.WorkItemID)
	if err != nil {
		return TaskProgressResult{}, err
	}
	rowIndex := slices.IndexFunc(rows, func(row dragon.Summary) bool { return row.ID == id })
	if rowIndex < 0 {
		return TaskProgressResult{}, errors.New("当前 Dragon 账号的本需求审批中未找到该审批单")
	}
	approval, err := a.dragonQADetail(ctx, task.config, id)
	if err != nil {
		return TaskProgressResult{}, err
	}
	apps, err := externalDragonReceipt(task, id, approval)
	if err != nil {
		return TaskProgressResult{}, err
	}
	submitted := deliveryFact("青龙提测", fmt.Sprintf("已提交 · 审批单 %s · %s · %s", id, strings.Join(apps, "、"), approval.URL), id)
	facts := []taskprogress.Change{submitted}
	state := strings.Join(strings.Fields(commandruntime.Redact(task.config, approval.Status)), " ")
	if state != "" && state != "未知" && utf8.RuneCountInString(state) <= 128 {
		facts = append(facts, deliveryFact("青龙审批状态", fmt.Sprintf("审批单 %s · %s", id, state), id, state))
	}
	return a.saveExternalDelivery(ctx, task, func(live commandTask) error {
		if err := a.checkDragonQAAccount(ctx, live.config, account); err != nil {
			return err
		}
		if _, err := externalDragonReceipt(live, id, approval); err != nil {
			return err
		}
		if err := a.pinDragonDelivery(ctx, live, account, rows[rowIndex], approval); err != nil {
			return err
		}
		if len(facts) > 1 {
			return identifyDragonTransition(ctx, live, id, &facts[1])
		}
		return nil
	}, facts)
}

// Bind only an unambiguous, verified platform receipt. Keep the identity
// digest separate from the desktop submission state: importing a delivery
// must never make a new application or a retry eligible for submission.
func (a *App) pinDragonDelivery(ctx context.Context, t commandTask, account string, row dragon.Summary, approval dragon.Approval) error {
	m := t.Manifest
	path := filepath.Join(a.Paths.Home, "dragon-qa", "delivery", approval.ID+".owner")
	link := domain.ParseFeishuWorkItemLink(m.RequirementLink)
	if link == nil {
		return errors.New("无法核对青龙审批关联的需求")
	}
	owner := deliveryID("青龙审批归属", m.TaskDirectoryName, m.CreatedAt, link.Space, link.Kind, link.WorkItemID)
	pinned := false
	if data, err := os.ReadFile(path); err == nil {
		if string(data) != owner {
			return errors.New("该青龙审批已关联其他任务或原归属不可核对，请检查原任务进展")
		}
		pinned = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	confirmed, err := a.confirmDragonArchiveOwner(ctx, t, account, *link, row, approval)
	if err != nil {
		return err
	}
	if pinned {
		return nil
	}
	if !confirmed {
		scan, err := a.Manifests.Scan(value(t.config.TaskRoot))
		if err != nil {
			return err
		}
		found := false
		for _, entry := range scan.Current {
			candidate := commandTask{ManifestEntry: entry, config: t.config}
			if t.owner().matches(candidate) {
				found = true
				continue
			}
			if candidate.progressRequirementID() == link.WorkItemID {
				if _, err := externalDragonReceipt(candidate, approval.ID, approval); err == nil {
					return errors.New("同一需求和提测应用匹配多个任务，无法确认该青龙审批的唯一归属，未补记")
				}
			}
		}
		if !found {
			return errors.New("任务清单已变化，请重新核对青龙审批归属")
		}
		if len(scan.Failures)+len(scan.UnsupportedPaths) != 0 {
			return errors.New("任务清单读取不完整，暂时无法确认该青龙审批的唯一归属")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return storage.WriteFileAtomic(path, []byte(owner), 0600)
}

// Collapse repeated observations of one state while retaining A → B → A.
// The prior entry ID is stable across retries, unlike the local clock.
func identifyDragonTransition(ctx context.Context, task commandTask, id string, fact *taskprogress.Change) error {
	result, err := task.progress(ctx, TaskProgressRequest{Full: true})
	if err != nil {
		return err
	}
	for _, previous := range slices.Backward(result.History) {
		if previous.Kind != taskprogress.Delivery || previous.Source != fact.Source ||
			!strings.HasPrefix(previous.Text, "审批单 "+id+" · ") {
			continue
		}
		if previous.Text == fact.Text {
			fact.RequestID = previous.RequestID
		} else {
			fact.RequestID = deliveryID(fact.Source, fact.RequestID, previous.ID)
		}
		break
	}
	return nil
}

func externalDragonReceipt(t commandTask, id string, approval dragon.Approval) ([]string, error) {
	expected := domain.ParseFeishuWorkItemLink(t.Manifest.RequirementLink)
	linked := domain.ParseFeishuWorkItemLink(approval.Meego)
	linkMatches := expected != nil && (strings.TrimSpace(approval.Meego) == expected.WorkItemID ||
		(linked != nil && linked.Space == expected.Space && linked.Kind == expected.Kind && linked.WorkItemID == expected.WorkItemID))
	if approval.ID != id || !linkMatches ||
		approval.URL != strings.TrimRight(dragonapi.DefaultDragonURL, "/")+"/#/workorder/detail/"+id {
		return nil, errors.New("青龙审批单与当前任务的飞书需求或审批编号不匹配")
	}
	if _, err := deliveryTimeAtOrAfter(approval.CreatedAt, t.Manifest.CreatedAt); err != nil {
		return nil, errors.New("青龙审批单早于任务或创建时间无法核对")
	}
	selected, err := dragonapi.ResolveApplications(approval.Apps)
	if err != nil {
		return nil, errors.New("审批单的提测应用缺失、重复或无法识别")
	}
	allowed := make(map[string]bool)
	for _, w := range t.Manifest.Services {
		names := []string{w.ServiceName}
		if service, err := t.config.Service(w.GroupServiceID); err == nil && service.RepositoryID == w.RepositoryID {
			names = append(names, service.DisplayName)
		}
		for _, name := range names {
			if apps, err := dragonapi.ResolveApplications([]string{name}); err == nil {
				allowed[apps[0].AppID] = true
			}
		}
	}
	names := make([]string, 0, len(selected))
	for _, app := range selected {
		if !allowed[app.AppID] {
			return nil, errors.New("审批单包含当前任务未关联的青龙应用")
		}
		names = append(names, app.Alias)
	}
	slices.Sort(names)
	return names, nil
}
