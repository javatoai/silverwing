package platform

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
)

const codexProjectTrustTimeout = 15 * time.Second

// PretrustCodexTaskProject records trust for a validated Silverwing task using
// the desktop's bundled App Server and returns the verified executable for this handoff.
func (s *Service) PretrustCodexTaskProject(ctx context.Context, cfg domain.AppConfig, cwd string) (string, error) {
	if !cfg.CodexAutoTrustNewTaskFolder {
		return "", nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cwd, err := codexTaskProjectDirectory(cfg.TaskRoot, cwd)
	if err != nil {
		return "", err
	}
	command, err := s.CodexDesktopFirstTurnCommand(ctx, "")
	if err != nil {
		return "", err
	}
	return command, s.pretrustCodexTaskProject(ctx, cfg, command, cwd)
}

func codexTaskProjectDirectory(taskRoot *string, cwd string) (string, error) {
	if !utf8.ValidString(cwd) {
		return "", errors.New("任务目录路径必须是有效的 UTF-8")
	}
	if runtime.GOOS == "windows" {
		// The desktop realpath returns ordinary paths without the Win32 namespace prefix.
		if len(cwd) >= 8 && strings.EqualFold(cwd[:8], `\\?\UNC\`) {
			cwd = `\\` + cwd[8:]
		} else {
			cwd = strings.TrimPrefix(cwd, `\\?\`)
		}
	}
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(cwd)
	if taskRoot == nil || cwd == parent || !codexdesktop.SameProjectDirectory(parent, *taskRoot) {
		return "", errors.New("Codex 预信任仅适用于 Silverwing 任务根目录下的单个任务目录")
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil || !codexdesktop.SameProjectDirectory(cwd, resolved) {
		return "", errors.New("无法确认 Codex 预信任的目录与任务目录一致")
	}
	// The desktop uses the filesystem's spelling as an exact key in config.projects.
	return resolved, nil
}

func (s *Service) pretrustCodexTaskProject(ctx context.Context, cfg domain.AppConfig, command, cwd string) error {
	home, err := codexDesktopHome()
	if err != nil {
		return err
	}
	configPath := filepath.Join(home, "config.toml")
	return s.withCodexDesktopRPC(ctx, cfg, command, cwd, codexProjectTrustTimeout, func(ctx context.Context, session *codexRPCSession) error {
		read, err := session.request(ctx, cfg, "config/read", map[string]any{"includeLayers": true}, codexProjectTrustTimeout)
		if err != nil {
			return fmt.Errorf("读取 Codex 项目信任配置：%w", err)
		}
		version, trusted, err := readCodexProjectTrust(read, configPath, cwd)
		if err != nil || trusted {
			return err
		}
		key := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(cwd)
		result, err := session.request(ctx, cfg, "config/value/write", map[string]any{
			"keyPath": `projects."` + key + `".trust_level`, "value": "trusted", "mergeStrategy": "replace",
			"filePath": configPath, "expectedVersion": version,
		}, codexProjectTrustTimeout)
		if err != nil {
			return fmt.Errorf("写入 Codex 项目信任配置：%w", err)
		}
		if result["status"] != "ok" || firstString(result, "version") == "" || !codexdesktop.SameProjectDirectory(firstString(result, "filePath"), configPath) {
			return errors.New("Codex 未确认任务目录的信任设置已生效")
		}
		read, err = session.request(ctx, cfg, "config/read", map[string]any{"includeLayers": false}, codexProjectTrustTimeout)
		if err != nil {
			return fmt.Errorf("核对 Codex 项目信任设置：%w", err)
		}
		trusted, err = codexProjectTrust(read["config"], cwd)
		if err != nil {
			return err
		}
		if !trusted {
			return errors.New("Codex 未确认任务目录的信任设置已生效")
		}
		return nil
	})
}

func readCodexProjectTrust(read map[string]any, configPath, cwd string) (string, bool, error) {
	layers, ok := read["layers"].([]any)
	if !ok {
		return "", false, errors.New("无法读取 Codex 项目信任配置层")
	}
	var version string
	for _, value := range layers {
		layer, _ := value.(map[string]any)
		name, ok := layer["name"].(map[string]any)
		if !ok {
			return "", false, errors.New("无法识别 Codex 项目信任配置层")
		}
		if name["type"] == "user" && name["profile"] == nil && codexdesktop.SameProjectDirectory(firstString(name, "file"), configPath) {
			if version != "" {
				return "", false, errors.New("Codex 返回了多个用户配置版本")
			}
			version = firstString(layer, "version")
		}
		if _, err := codexProjectTrust(layer["config"], cwd); err != nil {
			return "", false, err
		}
	}
	trusted, err := codexProjectTrust(read["config"], cwd)
	if err != nil || trusted {
		return version, trusted, err
	}
	if version == "" {
		return "", false, errors.New("无法确认 Codex 桌面端用户配置版本")
	}
	return version, false, nil
}

func codexProjectTrust(config any, cwd string) (bool, error) {
	values, ok := config.(map[string]any)
	if !ok {
		return false, errors.New("无法识别 Codex 项目信任配置")
	}
	if values["projects"] == nil {
		return false, nil
	}
	projects, ok := values["projects"].(map[string]any)
	if !ok {
		return false, errors.New("无法识别 Codex 项目信任配置")
	}
	cwdIdentity := codexProjectTrustPath(cwd)
	trusted := false
	for path, value := range projects {
		if !filepath.IsAbs(path) {
			continue
		}
		if !within(codexProjectTrustPath(path), cwdIdentity) {
			continue
		}
		project, ok := value.(map[string]any)
		if !ok {
			return false, errors.New("无法识别 Codex 已有的项目信任设置")
		}
		switch project["trust_level"] {
		case nil:
		case "trusted":
			trusted = trusted || path == cwd
		case "untrusted":
			return false, errors.New("Codex 已将该任务目录或其上级项目设为不受信任")
		default:
			return false, errors.New("无法识别 Codex 已有的项目信任级别")
		}
	}
	return trusted, nil
}

func codexProjectTrustPath(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS != "windows" {
		return path
	}
	// Check explicit distrust even under a differently cased Windows key.
	path = strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, path)
	if unc, ok := strings.CutPrefix(path, `\\?\unc\`); ok {
		return `\\` + unc
	}
	return strings.TrimPrefix(path, `\\?\`)
}
