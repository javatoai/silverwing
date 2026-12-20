//go:build windows

// Package progressnotify posts local Windows notifications from sw, without
// requiring a running Silverwing window or changing notification preferences.
package progressnotify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	appID        = "Silverwing.TaskProgress"
	appName      = "Silverwing"
	registration = `Software\Classes\AppUserModelId\` + appID
)

// Keep the script constant. Windows passes XML and tag as Unicode environment
// values, never as PowerShell syntax or command-line arguments.
const powershellToastScript = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try {
    [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
    [Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
    [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
    $doc = New-Object Windows.Data.Xml.Dom.XmlDocument
    $doc.LoadXml($env:SW_TOAST_XML)
    $toast = New-Object Windows.UI.Notifications.ToastNotification -ArgumentList $doc
    $toast.Group = 'TaskProgress'
    $toast.Tag = $env:SW_TOAST_TAG
    $notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier($env:SW_TOAST_AUMID)
    if ([int]$notifier.Setting -ne 0) { throw "Windows notification setting is $($notifier.Setting)" }
    $notifier.Show($toast)
} catch {
    $errBytes = [System.Text.Encoding]::UTF8.GetBytes($_.Exception.Message)
    $stderr = [System.Console]::OpenStandardError()
    $stderr.Write($errBytes, 0, $errBytes.Length)
    $stderr.Flush()
    exit 1
}`

func ensureRegistryAUMID() error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, registration, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("注册 Silverwing 通知失败。%w", err)
	}
	defer key.Close()
	cur, _, err := key.GetStringValue("DisplayName")
	if err == nil && cur == appName {
		return nil
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return key.SetStringValue("DisplayName", appName)
}

func toastContent(task, kind, title, id string) (string, string, error) {
	label := ""
	switch kind {
	case "plan":
		label = "新增待办"
	case "blocker":
		label = "新增卡点"
	default:
		return "", "", errors.New("通知仅支持待办和卡点")
	}
	if id == "" || task == "" || title == "" {
		return "", "", errors.New("任务、主题和记录 ID 不能为空")
	}
	digest := sha256.Sum256([]byte(task + "\x00" + kind + "\x00" + id))
	doc, err := buildToastXML(label+" · "+task, title)
	return doc, fmt.Sprintf("%x", digest[:8]), err
}

func Show(ctx context.Context, task, kind, title, id string) error {
	doc, tag, err := toastContent(task, kind, title, id)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = ensureRegistryAUMID(); err != nil {
		return err
	}
	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ps := filepath.Join(sysDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", powershellToastScript)
	cmd.Env = append(cmd.Environ(), "SW_TOAST_AUMID="+appID, "SW_TOAST_TAG="+tag, "SW_TOAST_XML="+doc)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if msg := strings.TrimSpace(string(output)); msg != "" {
		return fmt.Errorf("%w · %s", err, msg)
	}
	return err
}

func buildToastXML(heading, body string) (string, error) {
	var buf bytes.Buffer
	buf.WriteString(`<toast><visual><binding template="ToastGeneric"><text>`)
	if err := xml.EscapeText(&buf, []byte(heading)); err != nil {
		return "", err
	}
	buf.WriteString(`</text><text>`)
	if err := xml.EscapeText(&buf, []byte(body)); err != nil {
		return "", err
	}
	buf.WriteString(`</text></binding></visual></toast>`)
	return buf.String(), nil
}
