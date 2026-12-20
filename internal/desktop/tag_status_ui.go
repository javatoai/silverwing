package desktop

import (
	"encoding/json"
	"fmt"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
)

func tagRecordErrorKey(operationID string) string {
	if strings.TrimSpace(operationID) == "" {
		return "tag-record-error:global"
	}
	return "tag-record-error:" + operationID
}

func tagRecordTaskErrorKey(taskID string) string { return "tag-record-error:task:" + taskID }

func tagRecordActionErrorKey(action application.Action) string {
	return tagRecordErrorKey(payloadString(action.Payload, "operationId"))
}

// applyTagStatusResult merges only Tag-owned state into existing history rows.
// The full-refresh response contains []TagRecord; the single-operation response
// contains one TagRecord. Both merge only into the same Tag version.
func (s *app) applyTagStatusResult(action application.Action, result application.ActionResult) {
	if _, scopedRequest := action.Payload["tagHistoryTaskPath"]; scopedRequest && !s.tagHistoryResultRelevant(action) {
		return
	}
	if action.Kind != "tag.status" {
		return
	}
	raw, err := json.Marshal(result.Data)
	if err != nil {
		s.applyTagStatusFailure(action, err)
		return
	}
	var item application.TagRecord
	if err := json.Unmarshal(raw, &item); err != nil {
		s.applyTagStatusFailure(action, err)
		return
	}
	wanted := payloadString(action.Payload, "operationId")
	if item.ID == "" || (wanted != "" && item.ID != wanted) {
		s.applyTagStatusFailure(action, fmt.Errorf("Tag 状态响应与请求记录不匹配"))
		return
	}
	if (action.TaskID != "" && item.TaskID != action.TaskID) ||
		(action.ServiceID != "" && item.ServiceID != action.ServiceID) ||
		(action.ModuleID != "" && item.ModuleID != action.ModuleID) {
		s.applyTagStatusFailure(action, fmt.Errorf("Tag 状态响应的任务或模块与请求不匹配"))
		return
	}
	s.applyTagStatusRecords([]application.TagRecord{item})
	*s.input(tagRecordErrorKey(item.ID), "") = ""
}

// applyTagStatusFailure keeps read errors beside Tag status instead of
// changing the local Tag operation state or replacing its build message.
func (s *app) applyTagStatusFailure(action application.Action, err error) {
	if action.Kind != "tag.status" {
		return
	}
	if _, scopedRequest := action.Payload["tagHistoryTaskPath"]; scopedRequest && !s.tagHistoryResultRelevant(action) {
		return
	}
	message := "Tag 刷新失败"
	if err != nil {
		message = err.Error()
	}
	*s.input(tagRecordActionErrorKey(action), "") = message
}

func (s *app) applyTagStatusRecords(items []application.TagRecord) {
	type identity struct{ taskID, serviceID, moduleID, operationID, tag, updated string }
	byIdentity := make(map[identity]application.TagRecord, len(items))
	for _, item := range items {
		if item.ID != "" {
			key := identity{item.TaskID, item.ServiceID, item.ModuleID, item.ID, item.Tag, item.Updated}
			byIdentity[key] = item
		}
	}
	for i := range s.snapshot.TagHistory {
		item := s.snapshot.TagHistory[i]
		key := identity{item.TaskID, item.ServiceID, item.ModuleID, item.ID, item.Tag, item.Updated}
		if incoming, ok := byIdentity[key]; ok {
			s.snapshot.TagHistory[i].BuildStatus = incoming.BuildStatus
			s.snapshot.TagHistory[i].RetryKind = incoming.RetryKind
		}
	}
}

func tagHistoryRetryable(record application.TagRecord) bool {
	switch record.RetryKind {
	case "RESOLVE_CONFLICT", "RETRY_INTERRUPTED", "RETRY_BUILD", "RESUME_PARTIAL", "RETAG":
		return true
	default:
		return false
	}
}

func tagStatusErrorColor(dark bool) style.Color {
	if dark {
		return style.Hex("#FDA29B")
	}
	return style.Hex("#B42318")
}
