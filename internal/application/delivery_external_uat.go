package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
	"silverwing-go/internal/taskprogress"
)

type externalUATDeliveryTarget struct {
	Operation, OperationCreated, Tag                string
	ServiceID, RepositoryID, ModuleID, GenbuService string
	Branch, Workspace, SourceSHA, TargetSHA         string
}

type externalUATDeliveryReader interface {
	QueryTag(context.Context, genbuapi.QueryTagRequest) (genbuapi.TagStatus, error)
	PreviewUATPodOperation(context.Context, genbuapi.UATPodOperationRequest) (genbuapi.UATPodOperationResult, error)
	QueryServicePods(context.Context, genbuapi.ServicePodsRequest) (genbuapi.PodSnapshot, error)
}

func externalUATTarget(t commandTask, operation string) (externalUATDeliveryTarget, error) {
	op, err := delivery.ReadTagHistoryOperation(t.Path, operation)
	if err != nil {
		return externalUATDeliveryTarget{}, err
	}
	if op.State != domain.TagOperationSuccess || strings.TrimSpace(value(op.Tag)) == "" {
		return externalUATDeliveryTarget{}, errors.New("只能核对本任务中已有推送回执的 Tag")
	}
	if _, err := deliveryTimeAtOrAfter(op.CreatedAt, t.Manifest.CreatedAt); err != nil {
		return externalUATDeliveryTarget{}, errors.New("Tag 记录早于任务或时间无法核对")
	}
	service, err := t.config.Service(op.GroupServiceID)
	if err != nil {
		return externalUATDeliveryTarget{}, err
	}
	if err := validateConfiguredGenbuService(service); err != nil {
		return externalUATDeliveryTarget{}, err
	}
	ws := slices.IndexFunc(t.Manifest.Services, func(w domain.ServiceWorkspace) bool {
		return readyWorkspace(w) && w.GroupServiceID == op.GroupServiceID && w.ModuleID == op.ModuleID &&
			w.RepositoryID == op.RepositoryID && service.RepositoryID == w.RepositoryID && w.Branch == op.SourceBranch
	})
	if ws < 0 {
		return externalUATDeliveryTarget{}, errors.New("Tag 所属工作区与当前任务不一致")
	}
	return externalUATDeliveryTarget{
		Operation: op.OperationID, OperationCreated: op.CreatedAt, Tag: value(op.Tag),
		ServiceID: service.ID, RepositoryID: op.RepositoryID, ModuleID: op.ModuleID,
		GenbuService: service.GenbuServiceName, Branch: op.SourceBranch, Workspace: t.Manifest.Services[ws].WorktreePath,
		SourceSHA: value(op.SourceSHA), TargetSHA: value(op.TargetSHA),
	}, nil
}

func deliveryTimeAtOrAfter(raw, boundary string) (time.Time, error) {
	at, err := domain.ParseSilverWingTime(raw)
	if err != nil {
		return time.Time{}, err
	}
	since, err := domain.ParseSilverWingTime(boundary)
	if err != nil {
		return time.Time{}, err
	}
	if at.Before(since) {
		return time.Time{}, errors.New("记录时间早于归属范围")
	}
	return at, nil
}

func (a *App) recordExternalUAT(ctx context.Context, t commandTask, operation string, ready bool) (TaskProgressResult, error) {
	target, err := externalUATTarget(t, operation)
	if err != nil {
		return TaskProgressResult{}, err
	}
	ctx, err = a.platformIntegrationContext(ctx, t.config, "genbu")
	if err != nil {
		return TaskProgressResult{}, err
	}
	release, err := acquireTaskServiceReadSlot(ctx)
	if err != nil {
		return TaskProgressResult{}, err
	}
	defer release()
	client, err := a.embeddedGenbu(ctx, t.config)
	if err != nil {
		return TaskProgressResult{}, err
	}
	facts, err := readExternalUATDelivery(ctx, client, target, ready)
	if err != nil {
		cfg := client.ConfigSnapshot()
		return TaskProgressResult{}, errors.New(genbuapi.RedactValues(commandruntime.Redact(t.config, err.Error()), cfg.Password, cfg.Token))
	}
	return a.saveExternalDelivery(ctx, t, func(live commandTask) error {
		current, err := externalUATTarget(live, operation)
		if err != nil {
			return err
		}
		if current != target || TaskServiceQueryIdentity(t.config) != TaskServiceQueryIdentity(live.config) {
			return errors.New("核对交付期间 Tag、服务映射或连接配置已变化")
		}
		return nil
	}, facts)
}

func readExternalUATDelivery(ctx context.Context, client externalUATDeliveryReader, target externalUATDeliveryTarget, ready bool) ([]taskprogress.Change, error) {
	wire, err := client.QueryTag(ctx, genbuapi.QueryTagRequest{Service: target.GenbuService, Tag: target.Tag})
	if err != nil {
		return nil, fmt.Errorf("读取 Genbu UAT 流水线失败：%w", err)
	}
	if wire.Service != genbuapi.ResolveService(target.GenbuService).Name || wire.Tag != target.Tag ||
		wire.VersionName != target.Tag || wire.AppID == "" || wire.VersionID <= 0 ||
		wire.UATStep == nil || wire.UATStep.Step != genbuapi.UATStepNumber ||
		(wire.UATStep.StepName != "" && !strings.EqualFold(wire.UATStep.StepName, "uat")) ||
		wire.BuildStatus != genbuapi.PipelineSuccess {
		return nil, errors.New("Genbu 返回的服务、Tag 或 UAT 流水线与任务记录不匹配")
	}
	observed, err := deliveryTimeAtOrAfter(wire.UATStep.CreatedTime, target.OperationCreated)
	if err != nil {
		return nil, errors.New("UAT 流水线未返回属于此 Tag 操作的有效时间")
	}
	var state string
	switch wire.UATStatus {
	case genbuapi.PipelineBuilding:
		state = "执行中"
	case genbuapi.PipelineSuccess:
		state = "成功"
	case genbuapi.PipelineFailed:
		state = "失败"
	default:
		return nil, errors.New("暂未核实到此 Tag 的 UAT 发布执行记录，请稍后重新核对")
	}
	observedAt := observed.UTC().Format(time.RFC3339Nano)
	versionID := strconv.Itoa(wire.VersionID)
	facts := []taskprogress.Change{deliveryFact("UAT 流水线",
		fmt.Sprintf("%s · %s · 流水线%s · Genbu 版本记录 %s · %s", wire.Service, target.Tag, state, versionID, domain.FormatSilverWingTime(observed)),
		wire.AppID, versionID, target.Tag, observedAt, state)}
	if !ready {
		return facts, nil
	}
	if wire.UATStatus != genbuapi.PipelineSuccess {
		return nil, errors.New("UAT 流水线尚未成功，请先核对发布状态")
	}
	group, err := client.PreviewUATPodOperation(ctx, genbuapi.UATPodOperationRequest{
		Service: target.GenbuService, Tag: target.Tag, Action: "release",
	})
	if err != nil {
		return nil, fmt.Errorf("读取 UAT 发布目标失败：%w", err)
	}
	if group.Status != "preview" || group.Action != "release" || !strings.EqualFold(group.Environment, "uat") ||
		group.Service != wire.Service || group.AppID != wire.AppID || group.Tag != target.Tag || group.GroupID <= 0 ||
		group.Namespace == "" || group.Group == "" || group.PodCount <= 0 {
		return nil, errors.New("无法核对唯一的 UAT Group 和计划副本数")
	}
	pods, err := client.QueryServicePods(ctx, genbuapi.ServicePodsRequest{Service: target.GenbuService, Environment: "uat"})
	if err != nil {
		return nil, fmt.Errorf("读取 UAT Pod 失败：%w", err)
	}
	if !verifiedUATDeliveryPods(pods, group) {
		return nil, errors.New("尚未核实目标 UAT Group 的全部计划副本都运行指定 Tag 并就绪")
	}
	return append(facts, deliveryFact("UAT 就绪核验",
		fmt.Sprintf("%s · %s · %s / %s · %d/%d 个目标 Pod 已就绪",
			wire.Service, target.Tag, group.Namespace, group.Group, group.PodCount, group.PodCount),
		wire.AppID, versionID, target.Tag, observedAt, strconv.Itoa(group.GroupID), group.Namespace, group.Group, strconv.Itoa(group.PodCount))), nil
}

func verifiedUATDeliveryPods(snapshot genbuapi.PodSnapshot, group genbuapi.UATPodOperationResult) bool {
	if snapshot.Service != group.Service || !strings.EqualFold(snapshot.Environment, "uat") || snapshot.Incomplete ||
		group.GroupID <= 0 || group.PodCount <= 0 {
		return false
	}
	names := make(map[string]bool)
	for _, pod := range snapshot.Pods {
		if pod.GroupID != group.GroupID || pod.GroupName != group.Group || pod.Namespace != group.Namespace {
			continue
		}
		if pod.Name == "" || names[pod.Name] || pod.ReadyUnknown || !pod.Ready ||
			!strings.EqualFold(pod.Phase, "running") || pod.AppVersion != group.Tag {
			return false
		}
		names[pod.Name] = true
	}
	return len(names) == group.PodCount
}
