package materialbrowser

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"silverwing-go/internal/documents"
)

func TestSourcePermissionsUseTheSameRootsForCreationAndEditing(t *testing.T) {
	base := t.TempDir()
	local := documents.LocalTaskMaterials(base)
	annual := filepath.Join(base, "2026", "1234-report")
	for _, tc := range []struct {
		name          string
		src           Source
		folder, owner string
	}{
		{"task-local", Source{OwnerPath: base, Root: local.Root}, "someone-else", local.Owned},
		{"annual", Source{OwnerPath: base, Root: annual}, "alice", filepath.Join(annual, "alice")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.src.WithLegacyPermissions(tc.folder)
			if src.DefaultDirectory() != tc.owner || !src.Permissions.Writable(tc.owner, true) || src.Permissions.Writable(tc.owner, false) {
				t.Fatalf("incorrect creation root: %+v", src)
			}
			for path, allowed := range map[string]bool{
				filepath.Join(tc.owner, "report.md"):          true,
				filepath.Join(src.Root, "temp", "draft.txt"):  true,
				filepath.Join(src.Root, "other", "report.md"): false,
				filepath.Join(tc.owner, ".git", "HEAD"):       false,
				filepath.Join(base, "outside.txt"):            false,
			} {
				if src.Permissions.Writable(path, false) != allowed {
					t.Errorf("%s writable should be %v", path, allowed)
				}
			}
		})
	}
	misbound := Source{Root: local.Root, OwnerPath: filepath.Join(base, "different")}
	if misbound.WithLegacyPermissions("docs").Permissions.CanWrite {
		t.Fatal("local materials changed owner")
	}
	src := Source{Root: annual}
	if src.WithLegacyPermissions("").Permissions.CanWrite {
		t.Fatal("missing owner granted access")
	}
	src.Permissions = documents.MaterialsDescriptor{Kind: documents.MaterialsNone, ReadRoot: annual}
	if src.WithLegacyPermissions("alice") != src {
		t.Fatal("explicit read-only permissions were replaced")
	}
}

type recordingStore struct {
	target             Document
	content            string
	overwrite, discard bool
	calls              int
}

func (s *recordingStore) Save(_ context.Context, d Document, body string, overwrite bool) (Saved, error) {
	s.target, s.content, s.overwrite = d, body, overwrite
	s.calls++
	return Saved{Hash: "new", DraftError: "cache"}, nil
}
func (s *recordingStore) WriteDraft(_ context.Context, d Document, body string, discard bool) error {
	s.target, s.content, s.discard = d, body, discard
	s.calls++
	return nil
}

func TestDocumentPreservesCapturedIdentityAndRejectsInvalidWrites(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "materials")
	doc := Document{SourceID: "id", OwnerPath: base, Root: root, CreatedAt: "session", Path: filepath.Join(root, "a.md"), Hash: "base", HasUTF8BOM: true, Newline: "\r\n", Markdown: true}
	var store recordingStore
	ctx := t.Context()
	body := "正文\r\n"
	result, err := doc.Save(ctx, &store, body, true)
	if err != nil || result.Hash != "new" || result.DraftError != "cache" || store.target != doc || store.content != body || !store.overwrite {
		t.Fatalf("save: %+v %+v %v", store, result, err)
	}
	if err := doc.WriteDraft(ctx, &store, "", true); err != nil || !store.discard || store.target != doc {
		t.Fatalf("draft: %+v %v", store, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := doc.Save(cancelled, &store, body, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled save: %v", err)
	}
	doc.Path = filepath.Join(base, "another", "a.md")
	if err := doc.WriteDraft(ctx, &store, body, false); err == nil {
		t.Fatal("draft left its source root")
	}
	if _, err := doc.Save(ctx, &store, body, false); err == nil || store.calls != 2 {
		t.Fatal("invalid document reached storage")
	}
}
