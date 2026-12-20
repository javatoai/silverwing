//go:build windows

package codexdesktop

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/codexprotocol"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 2 && os.Args[1] == "--fixture-codex-resident" {
		if len(os.Args) == 3 && os.Args[2] == "--exit" {
			return
		}
		if len(os.Args) == 3 && os.Args[2] == "--visible" {
			// The fixture simulates a window that stays open after WM_CLOSE. It
			// is visible to Win32 but positioned offscreen, and never activates.
			runtime.LockOSThread()
			if err := openTestCodexWindow(); err != nil {
				fmt.Fprintln(os.Stdout, err)
				os.Exit(1)
			}
		}
		fmt.Fprintln(os.Stdout, "ready")
		time.Sleep(time.Minute)
		return
	}
	if handled, err := HandlePackagedLaunch(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if handled, err := runWindowsCodexProxyFixture(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func testWindowsCodexExecutable(t *testing.T) AppIdentity {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	location := t.TempDir()
	fixture := filepath.Join(location, "ChatGPT.exe")
	if err := os.WriteFile(fixture, data, 0700); err != nil {
		t.Fatal(err)
	}
	return AppIdentity{Executable: fixture, WorkingDirectory: location, PackageName: windowsCodexName, PackageFamily: windowsCodexFamily, ApplicationID: "App"}
}

func startTestCodexProcess(t *testing.T, ctx context.Context, identity AppIdentity, fixtureArgs ...string) int {
	t.Helper()
	args := append([]string{"--fixture-codex-resident"}, fixtureArgs...)
	child := exec.CommandContext(ctx, identity.Executable, args...)
	child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("isolated desktop fixture did not become ready: %q, %v", line, err)
	}
	return child.Process.Pid
}

func TestWindowsCodexClosesOnlyVerifiedBackgroundRoot(t *testing.T) {
	identity := testWindowsCodexExecutable(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rootPID := startTestCodexProcess(t, ctx, identity)
	rendererPID := startTestCodexProcess(t, ctx, identity, "--type=renderer")
	platform := NewPlatform()
	roots, err := platform.Find(ctx, identity)
	if err != nil || len(roots) != 1 || roots[0].PID != rootPID {
		t.Fatalf("could not identify the isolated desktop fixture: %v, %v", roots, err)
	}
	stale := roots[0]
	stale.StartedAt = stale.StartedAt.Add(time.Second)
	if err := platform.Stop(ctx, identity, []ProcessHandle{stale}); err == nil {
		t.Fatal("accepted a stale process confirmation")
	}
	if err := platform.Stop(ctx, identity, roots); err != nil {
		t.Fatal(err)
	}
	for {
		remaining, err := platform.Find(ctx, identity)
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the verified background instance did not exit")
		case <-time.After(40 * time.Millisecond):
		}
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(rendererPID))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if windowsProcessExited(handle) {
		t.Fatal("desktop exit affected a renderer process outside the confirmed roots")
	}
}

func TestWindowsCodexKeepsVisibleWindowAfterGracePeriod(t *testing.T) {
	identity := testWindowsCodexExecutable(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pid := startTestCodexProcess(t, ctx, identity, "--visible")
	platform := NewPlatform()
	roots, err := platform.Find(ctx, identity)
	if err != nil || len(roots) != 1 || roots[0].PID != pid {
		t.Fatalf("could not identify the isolated desktop fixture: %v, %v", roots, err)
	}
	if err := platform.Stop(ctx, identity, roots); err != nil {
		t.Fatal(err)
	}
	if roots, err := platform.Find(ctx, identity); err != nil || len(roots) != 1 || roots[0].PID != pid {
		t.Fatalf("a process with an active window was force-closed: %v, %v", roots, err)
	}
}

func openTestCodexWindow() error {
	const (
		toolWindow   = 0x00000080
		noActivate   = 0x08000000
		popupVisible = 0x90000000
	)
	class, _ := windows.UTF16PtrFromString("STATIC")
	offscreen := int32(-20000)
	create := windowsUserDLL.NewProc("CreateWindowExW")
	hwnd, _, err := create.Call(toolWindow|noActivate, uintptr(unsafe.Pointer(class)), 0, popupVisible,
		uintptr(offscreen), uintptr(offscreen), 16, 16, 0, 0, 0, 0)
	if hwnd == 0 {
		return fmt.Errorf("creating isolated desktop test window: %w", err)
	}
	return nil
}

func TestWindowsCodexDiscoversPublicDesktopEntry(t *testing.T) {
	const manifest = `<Package xmlns="urn:test" xmlns:uap="urn:visual">
  <Identity Name="OpenAI.Codex"/>
  <Applications>
    <Application Id="CoreHost" Executable="app/resources/codex-code-mode-host.exe"><uap:VisualElements/></Application>
    <Application Id="HiddenAlias" Executable="app/resources/codex.exe"><uap:VisualElements AppListEntry="none"/></Application>
    <Application Id="CLI" Executable="app/resources/codex.exe"><uap:VisualElements/></Application>
    <Application Id="App" Executable="app/ChatGPT.exe"><uap:VisualElements/></Application>
  </Applications>
</Package>`
	location := t.TempDir()
	identity, err := windowsIdentityFromManifest(location, strings.NewReader(manifest), func(path string) bool {
		return strings.EqualFold(filepath.Base(path), "ChatGPT.exe")
	})
	if err != nil {
		t.Fatal(err)
	}
	if identity.Executable != filepath.Join(location, "app", "ChatGPT.exe") || identity.ApplicationID != "App" || !validWindowsCodexIdentity(identity) {
		t.Fatalf("unexpected Codex desktop identity: %+v", identity)
	}
	for _, invalid := range []string{
		strings.Replace(manifest, "OpenAI.Codex", "OpenAI.Chat", 1),
		strings.Replace(manifest, "app/ChatGPT.exe", "../ChatGPT.exe", 1),
		strings.Replace(manifest, "app/ChatGPT.exe", `C:\External\ChatGPT.exe`, 1),
	} {
		if _, err := windowsIdentityFromManifest(location, strings.NewReader(invalid), func(path string) bool {
			return strings.EqualFold(filepath.Base(path), "ChatGPT.exe")
		}); err == nil {
			t.Fatal("accepted a mismatched package or desktop entry outside the package")
		}
	}
}

func TestWindowsCodexExcludesChromiumChildren(t *testing.T) {
	for _, test := range []struct {
		line string
		root bool
	}{
		{`"C:\Program Files\WindowsApps\Codex\ChatGPT.exe" --proxy-server=http://127.0.0.1:7897`, true},
		{`"C:\Program Files\WindowsApps\Codex\ChatGPT.exe" --type=renderer --renderer-client-id=4`, false},
		{`"C:\Program Files\WindowsApps\Codex\ChatGPT.exe" --type gpu-process`, false},
	} {
		root, err := windowsCodexRootCommand(test.line)
		if err != nil || root != test.root {
			t.Fatalf("desktop role = %t, %v for %q", root, err, test.line)
		}
	}
	if line, err := windowsProcessCommandLine(windows.CurrentProcess()); err != nil || line == "" {
		t.Fatalf("cannot read process arguments through the limited Windows handle: %v", err)
	}
}

func TestWindowsCodexLaunchConfirmsProxyForDesktopRoot(t *testing.T) {
	const endpoint = "http://127.0.0.1:7897"
	const bypass = "localhost,*.local"
	for _, tc := range []struct {
		name     string
		args     []string
		existing bool
		want     string
	}{
		{name: "launch with proxy", args: []string{"--proxy-server=" + endpoint, "--proxy-bypass-list=" + bypass}},
		{name: "external launch with same proxy", args: []string{"--proxy-server=" + endpoint, "--proxy-bypass-list=" + bypass}, existing: true},
		{name: "external launch without proxy", existing: true, want: "Codex 已在运行，启动参数与当前网络代理设置不一致"},
		{name: "launch without configured bypass", args: []string{"--proxy-server=" + endpoint}, want: "Codex 已启动，但启动参数与当前网络代理设置不一致"},
		{name: "proxy explicitly disabled", args: []string{"--proxy-server=" + endpoint, "--proxy-bypass-list=" + bypass, "--no-proxy-server"}, want: "Codex 已启动，但启动参数与当前网络代理设置不一致"},
		{name: "positional text is not a switch", args: []string{"proxy-server=" + endpoint, "--proxy-bypass-list=" + bypass}, want: "Codex 已启动，但启动参数与当前网络代理设置不一致"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity := testWindowsCodexExecutable(t)
			spec, err := NewLaunchSpec(identity, endpoint, bypass)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			pid := startTestCodexProcess(t, ctx, identity, tc.args...)
			err = confirmWindowsCodexLaunch(ctx, spec, windowsLaunchReply{PID: uint32(pid), Existing: tc.existing})
			if tc.want == "" && err == nil || err != nil && err.Error() == tc.want {
				return
			}
			t.Fatalf("launch confirmation = %v, want %q", err, tc.want)
		})
	}
}

func TestWindowsCodexLaunchAllowsOnlyVerifiedHandoff(t *testing.T) {
	identity := testWindowsCodexExecutable(t)
	spec, err := NewLaunchSpec(identity, "http://127.0.0.1:7897", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	exiting := exec.CommandContext(ctx, identity.Executable, "--fixture-codex-resident", "--exit")
	exiting.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := exiting.Run(); err != nil {
		t.Fatal(err)
	}
	reply := windowsLaunchReply{PID: uint32(exiting.Process.Pid)}
	startTestCodexProcess(t, ctx, identity, "--type=renderer", spec.Arguments[0])
	wait, stop := context.WithTimeout(ctx, 150*time.Millisecond)
	err = confirmWindowsCodexLaunch(wait, spec, reply)
	stop()
	if err == nil || err.Error() != "Codex 桌面进程在启动后退出，请在 Codex 中检查启动错误" {
		t.Fatalf("exited process with only a Chromium child = %v", err)
	}
	startTestCodexProcess(t, ctx, identity, spec.Arguments...)
	if err := confirmWindowsCodexLaunch(ctx, spec, reply); err != nil {
		t.Fatalf("could not verify replacement desktop process: %v", err)
	}
}

func TestWindowsCodexLaunchPipeRoundTrip(t *testing.T) {
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(nonce[:])
	server, err := createWindowsLaunchPipe(id, login)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(server)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	connected := make(chan error, 1)
	go func() { connected <- connectWindowsLaunchPipe(ctx, server, nil) }()
	client, openErr := openWindowsLaunchPipe(id)
	if openErr == nil {
		defer func() {
			if client != 0 {
				windows.CloseHandle(client)
			}
		}()
	} else {
		cancel()
	}
	if connectErr := <-connected; connectErr != nil || openErr != nil {
		t.Fatalf("pipe connection failed: client=%v server=%v", openErr, connectErr)
	}
	want := windowsLaunchRequest{Endpoint: "http://127.0.0.1:7897", NoProxy: "localhost,*.local", Target: [32]byte{1, 2, 3}}
	if err := writeWindowsLaunchMessage(ctx, server, want); err != nil {
		t.Fatal(err)
	}
	var got windowsLaunchRequest
	if err := readWindowsLaunchMessage(ctx, client, &got); err != nil || want != got {
		t.Fatalf("unexpected launch request %+v, %v", got, err)
	}
	wantReply := windowsLaunchReply{PID: 42, Existing: true}
	if err := writeWindowsLaunchMessage(ctx, client, wantReply); err != nil {
		t.Fatal(err)
	}
	// The helper releases its side after the receipt. The caller can still
	// retrieve it even if its polling tick falls after the helper exits.
	windows.CloseHandle(client)
	client = 0
	var reply windowsLaunchReply
	if err := readWindowsLaunchMessage(ctx, server, &reply); err != nil || reply != wantReply {
		t.Fatalf("lost launch receipt: %+v, %v", reply, err)
	}
}

func TestWindowsCodexHelperRejectsUnboundedArguments(t *testing.T) {
	if handled, err := HandlePackagedLaunch([]string{"--page", "settings"}); handled || err != nil {
		t.Fatalf("consumed regular Silverwing flags: %t, %v", handled, err)
	}
	for _, args := range [][]string{
		{windowsLaunchHelperFlag},
		{windowsLaunchHelperFlag, `C:\proxy-start-credentials.json`},
		{windowsLaunchHelperFlag, strings.Repeat("a", 32), "--extra"},
	} {
		if handled, err := HandlePackagedLaunch(args); !handled || err == nil {
			t.Fatalf("accepted unexpected package helper arguments: %v", args)
		}
	}
}

// This opt-in test only reads the desktop registration and processes.
func TestWindowsCodexInstalledReadOnly(t *testing.T) {
	if os.Getenv("SILVERWING_CODEX_WINDOWS_READ_ONLY_TEST") != "1" {
		t.Skip("requires the Windows Store Codex package")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	platform := NewPlatform()
	app, err := platform.Discover(ctx)
	if errors.Is(err, ErrNotInstalled) {
		t.Skip("Windows Store Codex is not installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	roots, err := platform.Find(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		if root.StartedAt.IsZero() || root.PID <= 0 || !sameWindowsPath(root.Executable, app.Executable) {
			t.Fatalf("unverified desktop process: %+v", root)
		}
	}
	t.Logf("Store desktop entry %s, confirmed main processes: %d", filepath.Base(app.Executable), len(roots))
}

// Exercises real package activation and the package-scoped helper without
// launching Codex. The helper rejects an invalid target receipt before acting.
func TestWindowsCodexPackagedHelperReadOnly(t *testing.T) {
	if os.Getenv("SILVERWING_CODEX_WINDOWS_READ_ONLY_TEST") != "1" {
		t.Skip("requires the Windows Store Codex package")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	app, err := NewPlatform().Discover(ctx)
	if errors.Is(err, ErrNotInstalled) {
		t.Skip("Windows Store Codex is not installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	// Both the endpoint and target are invalid. No combination of a package
	// resolution or environment difference can reach the desktop start call.
	elevated, err := codexprotocol.CurrentProcessElevated()
	if err != nil {
		t.Fatal(err)
	}
	relay := buildWindowsCodexGUIRelayFixture(t, ctx)
	currentRelay := ""
	if elevated {
		currentRelay = relay
	}
	for _, test := range []struct {
		name  string
		relay string
	}{{"current token", currentRelay}, {"desktop token", relay}} {
		t.Run(test.name, func(t *testing.T) {
			_, err := invokeWindowsPackageLaunchWithDesktop(ctx, app, windowsLaunchRequest{}, test.relay)
			if err == nil || err.Error() != "Codex 安装信息已变化，请重新检测" {
				t.Fatalf("package helper did not verify the target receipt: %v", err)
			}
		})
	}
}
