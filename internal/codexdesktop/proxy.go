package codexdesktop

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/networkproxy"
)

// Both the UI process and the Windows package helper use the same launch
// policy. Neither reads the ordinary launcher’s saved proxy or credentials.
func newWakeLaunchSpec(identity AppIdentity, useProxy bool) (LaunchSpec, error) {
	if !useProxy {
		env, unset := networkproxy.Environment(domain.AppConfig{}, domain.ProxyTargetCodex)
		return LaunchSpec{Identity: identity, Wake: true, Environment: env, UnsetEnvironment: unset}, nil
	}
	spec, err := NewLaunchSpec(identity, domain.DefaultCommandProxyURL, "localhost,127.0.0.1,::1")
	if err != nil {
		return LaunchSpec{}, err
	}
	spec.Wake = true
	return spec, nil
}

// NewLaunchSpec constructs proxy arguments and environment overrides for the desktop launcher.
func NewLaunchSpec(identity AppIdentity, endpoint, noProxy string) (LaunchSpec, error) {
	normalized, err := domain.NormalizeCommandProxyURL(&endpoint)
	if err != nil {
		return LaunchSpec{}, err
	}
	if normalized == nil {
		return LaunchSpec{}, errors.New("请先在设置的「网络代理」中填写地址")
	}
	parsed, err := url.Parse(*normalized)
	if err != nil || strings.ContainsAny(parsed.Hostname(), ",;=") {
		return LaunchSpec{}, errors.New("Codex 桌面端需要单个有效的代理地址")
	}
	bypass, err := domain.NormalizeCommandProxyNoProxy(&noProxy)
	if err != nil {
		return LaunchSpec{}, err
	}
	if bypass != nil && strings.ContainsRune(*bypass, '\x00') {
		return LaunchSpec{}, errors.New("不代理地址包含无效字符")
	}

	// Codex CLI's target switch applies to CLI tools. A launch from this button
	// explicitly requests the selected endpoint for the desktop application.
	environment, unset := networkproxy.Environment(domain.AppConfig{
		CommandProxyURL:     normalized,
		CommandProxyNoProxy: bypass,
		CommandProxyTargets: []domain.CommandProxyTarget{domain.ProxyTargetCodex},
	}, domain.ProxyTargetCodex)
	spec := LaunchSpec{
		Identity:         identity,
		Endpoint:         *normalized,
		Arguments:        []string{"--proxy-server=" + *normalized},
		Environment:      environment,
		UnsetEnvironment: unset,
	}
	if bypass != nil {
		spec.NoProxy = *bypass
		spec.Arguments = append(spec.Arguments, "--proxy-bypass-list="+*bypass)
	}
	return spec, nil
}

func (s *Service) prepareLaunch(ctx context.Context, app AppIdentity, cfg domain.AppConfig) (LaunchSpec, error) {
	if cfg.CommandProxyUsername != nil || cfg.CommandProxyPassword != nil {
		return LaunchSpec{}, errors.New("Codex 桌面端暂不支持自动代理认证，请在「网络代理」中使用无需认证的地址")
	}
	var endpoint, noProxy string
	if cfg.CommandProxyURL != nil {
		endpoint = *cfg.CommandProxyURL
	}
	if cfg.CommandProxyNoProxy != nil {
		noProxy = *cfg.CommandProxyNoProxy
	}
	spec, err := NewLaunchSpec(app, endpoint, noProxy)
	if err != nil {
		return LaunchSpec{}, err
	}
	if err := s.probeProxy(ctx, spec.Endpoint); err != nil {
		return LaunchSpec{}, err
	}
	return spec, nil
}

func checkProxyPort(ctx context.Context, endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return errors.New("无法解析网络代理地址")
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	connection, err := dialer.DialContext(ctx, "tcp", parsed.Host)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("无法连接网络代理，请检查设置中的主机和端口")
	}
	_ = connection.Close()
	return nil
}
