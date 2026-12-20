//go:build windows

package codexdesktop

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type windowsCloseFixture struct {
	windowsCodexPlatform
	identity  AppIdentity
	findCalls int
}

func (f *windowsCloseFixture) Discover(context.Context) (AppIdentity, error) {
	return f.identity, nil
}

func (f *windowsCloseFixture) Find(ctx context.Context, identity AppIdentity) ([]ProcessHandle, error) {
	f.findCalls++
	if f.findCalls > 2 {
		return nil, windows.ERROR_ACCESS_DENIED
	}
	return f.windowsCodexPlatform.Find(ctx, identity)
}

func TestWindowsCodexCloseConfirmsExactProcessWithoutRescanning(t *testing.T) {
	identity := testWindowsCodexExecutable(t)
	ctx := t.Context()
	pid := startTestCodexProcess(t, ctx, identity)
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)

	fixture := &windowsCloseFixture{identity: identity}
	service := New(fixture)
	status := service.Status(ctx)
	if status.State != StateRunning {
		t.Fatalf("expected a running desktop: %+v", status)
	}
	if err := service.Close(ctx, status.Identity); err != nil {
		t.Fatalf("could not confirm the desktop closed: %v", err)
	}
	if !windowsProcessExited(process) {
		t.Fatal("close returned before the confirmed desktop exited")
	}
	if fixture.findCalls != 2 {
		t.Fatalf("close scanned beyond the initial identity confirmation: %d finds", fixture.findCalls)
	}
}

func TestWindowsCodexCloseTimesOutWithVerifiedWindowStillOpen(t *testing.T) {
	identity := testWindowsCodexExecutable(t)
	ctx := t.Context()
	pid := startTestCodexProcess(t, ctx, identity, "--visible")
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)

	fixture := &windowsCloseFixture{identity: identity}
	service := New(fixture)
	service.stopTimeout = 2500 * time.Millisecond
	status := service.Status(ctx)
	if status.State != StateRunning {
		t.Fatalf("expected a running desktop: %+v", status)
	}
	if err := service.Close(ctx, status.Identity); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close should wait for the desktop to exit: %v", err)
	}
	if windowsProcessExited(process) {
		t.Fatal("close ended an instance that kept a visible window")
	}
}
