package codexdesktop

import (
	"net"
	"slices"
	"testing"
)

func TestCodexDesktopLaunchSpecAppliesProxyAndExceptions(t *testing.T) {
	for _, endpoint := range []string{
		"http://127.0.0.1:7897", "https://office.example:8443", "socks5://[::1]:1080",
	} {
		t.Run(endpoint, func(t *testing.T) {
			app := AppIdentity{Executable: "fixture"}
			spec, err := NewLaunchSpec(app, endpoint, "localhost, *.office.example,localhost")
			if err != nil {
				t.Fatal(err)
			}
			bypass := "localhost,*.office.example"
			if spec.Identity != app || !slices.Equal(spec.Arguments, []string{"--proxy-server=" + endpoint, "--proxy-bypass-list=" + bypass}) {
				t.Fatalf("unexpected desktop arguments: %+v", spec)
			}
			for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
				if spec.Environment[name] != endpoint || !slices.Contains(spec.UnsetEnvironment, name) {
					t.Fatalf("proxy environment %s wasn't set after clearing inherited values", name)
				}
			}
			for _, name := range []string{"NO_PROXY", "no_proxy"} {
				if spec.Environment[name] != bypass || !slices.Contains(spec.UnsetEnvironment, name) {
					t.Fatalf("bypass environment %s not set: %+v", name, spec)
				}
			}
		})
	}
}

func TestCodexDesktopLaunchSpecRejectsUnsupportedProxy(t *testing.T) {
	for _, test := range []struct{ endpoint, bypass string }{
		{}, {"http://user:password@proxy.example:7897", ""},
		{"http://proxy.example;direct:7897", ""}, {"ftp://proxy.example:7897", ""},
		{"https://proxy.example:7897", "localhost\x00,test.example"},
	} {
		if _, err := NewLaunchSpec(AppIdentity{}, test.endpoint, test.bypass); err == nil {
			t.Errorf("invalid proxy specification accepted: %#v", test)
		}
	}
}

func TestCodexDesktopProxyPreflightUsesConfiguredHostAndPort(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	endpoint := "socks5://" + listener.Addr().String()
	if err := checkProxyPort(t.Context(), endpoint); err != nil {
		t.Fatalf("could not connect to the fixture at the configured port: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkProxyPort(t.Context(), endpoint); err == nil {
		t.Fatal("accepted the unavailable endpoint")
	}
}
