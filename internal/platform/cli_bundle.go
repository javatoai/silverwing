package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"silverwing-go/internal/storage"
)

type CLIBundleInstallResult struct {
	Path        string           `json:"path"`
	Replacement string           `json:"replacement,omitempty"`
	PATHMessage string           `json:"pathMessage,omitempty"`
	Status      *CLIBundleStatus `json:"status,omitempty"`
}

type CLIBundleStatus struct {
	CLIPath              string   `json:"cliPath,omitempty"`
	DefaultCLIPath       string   `json:"defaultCLIPath"`
	ExternalCLIPath      string   `json:"externalCLIPath,omitempty"`
	SkillPath            string   `json:"skillPath,omitempty"`
	DefaultSkillPath     string   `json:"defaultSkillPath,omitempty"`
	UninstallToken       string   `json:"uninstallToken,omitempty"`
	BundleUninstallToken string   `json:"bundleUninstallToken,omitempty"`
	UninstallTargets     []string `json:"uninstallTargets,omitempty"`
}

type CLIBundleUninstallResult struct {
	Status       CLIBundleStatus `json:"status"`
	RemovedPath  string          `json:"removedPath"`
	RemovedPaths []string        `json:"removedPaths,omitempty"`
}

type cliBundleLocations struct{ installed, bundled string }

var errCLIBundleInstallChanged = errors.New("安装文件或目标已变化，请重新确认")

func resolveCLIBundleLocations() (cliBundleLocations, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return cliBundleLocations{}, errors.New("无法定位当前用户的主目录")
	}
	executable, err := os.Executable()
	if err != nil {
		return cliBundleLocations{}, err
	}
	name := "sw" + cliExecutableExtension()
	return cliBundleLocations{
		installed: filepath.Join(home, ".local", "bin", name),
		bundled:   filepath.Join(filepath.Dir(executable), name),
	}, nil
}

func cliExecutableExtension() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func (s *Service) cliBundleStatus(ctx context.Context) (CLIBundleStatus, error) {
	if err := ctx.Err(); err != nil {
		return CLIBundleStatus{}, err
	}
	locations, entry, err := resolveCLIBundleTargets()
	if err != nil {
		return CLIBundleStatus{}, err
	}
	status, err := s.readCLIBundleStatusAt(locations, entry)
	return status, errors.Join(err, ctx.Err())
}

func (s *Service) readCLIBundleStatus(locations cliBundleLocations) CLIBundleStatus {
	entry, _ := cliBundleSkillPath()
	status, _ := s.readCLIBundleStatusAt(locations, entry)
	return status
}

func (s *Service) readCLIBundleStatusAt(locations cliBundleLocations, entry string) (CLIBundleStatus, error) {
	status := CLIBundleStatus{DefaultCLIPath: locations.installed, DefaultSkillPath: entry}
	files, err := readManagedCLIBundle(locations, entry)
	if file := files.cli; file.path != "" {
		status.CLIPath = file.path
		status.UninstallToken = file.uninstallToken()
		status.UninstallTargets = append(status.UninstallTargets, file.path)
	}
	if found, err := exec.LookPath("sw"); err == nil && filepath.IsAbs(found) && !sameCLIBundlePath(found, status.CLIPath) {
		status.ExternalCLIPath = filepath.Clean(found)
	}
	for _, file := range files.skill {
		status.UninstallTargets = append(status.UninstallTargets, file.path)
		if sameCLIBundlePath(file.path, entry) && file.digest != sha256.Sum256(nil) {
			status.SkillPath = file.path
		}
	}
	if err == nil {
		status.BundleUninstallToken = files.uninstallToken()
	}
	return status, err
}

func (locations cliBundleLocations) defaultInstallation() (cliBundleFile, error) {
	if sameCLIBundlePath(locations.installed, locations.bundled) {
		return cliBundleFile{}, fmt.Errorf("默认安装位置与安装包随附的 sw 路径相同（%w）", errUnmanagedBundleTarget)
	}
	return inspectCLIBundleFile(locations.installed)
}

func cliBundleSkillPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agents", "skills", "silverwing-tag", "SKILL.md"), nil
}

func (s *Service) installCLIBundle(ctx context.Context, payload map[string]any) (CLIBundleInstallResult, error) {
	if err := requireConfirmed(payload, "安装 Silverwing 工具"); err != nil {
		return CLIBundleInstallResult{}, err
	}
	expected := payloadString(payload, "expectedReplacement")
	switch payloadString(payload, "artifact") {
	case "all":
		locations, entry, err := resolveCLIBundleTargets()
		if err != nil {
			return CLIBundleInstallResult{}, err
		}
		return s.installFullCLIBundle(ctx, locations, entry, expected, registerCLIInstallPath)
	case "cli":
		locations, err := resolveCLIBundleLocations()
		if err != nil {
			return CLIBundleInstallResult{}, err
		}
		return s.installCLIBundleCLI(ctx, locations, expected, registerCLIInstallPath)
	case "skill":
		return installCLISkillBundle(ctx, expected)
	default:
		return CLIBundleInstallResult{}, errors.New("无法识别要安装的 Silverwing 工具")
	}
}

func (s *Service) installCLIBundleCLI(ctx context.Context, locations cliBundleLocations, expected string, registerPath func(context.Context, string) (string, error)) (CLIBundleInstallResult, error) {
	unlock, err := lockCLIBundle(ctx, locations.installed)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	defer unlock()
	old, bundled, data, err := readCLIInstallFiles(locations)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	result, err := s.applyCLIBundleInstall(ctx, locations, old, bundled, data, expected, registerPath)
	if err == nil && result.Replacement == "" {
		status := s.readCLIBundleStatus(locations)
		result.Status = &status
	}
	return result, err
}

func readCLIInstallFiles(locations cliBundleLocations) (old, bundled cliBundleFile, data []byte, err error) {
	old, err = locations.defaultInstallation()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return old, bundled, nil, fmt.Errorf("默认安装位置不可用：%w", err)
	}
	bundled, err = inspectCLIBundleFile(locations.bundled)
	if err != nil {
		return old, bundled, nil, fmt.Errorf("无法验证安装包随附的 sw：%w", err)
	}
	data, err = readBounded(locations.bundled, cliBundleBinaryLimit)
	if err != nil || sha256.Sum256(data) != bundled.digest {
		return old, bundled, nil, fmt.Errorf("无法读取安装包随附的 sw 或文件已变化：%s", locations.bundled)
	}
	return old, bundled, data, nil
}

func (s *Service) applyCLIBundleInstall(ctx context.Context, locations cliBundleLocations, old, bundled cliBundleFile, data []byte, expected string, registerPath func(context.Context, string) (string, error)) (CLIBundleInstallResult, error) {
	current, err := locations.defaultInstallation()
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || current != old {
		return CLIBundleInstallResult{}, errCLIBundleInstallChanged
	}
	result, err := s.installCLIBundleFile(ctx, locations.installed, data, 0o755, expected)
	if err != nil || result.Replacement != "" {
		return result, cliBundleFileError("安装", locations.installed, err)
	}
	if installed, err := inspectCLIBundleFile(result.Path); err != nil || installed.digest != bundled.digest {
		return result, fmt.Errorf("无法验证新安装的 sw：%s", result.Path)
	}
	message, pathErr := registerPath(ctx, locations.installed)
	if pathErr != nil {
		result.PATHMessage = fmt.Sprintf("sw 已安装，终端命令尚未就绪。%v", pathErr)
	} else {
		result.PATHMessage = message
	}
	return result, nil
}

func (s *Service) uninstallCLIBundle(ctx context.Context, payload map[string]any) (CLIBundleUninstallResult, error) {
	if err := requireConfirmed(payload, "卸载 Silverwing 工具"); err != nil {
		return CLIBundleUninstallResult{}, err
	}
	expected := payloadString(payload, "expectedUninstall")
	if payloadString(payload, "artifact") == "all" {
		locations, entry, err := resolveCLIBundleTargets()
		if err != nil {
			return CLIBundleUninstallResult{}, err
		}
		return s.uninstallFullCLIBundle(ctx, locations, entry, expected)
	}
	locations, err := resolveCLIBundleLocations()
	if err != nil {
		return CLIBundleUninstallResult{}, err
	}
	return s.uninstallCLIBundleCLI(ctx, locations, expected)
}

func (s *Service) uninstallCLIBundleCLI(ctx context.Context, locations cliBundleLocations, expected string) (CLIBundleUninstallResult, error) {
	unlock, err := lockCLIBundle(ctx, locations.installed)
	if err != nil {
		return CLIBundleUninstallResult{}, err
	}
	defer unlock()
	file, err := locations.defaultInstallation()
	if err != nil || expected == "" || expected != file.uninstallToken() {
		return CLIBundleUninstallResult{}, errors.New("sw 安装文件已变化，请重新检测后再确认卸载")
	}
	if err := ctx.Err(); err != nil {
		return CLIBundleUninstallResult{}, err
	}
	if err := removeCLIBundleFile(file); err != nil {
		return CLIBundleUninstallResult{}, cliBundleFileError("卸载", file.path, err)
	}
	return CLIBundleUninstallResult{Status: s.readCLIBundleStatus(locations), RemovedPath: file.path}, nil
}

func (s *Service) installCLIBundleFile(ctx context.Context, path string, data []byte, mode os.FileMode, expected string) (CLIBundleInstallResult, error) {
	if len(data) == 0 {
		return CLIBundleInstallResult{}, errors.New("安装文件为空")
	}
	if err := ctx.Err(); err != nil {
		return CLIBundleInstallResult{}, err
	}
	if err := ensureNoExistingSymlinks(path); err != nil {
		return CLIBundleInstallResult{}, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	path = absolute
	lockPath := path
	if runtime.GOOS == "windows" {
		lockPath = strings.ToLower(lockPath)
	}
	lockID := sha256.Sum256([]byte(lockPath))
	unlock, err := storage.AcquireLock(filepath.Join(s.paths.Locks, fmt.Sprintf("cli-bundle-%x.lock", lockID[:12])))
	if err != nil {
		return CLIBundleInstallResult{}, err
	}
	defer unlock()
	if err := ensureNoExistingSymlinks(path); err != nil {
		return CLIBundleInstallResult{}, err
	}
	result := CLIBundleInstallResult{Path: path}
	existing, err := readBounded(path, 64<<20)
	if err != nil && !os.IsNotExist(err) {
		return CLIBundleInstallResult{}, err
	}
	if err == nil && bytes.Equal(existing, data) {
		if runtime.GOOS != "windows" && mode&0o111 != 0 {
			info, err := os.Lstat(path)
			if err != nil {
				return result, err
			}
			if info.Mode().Perm()&0o100 == 0 {
				return result, os.Chmod(path, info.Mode().Perm()|0o100)
			}
		}
		return result, nil
	}
	replacement := ""
	if err == nil {
		replacement = cliBundleFileReplacement(path, sha256.Sum256(existing), sha256.Sum256(data))
	}
	if expected != "" && expected != replacement {
		return CLIBundleInstallResult{}, errCLIBundleInstallChanged
	}
	if replacement != "" && expected == "" {
		result.Replacement = replacement
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return CLIBundleInstallResult{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return CLIBundleInstallResult{}, err
	}
	if err := ensureNoExistingSymlinks(path); err != nil {
		return CLIBundleInstallResult{}, err
	}
	return result, storage.WriteFileAtomic(path, data, mode)
}

func cliBundleFileReplacement(path string, oldDigest, newDigest [sha256.Size]byte) string {
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	binding := fmt.Sprintf("%s\x00%x\x00%x", path, oldDigest, newDigest)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(binding)))
}
