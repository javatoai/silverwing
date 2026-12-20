package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"silverwing-go/internal/application"
)

func (s *app) dispatch(action application.Action) {
	s.dispatchTaskContextAction(action, nil)
}

// Task-menu actions carry a private, transient context in the action payload so
// the backend can revalidate it without making that task the visible selection.
func (s *app) dispatchTaskContextAction(action application.Action, scope *taskMenuScope) {
	s.dispatchTaskContextActionWithCompletion(action, scope, nil)
}

// Archive and delete batches only advance after the ordinary action has
// reconciled its snapshot and released the document and terminal barriers.
func (s *app) dispatchTaskContextActionWithCompletion(action application.Action, scope *taskMenuScope, complete func(application.ActionResult, error, error)) {
	defer s.refreshDesktop()
	started := false
	if complete != nil {
		defer func() {
			if !started {
				message := firstNonEmpty(s.lastError, "任务操作未能开始，请重试。")
				complete(application.ActionResult{}, errors.New(message), nil)
			}
		}()
	}

	if s.materialsOperationBlocked(action) {
		s.lastError = "资料 Git 同步正在执行，请稍后重试"
		return
	}
	action, request, err := s.bindTaskMenuRequest(action, scope)
	if err != nil {
		s.lastError = err.Error()
		return
	}
	if s.dispatchIndependentAction(action) {
		return
	}
	if s.busy {
		s.lastError = "当前有操作正在执行，请等待完成或取消后重试。"
		return
	}
	if s.backend == nil {
		s.lastError = "应用后端不可用。"
		return
	}

	if err := s.startForegroundOperation(action, request, complete); err != nil {
		s.lastError = err.Error()
		return
	}
	started = true
}

// These feature owners have separate queues and admission rules. They must
// get first refusal even when an unrelated foreground operation is busy.
func (s *app) dispatchIndependentAction(action application.Action) bool {
	return s.dispatchTagJobAction(action) ||
		s.dispatchIndependentSystemOpen(action) ||
		s.dispatchIndependentSettingsConfigRead(action) ||
		s.dispatchIndependentTaskDeleteRisks(action) ||
		s.dispatchIndependentSettingsExtensionRead(action) ||
		s.dispatchSkillsBrowserRead(action) ||
		s.dispatchWorkspaceCommandJob(action) ||
		s.dispatchDeveloperToolJob(action) ||
		s.dispatchIndependentCLI(action) ||
		s.dispatchIndependentRequirementContent(action) ||
		s.dispatchIndependentWorkspaceHistory(action) ||
		s.dispatchIndependentMaterialsFileAction(action)
}

func (s *app) act(kind string, taskID, serviceID, moduleID, path, text string, payload map[string]any) {
	s.dispatch(application.Action{Kind: kind, TaskID: taskID, ServiceID: serviceID, ModuleID: moduleID, Path: path, Text: text, Payload: payload})
}

func (s *app) applyActionResult(action application.Action, result application.ActionResult) {
	if s.applyTaskDeleteActionResult(action, result) {
		return
	}
	if strings.HasPrefix(action.Kind, "skills.") {
		s.ensureSkillsBrowser().handleResult(action, result)
	}
	if s.taskCreationActionResult(action, result) {
		return
	}
	if s.taskAppendActionResult(action, result) {
		return
	}
	if strings.HasPrefix(action.Kind, "tool.") {
		s.ensureToolState().handleResult(action, result)
	}
	if s.applyTaskActionResult(action, result) {
		return
	}
	if s.applyWorkspaceActionResult(action, result) {
		return
	}
	if s.applyServiceActionResult(action, result) {
		return
	}
	if s.applyMaterialsActionResult(action, result) {
		return
	}
	if s.applyRequirementActionResult(action, result) {
		return
	}
	if s.applyDeliveryActionResult(action, result) {
		return
	}
	if s.applyInstructionActionResult(action, result) {
		return
	}
	if s.applySettingsActionResult(action, result) {
		return
	}

}

func settingsActionHasDedicatedResult(kind string) bool {
	return application.DescribeAction(kind).SettingsDedicatedResult
}

func (s *app) actionResultRelevant(action application.Action) bool {
	if tagHistoryDedicatedResult(action.Kind) {
		return s.tagHistoryResultRelevant(action)
	}
	if settingsExtensionRead(action) {
		return s.settingsExtensionActionRelevant(action)
	}
	switch action.Kind {
	case "meegle.projects":
		return s.meegleCatalogActionRelevant(action)
	case "requirements.read", "requirements.comments", "requirements.attachment", "requirements.copy-document", "requirements.copy-comments":
		return s.requirementUnit.requirementReaderForAction(action) != nil
	case "workspace.command":
		return s.workspaceCommandActionRelevant(action)
	case "document.list":
		return action.TaskID == s.currentMaterials().ID
	case "document.read":
		return action.TaskID == s.currentMaterials().ID && action.Path == s.materialsUnit.state.documentPath
	case "document.save", "document.rename":
		return true
	case "instructions.read", "instructions.save":
		// Every successful instruction read must seed its autosave cache before
		// the editor's own task/tab generation guard decides whether to display it.
		return true
	case "requirements.refresh":
		if action.TaskID != "" {
			return action.TaskID == s.taskUnit.currentTask().id
		}
		if action.Path != "" {
			return action.Path == s.selectedRequirementURL()
		}
	}
	return true
}

func (s *app) currentNoteName() string {
	if s.taskUnit.state.noteTab < 0 || s.taskUnit.state.noteTab >= len(taskNoteNames) {
		return ""
	}
	return taskNoteNames[s.taskUnit.state.noteTab]
}

func (s *app) selectedRequirementURL() string {
	if s.requirementUnit.state.selectedRequirement < 0 || s.requirementUnit.state.selectedRequirement >= len(s.requirementUnit.state.requirements) {
		return ""
	}
	return s.requirementUnit.state.requirements[s.requirementUnit.state.selectedRequirement].URL
}

func firstDocument(items []application.Document) string {
	for _, item := range items {
		if item.Kind != "directory" && item.Kind != "dir" && item.Kind != "folder" {
			return item.Path
		}
		if path := firstDocument(item.Children); path != "" {
			return path
		}
	}
	return ""
}

func actionLabel(kind string) string {
	return application.DescribeAction(kind).Label
}

func tagStatusAction(kind string) bool {
	return kind == "tag.status" || kind == "tag.genbu.refresh"
}

func resultText(result application.ActionResult) string {
	if result.Text != "" {
		return result.Text
	}
	if result.Data == nil {
		return ""
	}
	if text, ok := result.Data.(string); ok {
		return text
	}
	encoded, err := json.MarshalIndent(result.Data, "", "  ")
	if err != nil {
		return fmt.Sprint(result.Data)
	}
	return string(encoded)
}

func dataValue(data any, key string) any {
	if values, ok := data.(map[string]any); ok {
		return values[key]
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return nil
	}
	return values[key]
}

func mapData(data any) map[string]any {
	if values, ok := data.(map[string]any); ok {
		return values
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return nil
	}
	return values
}

func mapsFromData(data any) []map[string]any {
	if data == nil {
		return nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values []map[string]any
	if json.Unmarshal(encoded, &values) == nil {
		return values
	}
	return nil
}

func upsertMapByID(items []map[string]any, value any, key string) []map[string]any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return items
	}
	var item map[string]any
	if json.Unmarshal(encoded, &item) != nil || item == nil {
		return items
	}
	id, _ := item[key].(string)
	if id == "" {
		return items
	}
	for index, existing := range items {
		if existing[key] == id {
			items[index] = item
			return items
		}
	}
	return append(items, item)
}

func upsertSkillSourceStatus(items []map[string]any, sourceID string, status any) []map[string]any {
	for index, item := range items {
		source := mapData(item["source"])
		if mapString(source, "id") == sourceID {
			item["status"] = mapData(status)
			items[index] = item
			return items
		}
	}
	return items
}

func removeMapByID(items []map[string]any, id string) []map[string]any {
	filtered := make([]map[string]any, 0, len(items))
	for _, item := range items {
		itemID := mapString(item, "sourceId")
		if itemID == "" {
			itemID = mapString(item, "id")
		}
		if itemID != id {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func migrationPreviewText(data any) string {
	if data == nil {
		return "后端未返回迁移预览。"
	}
	lines := []string{"任务目录迁移预览"}
	if value := dataString(data, "sourceRoot"); value != "" {
		lines = append(lines, "当前目录："+value)
	}
	if value := dataString(data, "targetRoot"); value != "" {
		lines = append(lines, "目标目录："+value)
	}
	if value := dataString(data, "mode"); value != "" {
		lines = append(lines, "迁移方式："+value)
	}
	lines = append(lines, fmt.Sprintf("任务：%d 个 · 工作区：%d 个 · 数据量：%s", dataInt64(data, "taskCount"), dataInt64(data, "workspaceCount"), formatBytes(dataInt64(data, "totalBytes"))))
	blockers := mapsString(dataValue(data, "blockers"))
	if len(blockers) > 0 {
		lines = append(lines, "暂不可迁移：")
		for _, blocker := range blockers {
			lines = append(lines, "• "+blocker)
		}
	} else if dataBool(data, "canMigrate") {
		lines = append(lines, "检查通过，可以开始迁移。")
	} else {
		lines = append(lines, "当前预览未允许迁移，请检查目录状态。")
	}
	return strings.Join(lines, "\n")
}

func platformResultSummary(kind string, result application.ActionResult) string {
	data := mapData(result.Data)
	lines := []string{}
	appendField := func(label, key string) {
		if value := mapString(data, key); value != "" {
			lines = append(lines, label+value)
		}
	}
	switch kind {
	case "cli.status":
		appendField("工具：", "tool")
		appendField("命令：", "command")
		if installed, ok := data["installed"].(bool); ok {
			if installed {
				lines = append(lines, "状态：已检测到")
			} else {
				lines = append(lines, "状态：未检测到")
			}
		}
		appendField("版本：", "version")
		switch mapString(data, "authenticationState") {
		case "AUTHENTICATED":
			lines = append(lines, "登录：已登录")
		case "LOGIN_REQUIRED":
			lines = append(lines, "登录：未登录")
		case "CHECK_FAILED":
			lines = append(lines, "登录检查失败："+mapString(data, "authenticationError"))
		}
		appendField("检测错误：", "error")
	case "git.version":
		appendField("命令：", "command")
		appendField("版本：", "version")
		appendField("错误：", "error")
	case "proxy.test":
		appendField("结果：", "message")
		appendField("代理：", "endpoint")
	case "diagnostics.export":
		appendField("诊断包：", "path")
		if size := dataInt64(data, "size"); size > 0 {
			lines = append(lines, "大小："+formatBytes(size))
		}
	case "logs.list":
		lines = append(lines, fmt.Sprintf("最近错误记录：%d 条。", len(mapsFromData(result.Data))))
	case "logs.read":
		appendField("日志文件：", "name")
		if value := mapString(data, "text"); value != "" {
			lines = append(lines, value)
		}
	default:
		if result.Text != "" {
			return result.Text
		}
	}
	if len(lines) == 0 {
		if result.Message != "" {
			return result.Message
		}
		return "操作已完成。"
	}
	return strings.Join(lines, "\n")
}

func dataInt64(data any, key string) int64 {
	switch value := dataValue(data, key).(type) {
	case int:
		return int64(value)
	case int64:
		return value
	case float64:
		return int64(value)
	case json.Number:
		parsed, _ := value.Int64()
		return parsed
	default:
		return 0
	}
}

func formatBytes(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		value /= 1024
		if value < 1024 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%d B", size)
}

func mapsString(value any) []string {
	items := make([]string, 0)
	encoded, err := json.Marshal(value)
	if err != nil {
		return items
	}
	_ = json.Unmarshal(encoded, &items)
	return items
}

func dataString(data any, key string) string {
	if values, ok := data.(map[string]any); ok {
		if value, ok := values[key].(string); ok {
			return value
		}
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return ""
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
}

func dataBool(data any, key string) bool {
	value, _ := dataValue(data, key).(bool)
	return value
}

func (s *app) cancelAction() {
	if !s.canCancelOperation() {
		return
	}
	s.operationCancelling = true
	s.operation = "正在取消，请等待清理完成…"
	s.cancelOperation()
}

func (s *app) cancelPendingTaskCodexOpen() {
	if s.operationKind == "codex.run" && s.cancelOperation != nil {
		s.cancelOperation()
	}
}

func (s *app) canCancelOperation() bool {
	return s.busy && !s.operationCancelling && s.cancelOperation != nil && cancellableOperation(s.operationKind)
}

// OperationRunner defaults to non-cancellable in the source desktop. Only
// operations that explicitly opt in share the global cancellation control.
func cancellableOperation(kind string) bool {
	return application.DescribeAction(kind).Cancellable
}

func (s *app) setTheme(dark bool) {
	theme := "LIGHT"
	if dark {
		theme = "DARK"
	}
	s.saveConfigField("theme", theme)
}

func actionPayload(values ...string) map[string]any {
	if len(values)%2 != 0 {
		return nil
	}
	payload := make(map[string]any, len(values)/2)
	for index := 0; index < len(values); index += 2 {
		if strings.TrimSpace(values[index]) != "" {
			payload[values[index]] = values[index+1]
		}
	}
	return payload
}
