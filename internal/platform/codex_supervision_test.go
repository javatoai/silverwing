package platform

import (
	"strings"
	"testing"

	"silverwing-go/internal/supervision"
)

func TestCodexSupervisionRequiresMembershipAndCurrentAccount(t *testing.T) {
	for _, test := range []struct {
		mode, id string
		bound    bool
		want     string
	}{
		{"chat-pages", codexFirstTurnFixtureThread, false, "project:"},
		{"chat-pages", codexFirstTurnFixtureThread, true, "bound:"},
		{"chat-unregistered", codexFirstTurnFixtureThread, false, ""},
		{"chat-unregistered", codexFirstTurnFixtureThread, true, "bound:"},
		{"chat-folder-only", chatOtherID, false, "pending"},
		{"chat-empty", chatOtherID, true, "pending"},
		{"chat-folder-only", chatOtherID, true, "bound:"},
		{"chat-hidden", codexFirstTurnFixtureThread, true, ""},
		{"chat-anonymous", codexFirstTurnFixtureThread, true, ""},
		{"chat-wrong-project", codexFirstTurnFixtureThread, false, ""},
		{"chat-wrong-folder", chatOtherID, true, ""},
	} {
		t.Run(test.mode+test.want, func(t *testing.T) {
			f, cmd := prepareCodexFirstTurnFixture(t, test.mode)
			if test.bound {
				if err := f.service.setCodexBoundThread(f.cwd, &test.id); err != nil {
					t.Fatal(err)
				}
			}
			account, relation, err := f.service.supervisionAccount(t.Context(), f.config, cmd, f.cwd, test.id)
			if test.want == "pending" {
				if err != supervision.ErrNotIndexed || len(account) != 64 || relation == "" {
					t.Fatal("missing an unverified candidate or incorrectly granted access", err)
				}
				return
			}
			if test.want == "" {
				if err == nil || account != "" || relation != "" {
					t.Fatal("unexpected supervision")
				}
				return
			}
			if err != nil || len(account) != 64 || !strings.HasPrefix(relation, test.want) {
				t.Fatalf("invalid ownership %q err=%v", relation, err)
			}
			for _, op := range f.events(t) {
				if op.Method == "thread/list" && (op.Params["currentAccountOnly"] != true || op.Params["archived"] != false) {
					t.Fatal("unscoped query")
				}
			}
		})
	}
}
