package genbuapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const rebuildTestTag = "v20261203.01"

func TestRebuildTagSubmitsExactVersion(t *testing.T) {
	var versionReads, statusReads, writes atomic.Int32
	client := newTagRebuildTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "rebuild-test-token" || r.Header.Get("App-Id") != "10010003" ||
			r.Header.Get("System-Code") != "ANDCN" {
			t.Errorf("incorrect Genbu headers on %s", r.URL.Path)
		}
		switch r.URL.Path {
		case versionPath:
			versionReads.Add(1)
			var payload struct {
				Conditions map[string]string `json:"conditions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || r.Method != http.MethodPost || payload.Conditions["key_word"] != rebuildTestTag {
				t.Errorf("version lookup method=%s payload=%+v error=%v", r.Method, payload, err)
			}
			writeTestJSON(w, map[string]any{"code": 20000, "response": []map[string]any{
				{"version_id": 101, "version_name": rebuildTestTag + "-extra", "app_name": "mp-pay-center"},
				{"version_id": 102, "version_name": rebuildTestTag, "app_name": "another-service"},
				{"version_id": 23, "version_name": rebuildTestTag, "app_name": "mp-pay-center"},
			}})
		case baseInfoPath:
			statusReads.Add(1)
			if r.Method != http.MethodGet || r.URL.RawQuery != "version_id=23" {
				t.Errorf("pipeline lookup was %s %s", r.Method, r.URL)
			}
			writeTestJSON(w, map[string]any{"code": 20000, "response": []map[string]any{
				{"step": 1, "status": 3, "created_time": "2026-12-03 10:00:00"},
				{"step": 1, "status": 2, "created_time": "2026-12-03 10:01:00"},
				{"step": 9, "status": 1, "created_time": "2026-12-03 10:05:00"},
			}})
		case "/genbu/ci/job":
			writes.Add(1)
			if r.Method != http.MethodPut || r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("rebuild request was %s %s (%q)", r.Method, r.URL, r.Header.Get("Content-Type"))
			}
			var payload map[string]any
			want := map[string]any{"version_id": float64(23), "app_name": "mp-pay-center"}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !reflect.DeepEqual(payload, want) {
				t.Errorf("rebuild payload = %v, error = %v, want %v", payload, err, want)
			}
			writeTestJSON(w, map[string]any{"code": 20000})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})

	status, err := client.RebuildTag(context.Background(), QueryTagRequest{Service: "PC", Tag: rebuildTestTag})
	if err != nil || status.VersionID != 23 || status.Tag != rebuildTestTag || status.Service != "mp-pay-center" ||
		status.BuildStatus != pipelineStatusFailed || status.BuildStep == nil || status.BuildStep.CreatedTime != "2026-12-03 10:01:00" ||
		status.ProductionStatus != pipelineStatusSuccess {
		t.Fatalf("RebuildTag = %+v, error = %v", status, err)
	}
	if versionReads.Load() != 1 || statusReads.Load() != 1 || writes.Load() != 1 {
		t.Fatalf("version reads=%d, status reads=%d, writes=%d", versionReads.Load(), statusReads.Load(), writes.Load())
	}
}

func TestRebuildTagGuardsBeforeDispatch(t *testing.T) {
	for _, test := range []struct {
		name       string
		versionTag string
		step       int
		status     any
		wantErr    error
	}{
		{name: "no exact version", versionTag: rebuildTestTag + "-extra", wantErr: ErrTagNotFound},
		{name: "queued", versionTag: rebuildTestTag, step: 1, status: 0, wantErr: ErrTagRebuildRunning},
		{name: "running", versionTag: rebuildTestTag, step: 1, status: "3", wantErr: ErrTagRebuildRunning},
		{name: "missing build step", versionTag: rebuildTestTag, step: 9, status: 1},
		{name: "unknown build status", versionTag: rebuildTestTag, step: 1, status: "new-status"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var writes atomic.Int32
			client := newTagRebuildTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case versionPath:
					writeTagRebuildTestVersion(w, test.versionTag)
				case baseInfoPath:
					writeTestJSON(w, map[string]any{
						"code": 20000, "response": []map[string]any{{"step": test.step, "status": test.status}},
					})
				case tagRebuildPath:
					writes.Add(1)
					writeTestJSON(w, map[string]any{"code": 20000})
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			_, err := client.RebuildTag(context.Background(), QueryTagRequest{Service: "PC", Tag: rebuildTestTag})
			var notSent RequestNotSentError
			if writes.Load() != 0 || !errors.As(err, &notSent) || (test.wantErr != nil && !errors.Is(err, test.wantErr)) {
				t.Fatalf("RebuildTag error=%v, want %v or a predispatch error, writes=%d", err, test.wantErr, writes.Load())
			}
		})
	}
}

func TestRebuildTagDoesNotReplaySubmission(t *testing.T) {
	for _, test := range []struct {
		name string
		code int
		body string
		want error
	}{
		{name: "HTTP authentication failure", code: 401, body: "rebuild-test-token", want: ErrTagRebuildSubmitRejected},
		{name: "business authentication failure", code: 200, body: `{"code":"401","message":"rebuild-test-token"}`, want: ErrTagRebuildSubmitRejected},
		{name: "HTTP server failure", code: 502, body: "rebuild-test-token", want: ErrTagRebuildSubmitUnknown},
		{name: "HTTP timeout", code: 408, body: "rebuild-test-token", want: ErrTagRebuildSubmitUnknown},
		{name: "redirect", code: 302, want: ErrTagRebuildSubmitUnknown},
		{name: "redirect with body", code: 307, want: ErrTagRebuildSubmitUnknown},
		{name: "missing receipt", code: 200, body: `{}`, want: ErrTagRebuildSubmitUnknown},
		{name: "malformed receipt", code: 200, body: `{"code":20000} {}`, want: ErrTagRebuildSubmitUnknown},
		{name: "oversized receipt", code: 200, body: `{"code":20000}` + strings.Repeat(" ", 64<<10), want: ErrTagRebuildSubmitUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			var writes, redirects, logins atomic.Int32
			client := newTagRebuildTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case versionPath:
					writeTagRebuildTestVersion(w, rebuildTestTag)
				case baseInfoPath:
					writeTagRebuildTestPipeline(w)
				case tagRebuildPath:
					writes.Add(1)
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(test.code)
					_, _ = io.WriteString(w, test.body)
				case "/redirected":
					redirects.Add(1)
				case loginPath, dragonUserPath:
					logins.Add(1)
					http.Error(w, "unexpected token refresh", http.StatusBadRequest)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			status, err := client.RebuildTag(context.Background(), QueryTagRequest{Service: "PC", Tag: rebuildTestTag})
			var notSent RequestNotSentError
			if !errors.Is(err, test.want) || errors.As(err, &notSent) || strings.Contains(err.Error(), "rebuild-test-token") ||
				writes.Load() != 1 || redirects.Load() != 0 || logins.Load() != 0 || status.VersionID != 23 {
				t.Fatalf("RebuildTag status=%+v, error=%v, writes=%d, redirects=%d, logins=%d", status, err, writes.Load(), redirects.Load(), logins.Load())
			}
		})
	}
}

func TestRebuildTagDistinguishesAdmissionAndLostReceipts(t *testing.T) {
	rejection := &preflightRejection{}
	for _, test := range []struct {
		name         string
		transportErr error
		want         error
		notSent      bool
	}{
		{name: "transport admission", transportErr: rejection, want: rejection, notSent: true},
		{name: "lost response", transportErr: errors.New("rebuild-test-token"), want: ErrTagRebuildSubmitUnknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newTagRebuildTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case versionPath:
					writeTagRebuildTestVersion(w, rebuildTestTag)
				case baseInfoPath:
					writeTagRebuildTestPipeline(w)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			})
			base := client.httpClient.Transport
			var attempts int
			client.httpClient.Transport = configEditTestTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != tagRebuildPath {
					return base.RoundTrip(r)
				}
				attempts++
				if r.GetBody != nil {
					t.Error("mutation exposes replayable body")
				}
				return nil, test.transportErr
			})
			status, err := client.RebuildTag(context.Background(), QueryTagRequest{Service: "PC", Tag: rebuildTestTag})
			var notSent RequestNotSentError
			if attempts != 1 || !errors.Is(err, test.want) || errors.As(err, &notSent) != test.notSent ||
				strings.Contains(err.Error(), "rebuild-test-token") || status.VersionID != 23 {
				t.Fatalf("RebuildTag status=%+v, error=%v, transport attempts=%d", status, err, attempts)
			}
		})
	}
}

func newTagRebuildTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(Config{
		BeastURL: server.URL, GenbuURL: server.URL, Timeout: 5 * time.Second,
		Username: "rebuild-user", Password: "rebuild-password",
		Token: "rebuild-test-token", TokenExpiresAt: time.Now().Add(time.Hour).Unix(), HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func writeTagRebuildTestVersion(w http.ResponseWriter, tag string) {
	writeTestJSON(w, map[string]any{
		"code": 20000, "response": []map[string]any{{"version_id": 23, "version_name": tag, "app_name": "mp-pay-center"}},
	})
}

func writeTagRebuildTestPipeline(w http.ResponseWriter) {
	writeTestJSON(w, map[string]any{
		"code": 20000, "response": []map[string]any{{"step": 1, "status": 1, "created_time": "2026-12-03 10:01:00"}},
	})
}
