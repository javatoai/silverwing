package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"silverwing-go/internal/storage"
)

// Supervision is deliberately stored outside the importable project config:
// importing a workspace or upgrading must never opt a profile into sending data.
type Options struct {
	Directory, CodexHome, Exe string
	Resolve                   func(context.Context, string, string) (Target, error)
	Notify                    func(Record)
	Review                    Reviewer
	Send                      Sender
}

type Provider string

const (
	ProviderCodex    Provider = "codex"
	ProviderDeepSeek Provider = "deepseek"
)

func (p Provider) valid() bool { return p == ProviderCodex || p == ProviderDeepSeek }

type preferences struct {
	Provider Provider        `json:"provider"`
	Enabled  bool            `json:"enabled"`
	Muted    map[string]bool `json:"muted,omitempty"`
	// Missing in older profiles. Only an explicit opt-out disables the launch proxy.
	NoWakeProxy bool `json:"noWakeProxy,omitempty"`
}

type Record struct {
	Task, Thread, Status, Reason, Suggestion string
	LastProgress                             time.Time
	NoProgress                               int
	Attention                                bool
}

type Service struct {
	opts             Options
	changes          sync.Mutex
	mu               sync.Mutex
	prefs            preferences
	ctx              context.Context
	cancel           context.CancelFunc
	disconnect       func()
	closed           bool
	failedWakeSocket string
	sessions         map[string]*session
	now              func() time.Time
}

func New(opts Options) *Service {
	if opts.Send == nil {
		opts.Send = Steer
	}
	return &Service{opts: opts, prefs: preferences{Provider: ProviderCodex}, now: time.Now, sessions: make(map[string]*session)}
}

func TaskKey(name, created string) string { return name + "\x00" + created }

func (s *Service) settingsPath() string { return filepath.Join(s.opts.Directory, "supervision.json") }

func (s *Service) persist(p preferences) error {
	if err := os.MkdirAll(s.opts.Directory, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return storage.WriteFileAtomic(s.settingsPath(), append(data, '\n'), 0600)
}

func (s *Service) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx != nil && !s.closed
}

func (s *Service) Provider() Provider {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prefs.Provider
}

// Changing reviewers never transfers an in-flight request or its queued reply.
func (s *Service) SetProvider(provider Provider) error {
	if !provider.valid() {
		return ErrUnavailable
	}
	s.changes.Lock()
	defer s.changes.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrUnavailable
	}
	p := s.prefs
	s.mu.Unlock()
	if p.Provider == provider {
		return nil
	}
	p.Provider = provider
	if err := s.persist(p); err != nil {
		return errors.New("审查模型未保存，请检查配置目录权限")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prefs.Provider = provider
	for _, v := range s.sessions {
		if !v.active || (v.pending == "" && !v.reviewing) {
			continue
		}
		v.pending, v.Suggestion = "", ""
		v.revision++
		if v.runningCancel != nil {
			v.runningCancel()
		}
		if v.sending {
			// The old turn may already have accepted the suggestion.
			s.finish(v, "回执不明，未重发", true)
			continue
		}
		v.checked, v.Attention = false, false
		v.active = !v.stopping
		v.Status = "审查模型已切换"
		if !v.unverified {
			s.publish(v.Record)
		}
	}
	return nil
}

func (s *Service) WakeProxyEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.prefs.NoWakeProxy
}

// SetWakeProxyEnabled affects only future launches. Keep the running listener,
// hook registration and current Codex connection intact.
func (s *Service) SetWakeProxyEnabled(on bool) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	s.mu.Lock()
	if s.closed || s.ctx == nil {
		s.mu.Unlock()
		return ErrUnavailable
	}
	p := s.prefs
	s.mu.Unlock()
	if p.NoWakeProxy == !on {
		return nil
	}
	p.NoWakeProxy = !on
	if err := s.persist(p); err != nil {
		return errors.New("启动代理设置未保存，请检查配置目录权限")
	}
	s.mu.Lock()
	s.prefs.NoWakeProxy = p.NoWakeProxy
	s.mu.Unlock()
	return nil
}

func (s *Service) TaskEnabled(task string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx != nil && !s.prefs.Muted[task] && !s.closed
}

func (s *Service) Records(task string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var records []Record
	for _, v := range s.sessions {
		if !v.unverified && v.Task == task {
			records = append(records, v.Record)
		}
	}
	return records
}

// Start restores explicit consent only. No hook registration, directory creation,
// background work, or model discovery occurs for an absent/disabled preference.
func (s *Service) Start() error {
	s.changes.Lock()
	defer s.changes.Unlock()
	data, err := os.ReadFile(s.settingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	p := preferences{Provider: ProviderCodex}
	if err != nil || json.Unmarshal(data, &p) != nil || !p.Provider.valid() {
		return errors.New("监督设置无法读取，已保持关闭")
	}
	s.mu.Lock()
	s.prefs = p
	s.mu.Unlock()
	if !p.Enabled {
		return nil
	}
	// A user who removed a hook outside Silverwing must not have it reinstalled silently.
	if !HooksInstalled(s.opts.CodexHome, s.opts.Exe) {
		return errors.New("独立监督未启动，钩子已变更。请核对 Codex 设置后重新开启")
	}
	return s.enable(false)
}

func (s *Service) SetEnabled(on bool) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	if on {
		return s.enable(true)
	}
	s.stop()
	s.mu.Lock()
	wasEnabled := s.prefs.Enabled
	s.prefs.Enabled = false
	p := s.prefs
	s.mu.Unlock()
	if !wasEnabled {
		return nil
	}
	saveErr := s.persist(p)
	hooksErr := SetHooks(s.opts.CodexHome, s.opts.Exe, false)
	if saveErr != nil {
		return errors.New("本次监督已停止，关闭设置未保存，请检查配置目录权限")
	}
	return hooksErr
}

func (s *Service) enable(install bool) error {
	s.mu.Lock()
	if s.closed || s.ctx != nil {
		s.mu.Unlock()
		return nil
	}
	p := s.prefs
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	disconnect, err := s.listen(ctx)
	if err != nil {
		cancel()
		return err
	}
	if install {
		had := HooksInstalled(s.opts.CodexHome, s.opts.Exe)
		if err = SetHooks(s.opts.CodexHome, s.opts.Exe, true); err != nil {
			cancel()
			disconnect()
			return err
		}
		p.Enabled = true
		if err = s.persist(p); err != nil {
			cancel()
			disconnect()
			if !had {
				_ = SetHooks(s.opts.CodexHome, s.opts.Exe, false)
			}
			return errors.New("无法保存独立监督设置，未启动")
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		disconnect()
		return nil
	}
	s.ctx, s.cancel, s.disconnect, s.prefs = ctx, cancel, disconnect, p
	s.restoreActive(install)
	s.mu.Unlock()
	go s.watch(ctx)
	return nil
}

func (s *Service) SetTaskEnabled(task string, on bool) error {
	s.changes.Lock()
	defer s.changes.Unlock()
	s.mu.Lock()
	if task == "" || s.ctx == nil || s.closed {
		s.mu.Unlock()
		return ErrUnavailable
	}
	if s.prefs.Muted == nil {
		s.prefs.Muted = make(map[string]bool)
	}
	if !on {
		s.prefs.Muted[task] = true
		for key, v := range s.sessions {
			if v.Task == task {
				v.cancel()
				delete(s.sessions, key)
			}
		}
	} else {
		delete(s.prefs.Muted, task)
	}
	p := s.prefs
	s.mu.Unlock()
	if err := s.persist(p); err != nil {
		if on {
			s.mu.Lock()
			s.prefs.Muted[task] = true
			s.mu.Unlock()
		}
		return errors.New("任务监督设置未保存，请检查配置目录权限")
	}
	s.publish(Record{Task: task})
	return nil
}

func (s *Service) stop() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	disconnect := s.disconnect
	s.ctx, s.cancel, s.disconnect = nil, nil, nil
	s.failedWakeSocket = ""
	clear(s.sessions)
	s.mu.Unlock()
	if disconnect != nil {
		disconnect()
	}
}

// Close stops only this window. The next regular launch honors the last saved switch.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.cancel != nil {
		s.cancel()
		s.saveActive()
	}
	s.mu.Unlock()
	s.changes.Lock()
	defer s.changes.Unlock()
	s.stop()
}

func (s *Service) publish(r Record) {
	if s.opts.Notify != nil {
		s.opts.Notify(r)
	}
}

func (s *Service) watch(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.check(ctx)
		}
	}
}

func (s *Service) check(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != ctx || ctx.Err() != nil {
		return
	}
	for _, v := range s.sessions {
		if v.active && !v.busy && !v.checked && !v.reviewing && s.now().Sub(v.LastProgress) >= 10*time.Minute && s.now().Sub(v.lastReview) >= 10*time.Minute {
			v.checked = true
			go s.assess(v, "stall")
		}
	}
}

func (s *Service) valid(v *session) bool {
	return v != nil && s.ctx != nil && v.ctx.Err() == nil && !s.closed && s.sessions[v.Thread] == v && !s.prefs.Muted[v.Task]
}

func (s *Service) verify(ctx context.Context, t Target) bool {
	current, err := s.opts.Resolve(ctx, t.Cwd, t.ThreadID)
	return err == nil && ctx.Err() == nil && current.Profile == t.Profile && current.TaskID == t.TaskID && current.Account == t.Account && current.Binding == t.Binding && strings.EqualFold(current.ThreadID, t.ThreadID)
}
