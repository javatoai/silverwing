package supervision

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"silverwing-go/internal/storage"
)

const managedHookStatus = "Silverwing 正在检查 Codex 任务"

var supervisionHookEvents = []struct {
	name    string
	timeout int
}{
	{"UserPromptSubmit", 6},
	{"PreToolUse", 2},
	{"PostToolUse", 2},
	{"Stop", 35},
	{"Interrupt", 1},
}

type hookObject map[string]json.RawMessage

type commandHookDefinition struct {
	Type          string `json:"type"`
	Command       string `json:"command"`
	Timeout       int    `json:"timeout"`
	StatusMessage string `json:"statusMessage"`
}

// SetHooks updates the Silverwing definitions in the selected Codex home's
// hooks.json. Codex manages trust separately.
func SetHooks(home, exe string, enabled bool) error {
	path, command, err := supervisionHookLocation(home, exe)
	if err != nil {
		return err
	}
	if enabled {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("创建 Codex 配置目录失败: %w", err)
		}
	} else if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}

	lockPath := filepath.Join(filepath.Dir(path), ".silverwing-hooks.lock")
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() {
		return errors.New("Silverwing 的 Codex 钩子锁必须是普通文件")
	}
	release, err := storage.AcquireLock(lockPath)
	if err != nil {
		return fmt.Errorf("锁定 Codex 钩子配置失败: %w", err)
	}
	defer release()

	before, err := readHooksFile(path)
	if err != nil {
		return fmt.Errorf("读取 Codex 钩子配置失败: %w", err)
	}
	if before.info == nil && !enabled {
		return nil
	}
	replacement, err := mergeHooks(before.data, command, enabled)
	if err != nil || replacement == nil {
		return err
	}
	if err := writeHooksIfUnchanged(path, before, replacement); err != nil {
		return fmt.Errorf("更新 Codex 钩子配置失败: %w", err)
	}
	return nil
}

// HooksInstalled reports whether all expected definitions are present for exe.
// It does not report whether Codex has trusted or enabled them.
func HooksInstalled(home, exe string) bool {
	path, command, err := supervisionHookLocation(home, exe)
	if err != nil {
		return false
	}
	current, err := readHooksFile(path)
	if err != nil || current.info == nil {
		return false
	}
	replacement, err := mergeHooks(current.data, command, true)
	return err == nil && replacement == nil
}

func supervisionHookLocation(home, exe string) (string, string, error) {
	if strings.TrimSpace(home) == "" {
		return "", "", errors.New("Codex 配置目录为空")
	}
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\x00\r\n") {
		return "", "", errors.New("Silverwing 程序路径必须是有效的绝对路径")
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(home, "hooks.json"), supervisionHookCommand(filepath.Clean(exe)), nil
}

func supervisionHookCommand(exe string) string {
	if runtime.GOOS == "windows" {
		// Codex evaluates Windows hooks in PowerShell. Quote the path as a
		// literal and call it explicitly, even when it contains spaces.
		escaped := strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛").Replace(exe)
		return "& '" + escaped + "' --codex-supervision-hook"
	}
	return "'" + strings.ReplaceAll(exe, "'", "'\\''") + "' --codex-supervision-hook"
}

func mergeHooks(data []byte, command string, enabled bool) ([]byte, error) {
	root := hookObject{}
	if data != nil {
		// Reject duplicate keys instead of silently dropping one of the
		// user's definitions while decoding an object.
		if !jsontext.Value(data).IsValid() || json.Unmarshal(data, &root) != nil || root == nil {
			return nil, errors.New("Codex hooks.json 必须是键无重复的 JSON 对象")
		}
	}
	events := hookObject{}
	if raw, ok := root["hooks"]; ok {
		if err := json.Unmarshal(raw, &events); err != nil || events == nil {
			return nil, errors.New("Codex hooks.json 中的 hooks 必须是 JSON 对象")
		}
	}

	changed := false
	for _, event := range supervisionHookEvents {
		definition := commandHookDefinition{
			Type:          "command",
			Command:       command,
			Timeout:       event.timeout,
			StatusMessage: managedHookStatus,
		}
		updated, err := mergeHookEvent(events[event.name], definition, enabled)
		if err != nil {
			return nil, fmt.Errorf("Codex %s 钩子: %w", event.name, err)
		}
		if updated != nil {
			events[event.name] = updated
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	raw, err := json.Marshal(events)
	if err != nil {
		return nil, err
	}
	root["hooks"] = raw
	replacement, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(replacement, '\n'), nil
}

func mergeHookEvent(raw json.RawMessage, definition commandHookDefinition, enabled bool) (json.RawMessage, error) {
	groups := []json.RawMessage{}
	if raw != nil {
		if err := json.Unmarshal(raw, &groups); err != nil || groups == nil {
			return nil, errors.New("事件配置必须是 JSON 数组")
		}
	}
	result := make([]json.RawMessage, 0, len(groups))
	found, changed := false, false
	for groupIndex, groupData := range groups {
		var group hookObject
		var entries []json.RawMessage
		if json.Unmarshal(groupData, &group) != nil || json.Unmarshal(group["hooks"], &entries) != nil {
			result = append(result, groupData)
			continue
		}
		filtered := make([]json.RawMessage, 0, len(entries))
		for entryIndex, entry := range entries {
			owned, related := matchHookDefinition(entry, definition)
			// Codex keys trust by group and handler indices. If a user
			// placed another hook after ours in this group, keep both
			// entries in place.
			if owned && (nonemptyHookMatcher(group["matcher"]) || entryIndex != len(entries)-1) {
				owned = false
			}
			if enabled && related && !owned {
				return nil, errors.New("发现用户修改过的 Silverwing 钩子，请检查该条目后重新启用")
			}
			if owned && (!enabled || found) {
				changed = true
				continue
			}
			found = found || owned
			filtered = append(filtered, entry)
		}
		if len(filtered) == len(entries) {
			result = append(result, groupData)
			continue
		}
		// Keep the position of each later group so disabling Silverwing
		// does not invalidate those hooks' existing trust.
		if len(filtered) == 0 && len(group) == 1 && groupIndex == len(groups)-1 {
			continue
		}
		var err error
		group["hooks"], err = json.Marshal(filtered)
		if err != nil {
			return nil, err
		}
		updated, err := json.Marshal(group)
		if err != nil {
			return nil, err
		}
		result = append(result, updated)
	}
	if enabled && !found {
		group, err := json.Marshal(struct {
			Hooks []commandHookDefinition `json:"hooks"`
		}{Hooks: []commandHookDefinition{definition}})
		if err != nil {
			return nil, err
		}
		result = append(result, group)
		changed = true
	}
	if !changed {
		return nil, nil
	}
	return json.Marshal(result)
}

func matchHookDefinition(entry json.RawMessage, definition commandHookDefinition) (owned bool, related bool) {
	var fields hookObject
	if json.Unmarshal(entry, &fields) != nil {
		return false, false
	}
	var command, windowsCommand, status string
	_ = json.Unmarshal(fields["command"], &command)
	_ = json.Unmarshal(fields["commandWindows"], &windowsCommand)
	_ = json.Unmarshal(fields["statusMessage"], &status)
	related = command == definition.Command || windowsCommand == definition.Command || status == managedHookStatus
	if related && len(fields) == 4 && command == definition.Command && status == managedHookStatus {
		var hookType string
		var timeout int
		_ = json.Unmarshal(fields["type"], &hookType)
		_ = json.Unmarshal(fields["timeout"], &timeout)
		owned = hookType == definition.Type && timeout == definition.Timeout
	}
	return owned, related
}

func nonemptyHookMatcher(raw json.RawMessage) bool {
	if raw == nil {
		return false
	}
	var matcher string
	return json.Unmarshal(raw, &matcher) != nil || matcher != ""
}
