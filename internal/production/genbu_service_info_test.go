package production

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
)

func TestNativeGenbuServiceConfigViewAndRedactedRead(t *testing.T) {
	const first = "spring.datasource.password=database-secret\r\nlabel=fixture-token\r\nsecret: |\r\n"
	const second = "  private-fragment\nvisible.setting=ready"
	client := newNativeGenbu(t, func(w http.ResponseWriter, r *http.Request) {
		env := r.URL.Query().Get("env")
		if r.Method != http.MethodGet || (env != "PRD" && env != "UAT") {
			t.Errorf("unexpected configuration query: %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case genbuapi.AppEnvNamespacePath:
			writeGenbuResponse(w, map[string]any{"response": []string{"zeta", "alpha"}})
		case genbuapi.ConfigMapListPath:
			if r.URL.Query().Get("namespace") != "alpha" {
				t.Errorf("unexpected namespace: %s", r.URL)
			}
			writeGenbuResponse(w, map[string]any{"response": []map[string]any{
				{"env": env, "update_time": "2026-11-19 15:00:00", "encoded_data": []map[string]any{
					{"content": first},
					{"content": second},
				}},
			}})
		default:
			t.Errorf("unexpected request: %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := context.Background()
	cfg := domain.DefaultAppConfig()
	_, err := client.ViewServiceConfig(ctx, cfg, "prod", "PC", "")
	var choices *ServiceConfigNamespaceError
	if !errors.As(err, &choices) || !reflect.DeepEqual(choices.Candidates, []string{"alpha", "zeta"}) {
		t.Fatalf("ViewServiceConfig() did not return validated namespace choices: %v", err)
	}
	for _, env := range []string{"uat", "prod"} {
		t.Run(env, func(t *testing.T) {
			content, err := client.ViewServiceConfig(ctx, cfg, env, "PC", "alpha")
			if err != nil || content != first+second {
				t.Fatal("ViewServiceConfig() did not preserve the original text", err)
			}
			result, err := client.ReadServiceConfig(ctx, cfg, env, "PC", "alpha", "")
			if err != nil || !strings.Contains(result.Text, "visible.setting=ready") ||
				strings.Contains(result.Text, "database-secret") || strings.Contains(result.Text, "fixture-token") ||
				strings.Contains(result.Text, "private-fragment") {
				t.Fatal("ReadServiceConfig() failed to return redacted text", err)
			}
		})
	}
}
