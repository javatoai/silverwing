package codexdesktop

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const darwinCodexBundleID = "com.openai.codex"

// Discover uses the standard installation locations and the Spotlight fallback
// from Proxy Start. A running copy takes precedence if it matches its bundle.
func (darwinPlatform) Discover(ctx context.Context) (AppIdentity, error) {
	if err := ctx.Err(); err != nil {
		return AppIdentity{}, err
	}
	if running, err := darwinCodexApplications(); err == nil {
		for _, app := range running {
			if _, err := darwinCodexProcessInfo(app.pid); err != nil {
				continue
			}
			identity, err := readDarwinCodexBundle(ctx, app.bundle)
			if err == nil && darwinSameExecutable(identity.Executable, app.executable) {
				return identity, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return AppIdentity{}, err
	}
	roots := []string{"/Applications"}
	if userHome, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(userHome, "Applications"))
	}
	var invalidInstallation error
	for _, root := range roots {
		for _, name := range []string{"Codex.app", "ChatGPT.app"} {
			identity, err := readDarwinCodexBundle(ctx, filepath.Join(root, name))
			if err == nil {
				return identity, nil
			}
			if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrNotInstalled) {
				invalidInstallation = err
			}
		}
	}
	output, err := exec.CommandContext(ctx, "/usr/bin/mdfind", "-0", "kMDItemCFBundleIdentifier == 'com.openai.codex'").Output()
	if ctx.Err() != nil {
		return AppIdentity{}, ctx.Err()
	}
	if err != nil {
		return AppIdentity{}, fmt.Errorf("搜索 Codex 应用失败：%w", err)
	}
	for bundle := range strings.SplitSeq(string(output), "\x00") {
		if bundle == "" {
			continue
		}
		identity, err := readDarwinCodexBundle(ctx, bundle)
		if err == nil {
			return identity, nil
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrNotInstalled) {
			invalidInstallation = err
		}
	}
	if ctx.Err() != nil {
		return AppIdentity{}, ctx.Err()
	}
	if invalidInstallation != nil {
		return AppIdentity{}, invalidInstallation
	}
	return AppIdentity{}, ErrNotInstalled
}

func readDarwinCodexBundle(ctx context.Context, bundle string) (AppIdentity, error) {
	if err := ctx.Err(); err != nil {
		return AppIdentity{}, err
	}
	if !filepath.IsAbs(bundle) || !strings.EqualFold(filepath.Ext(bundle), ".app") {
		return AppIdentity{}, ErrNotInstalled
	}
	bundle, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		return AppIdentity{}, err
	}
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	output, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "xml1", "-o", "-", "--", plist).Output()
	if err != nil {
		if ctx.Err() != nil {
			return AppIdentity{}, ctx.Err()
		}
		return AppIdentity{}, fmt.Errorf("读取 macOS 应用信息失败：%w", err)
	}
	return darwinCodexIdentity(bundle, output)
}

func darwinCodexIdentity(bundle string, plist []byte) (AppIdentity, error) {
	var info struct {
		XMLName xml.Name `xml:"plist"`
		Dict    *struct {
			Fields []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(plist, &info); err != nil || info.Dict == nil {
		return AppIdentity{}, errors.New("macOS 应用信息格式无效")
	}
	fields := info.Dict.Fields
	var bundleID, executableName string
	for index := 0; index+1 < len(fields); index++ {
		key, value := fields[index], fields[index+1]
		if key.XMLName.Local != "key" || value.XMLName.Local != "string" {
			continue
		}
		switch key.Value {
		case "CFBundleIdentifier":
			bundleID = value.Value
		case "CFBundleExecutable":
			executableName = value.Value
		}
		index++
	}
	if bundleID != darwinCodexBundleID {
		return AppIdentity{}, ErrNotInstalled
	}
	if !darwinCodexMainName(executableName) {
		return AppIdentity{}, errors.New("Codex 应用包缺少有效的桌面程序入口")
	}
	entry := filepath.Join(bundle, "Contents", "MacOS", executableName)
	executable, err := filepath.EvalSymlinks(entry)
	if err != nil || darwinCodexBundleForExecutable(executable) != bundle {
		return AppIdentity{}, errors.New("Codex 桌面程序入口不可用")
	}
	stat, err := os.Stat(executable)
	if err != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0o111 == 0 {
		return AppIdentity{}, errors.New("Codex 桌面程序入口不可执行")
	}
	return AppIdentity{
		Executable: executable, WorkingDirectory: bundle,
		PackageName: bundleID, PackageFamily: bundleID, ApplicationID: executableName,
	}, nil
}

func darwinCodexMainName(name string) bool {
	return strings.EqualFold(name, "Codex") || strings.EqualFold(name, "ChatGPT")
}

func darwinCodexBundleForExecutable(path string) string {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !darwinCodexMainName(filepath.Base(path)) {
		return ""
	}
	macOS := filepath.Dir(path)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" || !strings.EqualFold(filepath.Ext(bundle), ".app") {
		return ""
	}
	return bundle
}

func darwinSameExecutable(executable, appExecutable string) bool {
	resolved, err := filepath.EvalSymlinks(appExecutable)
	return err == nil && executable == resolved
}
