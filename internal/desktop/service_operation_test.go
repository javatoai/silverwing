package desktop

import (
	"context"
	"errors"
	"testing"

	"silverwing-go/internal/application"
)

type typedServiceBackend struct {
	application.Backend // Dispatch must not be called for supported operations.
	reads               int
	preview, submit     application.UATOperationRequest
	batch               application.UATBatchReleaseRequest
}

func (b *typedServiceBackend) ReadService(_ context.Context, q application.ServiceQuery) (application.ServiceReadResult, error) {
	if q.Operation != "pod-overview" || q.Environment != "uat" {
		return application.ServiceReadResult{}, errors.New("wrong query")
	}
	b.reads++
	return application.ServiceReadResult{ServiceID: "service"}, nil
}

func (*typedServiceBackend) ReadRemoteTag(context.Context, application.RemoteTagRequest) (application.RemoteTagResult, error) {
	return application.RemoteTagResult{}, errors.New("unexpected tag lookup")
}

func (b *typedServiceBackend) PreviewUAT(_ context.Context, req application.UATOperationRequest) (application.UATOperationResult, error) {
	b.preview = req
	return application.UATOperationResult{Status: "preview", Preflight: "token"}, nil
}

func (b *typedServiceBackend) SubmitUAT(_ context.Context, req application.UATOperationRequest) (application.UATOperationResult, error) {
	b.submit = req
	return application.UATOperationResult{Status: "submitted"}, nil
}

func (b *typedServiceBackend) ReleaseUATBatch(_ context.Context, req application.UATBatchReleaseRequest) (application.UATBatchReleaseResult, error) {
	b.batch = req
	return application.UATBatchReleaseResult{}, nil
}

func TestServiceOperationUsesTypedBackend(t *testing.T) {
	b := &typedServiceBackend{}
	action := application.Action{Kind: "service.runtime.pod-overview", ServiceID: "service", Payload: map[string]any{"environment": "uat"}}
	if _, err := executeServiceOperation(t.Context(), b, action); err == nil || b.reads != 0 {
		t.Fatal("missing scope accepted")
	}
	action.Payload["serviceRuntimeContext"] = application.ServiceRuntimeContext{Home: "home", GenbuServiceName: "alias", QueryIdentity: "id"}
	pods, err := executeServiceOperation(t.Context(), b, action)
	if err != nil || b.reads != 1 || pods.Data.(application.TaskServicePodOverviewResult).ServiceID != "service" {
		t.Fatalf("overview: %v", err)
	}
	action.Kind = "service.runtime.uat-preview"
	action.Payload["operation"], action.Payload["tag"] = "release", "1.2.3"
	preview, err := executeServiceOperation(t.Context(), b, action)
	if err != nil || b.preview.Tag != "1.2.3" || b.submit.Action != "" {
		t.Fatalf("preview: %v", err)
	}
	action.Kind = "service.runtime.uat-submit"
	action.Payload["preflight"] = preview.Data.(application.UATOperationResult).Preflight
	action.Payload["environment"] = "prod"
	if _, err := executeServiceOperation(t.Context(), b, action); err == nil || b.submit.Action != "" {
		t.Fatal("PROD submit was not blocked")
	}
	action.Payload["environment"] = "uat"
	if _, err := executeServiceOperation(t.Context(), b, action); err != nil || b.submit.Preflight != "token" || b.submit.Tag != b.preview.Tag {
		t.Fatalf("submit: %v", err)
	}
	action = application.Action{Kind: "tag.history.uat-batch-preview", TaskID: "task", Payload: map[string]any{
		"tagHistoryHome": "home", "tagHistoryTaskRoot": "root", "tagHistoryTaskPath": "path", "tagHistoryTaskCreatedAt": "created",
		"groupId": "batch", "items": []application.UATBatchReleaseItem{{OperationID: "op", Tag: "1.2.3"}},
	}}
	if _, err := executeServiceOperation(t.Context(), b, action); err != nil || b.batch.Submit || b.batch.GroupID != "batch" || b.batch.Scope.TaskID != "task" || b.batch.Scope.TaskCreatedAt != "created" || len(b.batch.Items) != 1 || b.batch.Items[0].OperationID != "op" {
		t.Fatalf("batch preview: %+v, %v", b.batch, err)
	}
}
