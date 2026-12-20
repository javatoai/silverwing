package application

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeepSeekLocalStatusDispatch(t *testing.T) {
	a, err := newApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "synthetic-never-return-this-key")
	result, err := a.Dispatch(t.Context(), Action{Kind: "cli.status", Payload: map[string]any{"tool": "deepseek"}})
	if err != nil {
		t.Fatal(err)
	}
	fields, ok := result.Data.(map[string]any)
	raw, _ := json.Marshal(result)
	if !ok || fields["harnessReady"] != false || fields["apiKeyConfigured"] != true || fields["model"] != "deepseek-flash" || strings.Contains(string(raw), "synthetic-never-return-this-key") {
		t.Fatal("DeepSeek status did not safely identify environment configuration")
	}
}
