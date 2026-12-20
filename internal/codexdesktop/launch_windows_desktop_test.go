//go:build windows

package codexdesktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/codexprotocol"
	"silverwing-go/internal/process"
)

// This uses Explorer and the installed package to start only the test binary.
// The proxy accepts a single fixture request without forwarding it anywhere.
func TestWindowsCodexDesktopRelayPreservesProxyEnvironment(t *testing.T) {
	if os.Getenv("SILVERWING_CODEX_WINDOWS_READ_ONLY_TEST") != "1" {
		t.Skip("requires the Windows Store Codex package and an interactive desktop")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	app, err := NewPlatform().Discover(ctx)
	if errors.Is(err, ErrNotInstalled) {
		t.Skip("Windows Store Codex is not installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	relay := buildWindowsCodexGUIRelayFixture(t, ctx)
	requests := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requests <- r.URL.String():
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(t.TempDir(), "代理 ' ’.exe")
	if err := os.WriteFile(launcher, binary, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := launchWindowsPackageInUserDesktop(ctx, app, relay, launcher, []string{"--fixture-codex-proxy-helper", proxy.URL}); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-requests:
		if request != windowsProxyFixtureURL {
			t.Fatalf("proxy got %q, want %q", request, windowsProxyFixtureURL)
		}
	case <-ctx.Done():
		t.Fatal("the package fixture did not reach the local proxy")
	}
}

func buildWindowsCodexGUIRelayFixture(t *testing.T, ctx context.Context) string {
	t.Helper()
	relay := filepath.Join(t.TempDir(), "窗口助手 ' ’.exe")
	command := exec.CommandContext(ctx, "go", "build", "-ldflags=-H=windowsgui", "-o", relay, "../../cmd/silverwing-updater")
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build GUI relay: %v\n%s", err, output)
	}
	if !windowsCodexGUI(relay) {
		t.Fatal("the desktop and package relay must use the Windows GUI subsystem")
	}
	return relay
}

const windowsProxyFixtureURL = "http://silverwing-codex-fixture.invalid/relay-marker"

func runWindowsCodexProxyFixture(args []string) (bool, error) {
	if len(args) != 2 {
		return false, nil
	}
	switch args[0] {
	case "--fixture-codex-proxy-helper":
		return true, launchWindowsCodexProxyFixture(args[1])
	case "--fixture-codex-proxy-child":
		return true, checkWindowsCodexProxyFixture(strings.TrimPrefix(args[1], "--proxy-server="))
	default:
		return false, nil
	}
}

func verifyWindowsProxyFixtureContext() error {
	if console, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call(); console != 0 {
		return errors.New("fixture was attached to a console window")
	}
	family, err := windowsProcessPackageFamily(windows.CurrentProcess())
	if err != nil || family != windowsCodexFamily {
		return errors.New("fixture has no Codex package identity")
	}
	elevated, err := codexprotocol.CurrentProcessElevated()
	if err != nil || elevated {
		return errors.New("fixture is not running in the ordinary desktop context")
	}
	return nil
}

func launchWindowsCodexProxyFixture(endpoint string) error {
	if err := verifyWindowsProxyFixtureContext(); err != nil {
		return err
	}
	if !strings.EqualFold(os.Getenv("__COMPAT_LAYER"), "RunAsInvoker") {
		return errors.New("fixture did not enter via the package relay")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	spec, err := NewLaunchSpec(AppIdentity{Executable: self, WorkingDirectory: filepath.Dir(self)}, endpoint, "")
	if err != nil {
		return err
	}
	args := append([]string{"--fixture-codex-proxy-child"}, spec.Arguments...)
	child := process.NewDetachedCommandWithEnvironment(self, args, spec.Environment, append(spec.UnsetEnvironment, "__COMPAT_LAYER"))
	child.Dir = spec.Identity.WorkingDirectory
	child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, NoInheritHandles: true}
	return child.Run()
}

func checkWindowsCodexProxyFixture(endpoint string) error {
	if err := verifyWindowsProxyFixtureContext(); err != nil {
		return err
	}
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		if os.Getenv(name) != endpoint || !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
			return fmt.Errorf("fixture did not inherit %s from the launch spec", name)
		}
	}
	if os.Getenv("__COMPAT_LAYER") != "" || os.Getenv("NO_PROXY") != "" {
		return errors.New("fixture inherited an unrelated proxy bypass or compatibility override")
	}
	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(windowsProxyFixtureURL)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("fixture proxy status: %d", response.StatusCode)
	}
	return nil
}
