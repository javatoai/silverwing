// Package codexdesktop manages the installed Codex desktop application for the
// current user. Standalone Codex CLI processes do not participate.
package codexdesktop

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

const (
	StateRunning      = "running"
	StateStopped      = "stopped"
	StateNotInstalled = "not-installed"
	StateUnknown      = "unknown"
	StateUnsupported  = "unsupported"

	detectionTimeout = 12 * time.Second
	operationTimeout = 40 * time.Second
)

var (
	ErrNotInstalled = errors.New("未找到 Codex 桌面端，请安装后重新检测")
	ErrUnsupported  = errors.New("当前系统不支持管理 Codex 桌面端")

	errProcessChanged = errors.New("Codex 已经退出或实例发生变化，请重新检测后确认")
)

type AppIdentity struct {
	Executable       string
	WorkingDirectory string
	PackageName      string
	PackageFamily    string
	ApplicationID    string
}

type ProcessHandle struct {
	PID        int
	ParentPID  int
	StartedAt  time.Time
	Executable string
}

type LaunchSpec struct {
	Wake             bool
	Identity         AppIdentity
	Endpoint         string
	NoProxy          string
	Arguments        []string
	Environment      map[string]string
	UnsetEnvironment []string
}

// Find returns only identifiable desktop roots, including ones started outside
// Silverwing. Stop requests exit only for the given, revalidated roots.
type Platform interface {
	Discover(context.Context) (AppIdentity, error)
	Find(context.Context, AppIdentity) ([]ProcessHandle, error)
	Start(context.Context, LaunchSpec) error
	Stop(context.Context, AppIdentity, []ProcessHandle) error
}

type Status struct {
	State    string `json:"state"`
	Message  string `json:"message,omitempty"`
	Identity string `json:"identity,omitempty"`
}

type Service struct {
	platform     Platform
	operation    chan struct{}
	probeProxy   func(context.Context, string) error
	stopTimeout  time.Duration
	startTimeout time.Duration
	pollInterval time.Duration
}

func New(platform Platform) *Service {
	return &Service{
		platform:     platform,
		operation:    make(chan struct{}, 1),
		probeProxy:   checkProxyPort,
		stopTimeout:  8 * time.Second,
		startTimeout: 5 * time.Second,
		pollInterval: 100 * time.Millisecond,
	}
}

func (s *Service) Status(ctx context.Context) Status {
	ctx, cancel := context.WithTimeout(ctx, detectionTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return unavailableStatus(err)
	}
	defer s.release()

	app, processes, err := s.observe(ctx)
	if err != nil {
		return unavailableStatus(err)
	}
	if len(processes) == 0 {
		return Status{State: StateStopped}
	}
	identity, err := desktopIdentity(app, processes)
	if err != nil {
		return unavailableStatus(err)
	}
	return Status{State: StateRunning, Identity: identity}
}

func unavailableStatus(err error) Status {
	switch {
	case errors.Is(err, ErrNotInstalled):
		return Status{State: StateNotInstalled, Message: ErrNotInstalled.Error()}
	case errors.Is(err, ErrUnsupported):
		return Status{State: StateUnsupported, Message: ErrUnsupported.Error()}
	default:
		return Status{State: StateUnknown, Message: fmt.Sprintf("无法检测 Codex 桌面端：%v", err)}
	}
}

func (s *Service) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.operation <- struct{}{}:
		if err := ctx.Err(); err != nil {
			s.release()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) release() { <-s.operation }

func (s *Service) observe(ctx context.Context) (AppIdentity, []ProcessHandle, error) {
	app, err := s.platform.Discover(ctx)
	if err != nil {
		return AppIdentity{}, nil, err
	}
	if !filepath.IsAbs(app.Executable) {
		return AppIdentity{}, nil, errors.New("无法确认 Codex 桌面程序的可执行路径")
	}
	processes, err := s.find(ctx, app)
	return app, processes, err
}

func (s *Service) find(ctx context.Context, app AppIdentity) ([]ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	roots, err := s.platform.Find(ctx, app)
	if err != nil {
		return nil, err
	}
	for _, root := range roots {
		if root.PID <= 0 || root.StartedAt.IsZero() || !filepath.IsAbs(root.Executable) {
			return nil, errors.New("无法确认 Codex 桌面进程身份")
		}
	}
	return roots, ctx.Err()
}

type processIdentity struct {
	PID        int
	StartedAt  time.Time
	Executable string
}

func processInstance(process ProcessHandle) processIdentity {
	return processIdentity{process.PID, process.StartedAt.UTC(), process.Executable}
}

// The order from the OS and the parent PID can change during a session.
func desktopIdentity(app AppIdentity, processes []ProcessHandle) (string, error) {
	if len(processes) == 0 {
		return "", nil
	}
	roots := make([]processIdentity, len(processes))
	for i, p := range processes {
		roots[i] = processInstance(p)
	}
	slices.SortFunc(roots, func(a, b processIdentity) int { return cmp.Compare(a.PID, b.PID) })
	data, err := json.Marshal(struct {
		App   AppIdentity
		Roots []processIdentity
	}{app, roots})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func confirmProcesses(app AppIdentity, processes []ProcessHandle, expected string) error {
	identity, err := desktopIdentity(app, processes)
	if err == nil && (identity == "" || identity != expected) {
		return errProcessChanged
	}
	return err
}
