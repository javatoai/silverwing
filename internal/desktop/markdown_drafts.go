package desktop

import (
	"context"
	"errors"
	"path/filepath"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/editor"
)

func (s *materialsController) writeMarkdownDraft(ctx context.Context, key, content string, discard bool) error {
	ref, ok := s.documentSaveRef(key)
	if !ok {
		return errors.New("找不到 Markdown 草稿的任务身份，请重新打开文件")
	}
	if !markdownSaveRefWritable(ref) || ref.kind == "instruction" {
		return editor.ErrDraftUnsupported
	}
	if ref.kind == "material-text" {
		// Never recreate a deleted/renamed identity from a late native callback.
		current, exists := s.documentSaveRef(key)
		if !exists || current.path != ref.path || current.taskID != ref.taskID {
			return editor.ErrDraftUnsupported
		}
	}
	return ref.document().WriteDraft(ctx, s.store, content, discard)
}

func markdownDraftMatches(identity documents.MarkdownDraftIdentity, taskID, taskPath, root, path string) bool {
	expected, err := documents.NewMarkdownDraftIdentity(taskID, taskPath, root, path)
	return err == nil && identity.TaskID == expected.TaskID && normalizeIdentityPath(identity.TaskPath) == normalizeIdentityPath(expected.TaskPath) &&
		normalizeIdentityPath(identity.MaterialsRoot) == normalizeIdentityPath(expected.MaterialsRoot) &&
		normalizeIdentityPath(filepath.FromSlash(identity.RelativePath)) == normalizeIdentityPath(filepath.FromSlash(expected.RelativePath))
}
