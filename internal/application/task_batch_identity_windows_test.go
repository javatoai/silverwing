//go:build windows

package application

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"silverwing-go/internal/integrations"
)

func TestCreateTaskBatchStopsWhenMeegleAccountChanges(t *testing.T) {
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("SILVERWING_BATCH_IDENTITY_ACCOUNT", "batch-first-account")
	app, config, root := taskBatchFixture(t)
	cli := filepath.Join(app.Paths.Home, "batch-identity-fixture.ps1")
	const script = `$ErrorActionPreference='Stop'
if ($args[0] -eq 'config') { 'batch-fixture-profile'; exit 0 }
if ($args[0] -eq 'auth') { '{"authenticated":true,"host":"project.feishu.cn"}'; exit 0 }
if ($args[0] -eq 'user') { '{"user_key":"' + $env:SILVERWING_BATCH_IDENTITY_ACCOUNT + '"}'; exit 0 }
throw 'unexpected batch identity command'
`
	if err := os.WriteFile(cli, append([]byte{0xef, 0xbb, 0xbf}, []byte(script)...), 0o600); err != nil {
		t.Fatal(err)
	}
	config.MeegleExecutablePath = &cli
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	app.Integrations = integrations.NewService(app.Paths, app.Config, app.Runner)
	identity, err := app.RequirementIdentity(t.Context())
	if err != nil || identity.State != RequirementIdentityAuthenticated || identity.Identity == "" {
		t.Fatalf("identity fixture did not authenticate: %+v, %v", identity, err)
	}
	request := TaskBatchCreateRequest{
		ExpectedTaskRoot: root, ExpectedRequirementIdentity: identity.Identity,
		Rows: []TaskBatchRow{
			{FolderName: "first-task", RequirementLink: "https://project.feishu.cn/obt/bug/detail/940"},
			{FolderName: "second-task", RequirementLink: "https://project.feishu.cn/obt/bug/detail/941"},
		},
	}
	results, err := app.CreateTaskBatch(t.Context(), request, func(event TaskBatchCreateProgress) {
		if event.Index == 0 && event.Result != nil && event.Result.Err == nil {
			t.Setenv("SILVERWING_BATCH_IDENTITY_ACCOUNT", "batch-second-account")
		}
	})
	var changed *RequirementIdentityChangedError
	if !errors.As(err, &changed) || changed.Snapshot.State != RequirementIdentityAuthenticated || changed.Snapshot.Identity == identity.Identity || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("batch should stop after account changed: %+v, %v", results, err)
	}
	if _, err := app.Manifests.Load(filepath.Join(root, "first-task")); err != nil {
		t.Fatalf("completed task should remain after the account changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "second-task")); !os.IsNotExist(err) {
		t.Fatalf("second task started under the changed account: %v", err)
	}
	request.Rows = request.Rows[1:]
	if results, err := app.CreateTaskBatch(t.Context(), request, nil); len(results) != 0 || !errors.As(err, &changed) {
		t.Fatalf("batch with stale account should stop before its first write: %+v, %v", results, err)
	}
}
