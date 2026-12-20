package genbuapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const tagRebuildPath = "/genbu/ci/job"

var (
	ErrTagRebuildRunning        = errors.New("Genbu Tag 正在构建")
	ErrTagRebuildSubmitRejected = errors.New("Genbu 拒绝重新构建 Tag")
	ErrTagRebuildSubmitUnknown  = errors.New("Genbu Tag 重新构建提交结果待核实，请查询构建状态")
)

// RebuildTag submits one build for the exact existing Tag and returns the
// pipeline snapshot from before submission for later status verification.
func (client *Client) RebuildTag(ctx context.Context, request QueryTagRequest) (TagStatus, error) {
	request.Service = strings.TrimSpace(request.Service)
	request.Tag = strings.TrimSpace(request.Tag)
	if request.Service == "" || request.Tag == "" {
		return TagStatus{}, &mutationNotSent{cause: fmt.Errorf("请指定服务和完整 Tag")}
	}

	var status TagStatus
	var submitErr error
	err := client.requestToken(ctx, func(worker *genbuClient, token string) error {
		snapshot, err := worker.queryStatus(request.Service, request.Tag, token)
		if err != nil {
			return err
		}
		status = snapshot
		if snapshot.AppID == "" || snapshot.VersionID <= 0 {
			return fmt.Errorf("无法确认 Genbu Tag 的应用和版本 ID")
		}
		switch snapshot.BuildStatus {
		case pipelineStatusBuilding:
			return ErrTagRebuildRunning
		case pipelineStatusSuccess, pipelineStatusFailed:
		default:
			return fmt.Errorf("无法确认 Genbu Tag 的当前构建状态")
		}
		body, err := json.Marshal(struct {
			VersionID int    `json:"version_id"`
			AppName   string `json:"app_name"`
		}{VersionID: snapshot.VersionID, AppName: snapshot.Service})
		if err != nil {
			return fmt.Errorf("无法生成 Genbu Tag 重新构建请求")
		}
		// Authenticated reads may refresh the token, but the mutation has one attempt.
		submitErr = worker.writeMutation(http.MethodPut, tagRebuildPath, body, snapshot.AppID, token,
			ErrTagRebuildSubmitRejected, ErrTagRebuildSubmitUnknown)
		return nil
	})
	if err != nil {
		return status, &mutationNotSent{cause: err}
	}
	return status, submitErr
}
