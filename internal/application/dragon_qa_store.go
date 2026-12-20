package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"silverwing-go/internal/storage"
)

type dragonQARecord struct {
	DragonQAState
	Account                  string
	RequirementID            string
	Remark                   string
	AttemptedAt              time.Time
	SyncComment              bool
	CommentScope             string
	TaskServicesAtSubmission []DragonQAService `json:",omitempty"`
	AppIDs                   []string          `json:",omitempty"`
	ApprovalDenied           bool              `json:",omitempty"`
	Prior                    []dragonQARecord  `json:",omitempty"`
}

func (r dragonQARecord) status(form DragonQAState) DragonQAState {
	return r.view(form)
}

func (r dragonQARecord) view(form DragonQAState) DragonQAState {
	switch r.Phase {
	case "":
		return form
	case DragonQAFailed:
		form.Phase = r.Phase
		form.Message = r.Message
		return form
	default:
		return r.present(r.DragonQAState, form)
	}
}

func (r dragonQARecord) present(state, form DragonQAState) DragonQAState {
	state = state.withServiceChanges(form, r.TaskServicesAtSubmission)
	state.Options = form.Options
	state.Previous, state.Supplement, state.Reapply, state.FollowupNotice = nil, nil, nil, ""
	for i, prior := range r.Prior {
		previous := DragonQAPreviousApproval{
			ID: prior.ApprovalID, URL: prior.ApprovalURL, Status: prior.ApprovalStatus, CommentStatus: prior.CommentStatus,
			AttemptedAt: prior.AttemptedAt, CheckedAt: prior.ApprovalCheckedAt, Services: prior.Services, Handlers: prior.ApprovalHandlers,
		}
		if prior.ApprovalDenied && state.Phase == DragonQAApproved && form.TaskID == r.TaskID {
			previous.Reapply, _ = r.followupChoices(form, DragonQAReapply, i, true)
		}
		state.Previous = append(state.Previous, previous)
	}
	if state.Phase == DragonQAApproved && form.TaskID == r.TaskID {
		state.Supplement, state.FollowupNotice = r.followupChoices(form, DragonQASupplement, len(r.Prior), r.ApprovalDenied)
		if r.ApprovalDenied {
			state.Reapply, state.FollowupNotice = r.followupChoices(form, DragonQAReapply, len(r.Prior), true)
		}
	}
	return state
}

func (state DragonQAState) withServiceChanges(form DragonQAState, atSubmission []DragonQAService) DragonQAState {
	switch state.Phase {
	case DragonQASubmitting, DragonQAUnknown, DragonQAApproved:
	default:
		return state
	}
	selected := make(map[string]DragonQAService, len(state.Services))
	for _, service := range state.Services {
		selected[service.ID] = service
	}
	available := make(map[string]DragonQAService, len(atSubmission))
	for _, service := range atSubmission {
		available[service.ID] = service
	}
	changes := DragonQAServiceChanges{ObservedAt: form.ServiceChanges.ObservedAt}
	present := make(map[string]bool, len(form.Services))
	for _, service := range form.Services {
		present[service.ID] = true
		original, chosen := selected[service.ID]
		previouslyAvailable := true
		if !chosen {
			original, previouslyAvailable = available[service.ID]
		}
		switch {
		case chosen:
		case previouslyAvailable:
			changes.Unselected = append(changes.Unselected, service)
		case len(atSubmission) == 0:
			changes.LegacyCurrentOnly = append(changes.LegacyCurrentOnly, service)
		default:
			changes.Added = append(changes.Added, service)
		}
		if previouslyAvailable && original.Name != service.Name {
			changes.Renamed = append(changes.Renamed, DragonQAServiceRename{Before: original, After: service})
		}
	}
	for _, service := range state.Services {
		if !present[service.ID] {
			changes.Removed = append(changes.Removed, service)
			present[service.ID] = true
		}
	}
	state.ServiceChanges = changes
	return state
}

type dragonQAStore struct {
	path   string
	taskID string
	task   DragonQATask
}

func (a *App) dragonQAStore(task DragonQATask) dragonQAStore {
	// The manifest creation identity survives moving the configured task root.
	digest := sha256.Sum256([]byte(task.TaskID + "\x00" + task.TaskCreatedAt))
	return dragonQAStore{path: filepath.Join(a.Paths.Home, "dragon-qa", hex.EncodeToString(digest[:])+".json"), taskID: task.TaskID, task: task}
}

func (s dragonQAStore) lock() (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return nil, err
	}
	return storage.AcquireLock(s.path + ".lock")
}

func (s dragonQAStore) load() (dragonQARecord, error) {
	var record dragonQARecord
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return record, fmt.Errorf("读取提测记录失败：%w", err)
	}
	record, err = decodeDragonQARecord(data)
	if err != nil {
		return record, err
	}
	if record.TaskID != s.taskID {
		return record, errors.New("无法确认提测记录归属")
	}
	return record, nil
}

func decodeDragonQARecord(data []byte) (dragonQARecord, error) {
	var record dragonQARecord
	if err := json.Unmarshal(data, &record); err != nil {
		return record, fmt.Errorf("提测记录格式无效：%w", err)
	}
	if record.TaskID == "" || record.RequirementID == "" || record.Account == "" || record.AttemptedAt.IsZero() {
		return record, errors.New("无法确认提测记录归属")
	}
	switch record.Phase {
	case DragonQASubmitting, DragonQAUnknown, DragonQAFailed:
	case DragonQAApproved:
		if record.ApprovalID == "" || record.ApprovalURL == "" {
			return record, errors.New("已保存的提测记录缺少审批编号或链接")
		}
	default:
		return record, errors.New("提测记录状态无效")
	}
	seen := map[string]bool{}
	for _, prior := range record.Prior {
		if prior.TaskID != record.TaskID || prior.RequirementURL != record.RequirementURL ||
			prior.RequirementID != record.RequirementID || prior.Account != record.Account || prior.Phase != DragonQAApproved ||
			prior.ApprovalID == "" || prior.ApprovalURL == "" || prior.AttemptedAt.IsZero() || len(prior.Prior) != 0 ||
			seen[prior.ApprovalID] || (record.Phase == DragonQAApproved && prior.ApprovalID == record.ApprovalID) {
			return record, errors.New("无法确认历史提测回执的完整归属")
		}
		seen[prior.ApprovalID] = true
	}
	return record, nil
}

func (s dragonQAStore) save(record dragonQARecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := storage.WriteFileAtomic(s.path, data, 0600); err != nil {
		return fmt.Errorf("保存提测记录失败：%w", err)
	}
	return nil
}
