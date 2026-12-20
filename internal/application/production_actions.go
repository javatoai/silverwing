package application

import (
	"context"
	"encoding/json"
	"errors"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
	"silverwing-go/internal/productionbuild"
	"silverwing-go/internal/workspace"
)

func (a *App) genbuClient(ctx context.Context) (production.NativeGenbu, error) {
	check, err := a.platformAdmission(ctx, "genbu")
	return production.NativeGenbu{Client: a.embeddedGenbu, Require: check, Identity: func(ctx context.Context, _ domain.AppConfig) (string, error) {
		return a.embeddedAccountIdentity(ctx, "genbu")
	}}, err
}

func (a *App) productionService() (*production.Service, error) {
	c, err := a.Config.Load()
	if err != nil {
		return nil, err
	}
	service := production.New(a.Paths, a.Config, a.git(c), a.Runner)
	service.OnTagPushed = a.rememberProduction
	service.OnFeatureMerged = a.rememberProductionMerge
	service.DiffSessions = a.workspaceGitDiffSessions()
	return service, nil
}

func (a *App) productionAction(ctx context.Context, action Action) (ActionResult, error) {
	if action.Kind == "production.end-selected" {
		return a.endSelectedProductionBatches(ctx, action)
	}
	if action.Kind == "production.prepare-tag" || action.Kind == "production.publish" {
		return a.productionTagAction(ctx, action)
	}
	client, err := a.genbuClient(ctx)
	if err != nil {
		return ActionResult{}, err
	}
	if action.Kind == "production.build-log" {
		return a.productionBuildLogAction(ctx, action, client)
	}
	if action.Kind == "production.clear-history" {
		return a.productionClearHistory(ctx, action)
	}
	if action.Kind == "production.clear-old" {
		if !boolPayload(action, "confirmed") {
			return ActionResult{}, errors.New("请先确认清空旧发布")
		}
		if textPayload(action, "expectedHome") != a.Paths.Home {
			return ActionResult{}, errors.New("数据目录已切换，请重新确认清空旧发布")
		}
		id := textPayload(action, "batchId")
		service := a.localProductionHistoryService()
		if err := service.ClearOldRelease(ctx, id, action.ServiceID, textPayload(action, "recordToken")); err != nil {
			return ActionResult{}, err
		}
		return ActionResult{Message: "已清空旧发布的本地记录", Data: production.Report{ClearedBatchID: id}}, nil
	}
	if action.Kind == "production.delete" {
		if !boolPayload(action, "confirmed") {
			return ActionResult{}, errors.New("请先确认删除本地批次记录")
		}
		// Deletion only needs the saved record, including removed historical services.
		s := a.localProductionHistoryService()
		if err := s.Delete(ctx, textPayload(action, "batchId"), textPayload(action, "recordToken")); err != nil {
			return ActionResult{}, err
		}
		return ActionResult{Message: "本地批次记录已删除"}, nil
	}
	s, err := a.productionService()
	if err != nil {
		return ActionResult{}, err
	}
	s.Genbu = client
	if action.Kind == "production.diff-files" || action.Kind == "production.diff-preview" {
		// Diff reads only need the confirmed target, never build/release status.
		// Read older preview envelopes without decoding their unrelated enums.
		var request struct {
			Target  production.Target `json:"target"`
			Preview struct {
				Target production.Target `json:"target"`
			} `json:"preview"`
		}
		if err := decodePayload(action.Payload, &request); err != nil {
			return ActionResult{}, err
		}
		target := request.Target
		if _, direct := action.Payload["target"]; !direct {
			target = request.Preview.Target
		}
		var change *workspace.CompareChange
		if action.Kind == "production.diff-preview" {
			change = &workspace.CompareChange{Path: action.Path, OldPath: textPayload(action, "oldPath"), Kind: textPayload(action, "fileKind")}
		}
		if !boolPayload(action, "retainSession") && textPayload(action, "sessionId") == "" {
			data, err := s.Difference(ctx, target, textPayload(action, "sourceSha"), textPayload(action, "targetSha"), boolPayload(action, "incoming"), change)
			return ActionResult{Data: data}, err
		}
		data, err := s.DifferenceSession(ctx, target, textPayload(action, "sourceSha"), textPayload(action, "targetSha"), boolPayload(action, "incoming"), textPayload(action, "sessionId"), change)
		return ActionResult{Data: data}, err
	}
	var report production.Report
	var batch production.Batch
	id := textPayload(action, "batchId")
	confirmed := boolPayload(action, "confirmed")
	var preview production.Preview
	if raw, exists := action.Payload["preview"]; exists {
		data, e := json.Marshal(raw)
		if e != nil {
			return ActionResult{}, e
		}
		if e = json.Unmarshal(data, &preview); e != nil {
			return ActionResult{}, e
		}
	}
	switch action.Kind {
	case "production.list":
	case "production.inspect":
		if id != "" {
			batch, preview, err = s.InspectBatch(ctx, id)
		} else {
			preview, err = s.Inspect(ctx, production.Selection{ServiceID: action.ServiceID})
		}
		report.Preview = &preview
	case "production.release-branches":
		batch, preview, err = s.InspectReleaseBranches(ctx, id)
		report.Preview = &preview
	case "production.feature-preview":
		batch, preview, err = s.FeaturePreview(ctx, id, textPayload(action, "branch"))
		report.Preview = &preview
	case "production.pending-preview":
		batch, preview, err = s.PendingPreview(ctx, id)
		report.Preview = &preview
	case "production.sync":
		batch, err = s.CheckForTag(ctx, id, preview)
	case "production.release-preview":
		plan, err := s.PreviewRelease(ctx, preview, textPayload(action, "version"), boolPayload(action, "allowReuse"))
		if err != nil {
			return ActionResult{}, err
		}
		return ActionResult{Data: production.Report{ReleasePlan: &plan}}, nil
	case "production.create", "production.reuse-release", "production.merge-main", "production.merge-release", "production.merge", "production.end", "production.accept-remote", "production.rebase-pending", "production.reprepare-tag":
		if !confirmed {
			return ActionResult{}, errors.New("请先确认生产发布目标和提交范围")
		}
		switch action.Kind {
		case "production.create":
			batch, err = s.Create(ctx, preview, textPayload(action, "version"), id)
		case "production.reuse-release":
			batch, err = s.ReuseRelease(ctx, preview, textPayload(action, "version"), id)
			if err == nil {
				report.Preview = &preview
			}
		case "production.merge-main":
			batch, err = s.MergeProduction(ctx, id, preview)
		case "production.merge-release":
			batch, err = s.MergeMainToRelease(ctx, id, preview)
		case "production.merge":
			batch, err = s.MergeFeature(ctx, id, textPayload(action, "branch"), textPayload(action, "sourceSha"), textPayload(action, "releaseSha"))
		case "production.end":
			batch, err = s.End(ctx, id)
		case "production.accept-remote":
			batch, err = s.AcceptRemote(ctx, id, textPayload(action, "releaseSha"))
		case "production.rebase-pending":
			batch, err = s.RebasePending(ctx, id, textPayload(action, "remoteSha"))
		case "production.reprepare-tag":
			batch, err = s.ReprepareUnpushedTag(ctx, id)
		}
	case "production.resume":
		if !confirmed {
			return ActionResult{}, errors.New("请确认校验并继续生产发布操作")
		}
		if _, review := action.Payload["reviewMergeId"]; review {
			batch, err = s.ResumeMainReview(ctx, id, textPayload(action, "reviewMergeId"), textPayload(action, "reviewUrl"))
		} else {
			batch, err = s.Resume(ctx, id)
		}
	case "production.abort-merge":
		if !confirmed {
			return ActionResult{}, errors.New("请先确认放弃修改并撤回合并")
		}
		var request struct {
			Target production.Target `json:"target"`
			Merge  production.Merge  `json:"merge"`
		}
		if err = decodePayload(action.Payload, &request); err != nil {
			return ActionResult{}, err
		}
		batch, err = s.AbortMerge(ctx, id, request.Target, request.Merge)
	case "production.refresh-build":
		batch, err = s.RefreshBuild(ctx, id)
	case "production.rebuild-tag":
		if !confirmed {
			return ActionResult{}, errors.New("请先确认要重新构建的生产 Tag")
		}
		var request struct {
			Target    production.Target `json:"target"`
			Tag       string            `json:"tag"`
			TagCommit string            `json:"tagCommit"`
			TagObject string            `json:"tagObject"`
		}
		if err := decodePayload(action.Payload, &request); err != nil {
			return ActionResult{}, err
		}
		if action.ServiceID == "" || action.ServiceID != request.Target.ServiceID {
			return ActionResult{}, errors.New("生产服务已变化，请重新确认要构建的 Tag")
		}
		batch, err := s.RebuildTag(ctx, id, request.Target, request.Tag, request.TagCommit, request.TagObject)
		if err != nil && batch.ID != "" {
			// A failed receipt can still have a saved pending state. Reload the
			// record so a save failure never publishes an unpersisted status.
			batch, _ = s.Store.Load(batch.ID)
		}
		if batch.ID != "" && batch.Target == request.Target {
			report.Batch = &batch
		}
		return ActionResult{Message: "已提交重新构建", Data: report}, err
	case "production.reconcile-ended":
		batch, err = s.ReconcileEnded(ctx, id)
	case "production.open-ide":
		var path, tool string
		path, tool, err = s.ConflictWorkspace(ctx, id)
		if err == nil {
			return a.systemAction(ctx, Action{Kind: "system.ide", Path: path, Payload: map[string]any{"tool": tool}})
		}
	default:
		return ActionResult{}, errors.New("不支持的生产发布操作")
	}
	result, err := productionResult(s, batch, report, action.Kind != "production.refresh-build" && action.Kind != "production.release-branches", err)
	return ActionResult{Message: result.Message, Data: result.Report}, err
}

func productionResult(s *production.Service, batch production.Batch, report production.Report, includeList bool, err error) (productionbuild.Result, error) {
	if batch.ID != "" {
		if err != nil {
			if saved, loadErr := s.Store.Load(batch.ID); loadErr == nil {
				batch = saved
			}
		}
		report.Batch = &batch
	}
	if includeList {
		var listErr error
		report.Batches, listErr = s.Store.List()
		if listErr != nil {
			err = errors.Join(err, listErr)
		}
	}
	message := "生产发布已更新"
	if batch.Message != "" {
		message = batch.Message
	}
	return productionbuild.Result{Message: message, Report: report}, err
}
