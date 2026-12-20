//go:build windows

package codexdesktop

import (
	"context"
	"debug/pe"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

const (
	windowsCodexName   = "OpenAI.Codex"
	windowsCodexFamily = "OpenAI.Codex_2p2nqsd0c76g0"
)

type windowsCodexPlatform struct{}

// The desktop status probe already verifies the Store package once per
// minute. Share only its location, never conversation or account data.
type observedCodexPackage struct {
	location string
	at       time.Time
}

var recentCodexPackage atomic.Pointer[observedCodexPackage]

func NewPlatform() Platform { return windowsCodexPlatform{} }

// Discover the registered Store package for the interactive user. Use its
// public manifest entry to separate the desktop from its bundled CLI and hosts.
func (windowsCodexPlatform) Discover(ctx context.Context) (AppIdentity, error) {
	command, err := windowsCodexPowerShell(ctx, windowsCodexDiscoverScript)
	if err != nil {
		return AppIdentity{}, err
	}
	output, err := command.Output()
	if ctx.Err() != nil {
		return AppIdentity{}, ctx.Err()
	}
	if err != nil {
		return AppIdentity{}, fmt.Errorf("读取 Codex 安装包失败：%w", err)
	}
	data := strings.TrimSpace(strings.TrimPrefix(string(output), "\ufeff"))
	if data == "null" {
		recentCodexPackage.Store(nil)
		return AppIdentity{}, ErrNotInstalled
	}
	var pkg struct {
		Name, Family, Location string
	}
	if err := json.Unmarshal([]byte(data), &pkg); err != nil {
		return AppIdentity{}, fmt.Errorf("无法解析 Codex 安装包信息：%w", err)
	}
	if pkg.Name != windowsCodexName || pkg.Family != windowsCodexFamily {
		return AppIdentity{}, errors.New("无法确认 Codex 安装包身份")
	}
	app, err := windowsCodexIdentity(pkg.Location)
	if err == nil {
		recentCodexPackage.Store(&observedCodexPackage{pkg.Location, time.Now()})
	}
	return app, err
}

func windowsCodexIdentity(location string) (AppIdentity, error) {
	if !filepath.IsAbs(location) {
		return AppIdentity{}, errors.New("Codex 安装位置无效")
	}
	manifest, err := os.Open(filepath.Join(location, "AppxManifest.xml"))
	if err != nil {
		return AppIdentity{}, fmt.Errorf("读取 Codex 安装清单失败：%w", err)
	}
	defer manifest.Close()
	return windowsIdentityFromManifest(location, manifest, windowsCodexGUI)
}

var windowsAppID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9.]{0,63}$`)

func windowsIdentityFromManifest(location string, manifest io.Reader, gui func(string) bool) (AppIdentity, error) {
	var pkg struct {
		XMLName  xml.Name `xml:"Package"`
		Identity struct {
			Name string `xml:"Name,attr"`
		}
		Applications []struct {
			ID             string `xml:"Id,attr"`
			Executable     string `xml:"Executable,attr"`
			VisualElements *struct {
				AppListEntry string `xml:"AppListEntry,attr"`
			} `xml:"VisualElements"`
		} `xml:"Applications>Application"`
	}
	if err := xml.NewDecoder(io.LimitReader(manifest, 1<<20)).Decode(&pkg); err != nil {
		return AppIdentity{}, fmt.Errorf("无法解析 Codex 安装清单：%w", err)
	}
	if pkg.Identity.Name != windowsCodexName {
		return AppIdentity{}, errors.New("Codex 安装清单的包身份不符")
	}
	var main, alternative AppIdentity
	alternatives := 0
	for _, entry := range pkg.Applications {
		if entry.VisualElements == nil || strings.EqualFold(entry.VisualElements.AppListEntry, "none") || !windowsAppID.MatchString(entry.ID) {
			continue
		}
		relative := filepath.FromSlash(entry.Executable)
		base := filepath.Base(relative)
		if !filepath.IsLocal(relative) || (!strings.EqualFold(base, "Codex.exe") && !strings.EqualFold(base, "ChatGPT.exe")) {
			continue
		}
		path := filepath.Join(location, relative)
		if !gui(path) {
			continue
		}
		candidate := AppIdentity{
			Executable: path, WorkingDirectory: filepath.Dir(path), PackageName: windowsCodexName,
			PackageFamily: windowsCodexFamily, ApplicationID: entry.ID,
		}
		if entry.ID == "App" {
			if main.Executable != "" {
				return AppIdentity{}, errors.New("Codex 安装清单含有重复的桌面入口")
			}
			main = candidate
			continue
		}
		alternative, alternatives = candidate, alternatives+1
	}
	if main.Executable != "" {
		return main, nil
	}
	if alternatives == 1 {
		return alternative, nil
	}
	return AppIdentity{}, errors.New("Codex 安装清单未提供唯一可用的桌面入口")
}

func windowsCodexGUI(path string) bool {
	return windowsExecutableSubsystem(path, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
}

func windowsExecutableSubsystem(path string, subsystem uint16) bool {
	executable, err := pe.Open(path)
	if err != nil {
		return false
	}
	defer executable.Close()
	switch header := executable.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return header.Subsystem == subsystem
	case *pe.OptionalHeader32:
		return header.Subsystem == subsystem
	default:
		return false
	}
}

func discoverBundledCLI(ctx context.Context) (string, error) {
	app, err := (windowsCodexPlatform{}).Discover(ctx)
	if err != nil {
		return "", err
	}
	return windowsBundledCLI(app)
}

// ChatListCLI avoids starting a second PowerShell for a read-only lookup.
// Recheck the manifest and both executables, and rediscover on any miss.
// First-message and project-trust operations still use full discovery.
func ChatListCLI(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if pkg := recentCodexPackage.Load(); pkg != nil && time.Since(pkg.at) < 90*time.Second {
		if app, err := windowsCodexIdentity(pkg.location); err == nil {
			if command, err := windowsBundledCLI(app); err == nil {
				return command, nil
			}
		}
	}
	return BundledCLI(ctx)
}

func windowsBundledCLI(app AppIdentity) (string, error) {
	return selectBundledCLI(filepath.Dir(app.Executable), []string{filepath.Join("resources", "codex.exe")}, func(path string) bool {
		return windowsExecutableSubsystem(path, pe.IMAGE_SUBSYSTEM_WINDOWS_CUI)
	})
}

func windowsCodexPowerShell(ctx context.Context, script string) (*exec.Cmd, error) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	script = `[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
` + script
	codeUnits := utf16.Encode([]rune(script))
	data := make([]byte, len(codeUnits)*2)
	for i, unit := range codeUnits {
		data[i*2], data[i*2+1] = byte(unit), byte(unit>>8)
	}
	cmd := exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-NoLogo", "-EncodedCommand", base64.StdEncoding.EncodeToString(data))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd, nil
}

const windowsCodexDiscoverScript = `$package = Get-AppxPackage -Name OpenAI.Codex | Sort-Object Version -Descending | Select-Object -First 1
if (-not $package) { 'null'; exit }
[pscustomobject]@{ name = [string]$package.Name; family = [string]$package.PackageFamilyName; location = [string]$package.InstallLocation } | ConvertTo-Json -Compress`
