//go:build windows

package codexdesktop

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestWindowsCodexDesktopRelayRequestRoundTrip(t *testing.T) {
	request := windowsDesktopRelayRequest{
		Launcher:      `C:\工作目录\Codex ' ’.exe`,
		Arguments:     []string{windowsLaunchHelperFlag, `值有空格和"引号"`},
		ApplicationID: "App",
	}
	encoded, err := encodeWindowsDesktopRelay(request)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(encoded, " \t\r\n\"'") {
		t.Fatalf("relay payload must fit in a single argument: %q", encoded)
	}
	actual, err := decodeWindowsDesktopRelay(encoded)
	if err != nil || !reflect.DeepEqual(actual, request) {
		t.Fatalf("decodeWindowsDesktopRelay = %#v, %v", actual, err)
	}
}

func TestWindowsCodexDesktopRelayRejectsInvalidRequests(t *testing.T) {
	for _, payload := range []string{
		"",
		"?",
		strings.Repeat("a", base64.RawURLEncoding.EncodedLen(windowsDesktopRelayDataLimit)+1),
		base64.RawURLEncoding.EncodeToString([]byte(`{"Launcher":"relative.exe","Arguments":["arg"]}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`{"Launcher":"C:\\relay.ps1","Arguments":["arg"]}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`{"Launcher":"C:\\relay.exe","Arguments":["arg"],"ApplicationID":"App; bad"}`)),
		base64.RawURLEncoding.EncodeToString([]byte(`{"Launcher":"C:\\relay.exe","Arguments":["arg\u0000next"]}`)),
	} {
		if handled, err := HandleWindowsDesktopRelay([]string{windowsCodexDesktopRelayFlag, payload}); !handled || err == nil {
			t.Fatal("invalid relay payload reached process dispatch")
		}
	}
	if handled, err := HandleWindowsDesktopRelay([]string{"-job", "update.json"}); handled || err != nil {
		t.Fatal("relay dispatch intercepted an updater command")
	}
}
