package desktop

import (
	"context"
	"errors"

	"silverwing-go/internal/application"
	"silverwing-go/internal/materialbrowser"
)

func (ref documentSaveRef) document() materialbrowser.Document {
	return materialbrowser.Document{
		SourceID: ref.taskID, OwnerPath: ref.taskPath, CreatedAt: ref.createdAt,
		Root: ref.materialsRoot, Path: ref.path, Hash: ref.hash, Newline: ref.newline,
		HasUTF8BOM: ref.hasUTF8BOM, Markdown: ref.kind == "material-markdown",
	}
}

// This is the only translation of the shared editor's writes into the
// application's existing action protocol. Project mounts bind the scoped port.
type materialsStore struct {
	dispatch func(context.Context, string, application.Action) (application.ActionResult, error)
}

func (s *app) dispatchMaterialsWrite(ctx context.Context, owner string, action application.Action) (application.ActionResult, error) {
	if s.backend == nil {
		return application.ActionResult{}, errors.New("应用后端不可用，文档尚未保存")
	}
	if action.Kind == "document.save" || action.Kind == "instructions.save" {
		if err := s.acquireBackend(ctx); err != nil {
			return application.ActionResult{}, err
		}
		defer s.releaseBackend()
	}
	return s.dispatchMaterialsBackend(ctx, s.backend, owner, action)
}

func documentPayload(doc materialbrowser.Document) map[string]any {
	payload := map[string]any{"expectedHash": doc.Hash, "draftTaskPath": doc.OwnerPath, "draftMaterialsRoot": doc.Root, "hasUtf8Bom": doc.HasUTF8BOM, "newline": doc.Newline}
	if doc.Markdown {
		payload["markdownEditContext"] = taskMaterialsMarkdownEditContext
		payload["desktopRenameTaskCreatedAt"] = doc.CreatedAt
	}
	return payload
}

func (m materialsStore) Save(ctx context.Context, doc materialbrowser.Document, content string, overwrite bool) (materialbrowser.Saved, error) {
	payload := documentPayload(doc)
	payload["overwrite"] = overwrite
	result, err := m.dispatch(ctx, doc.OwnerPath, application.Action{Kind: "document.save", TaskID: doc.SourceID, Path: doc.Path, Text: content, Payload: payload})
	return savedDocument(result), err
}

func (m materialsStore) WriteDraft(ctx context.Context, doc materialbrowser.Document, content string, discard bool) error {
	kind := "document.draft"
	if discard {
		kind = "document.draft-discard"
	}
	_, err := m.dispatch(ctx, doc.OwnerPath, application.Action{Kind: kind, TaskID: doc.SourceID, Path: doc.Path, Text: content, Payload: documentPayload(doc)})
	return err
}

func savedDocument(result application.ActionResult) materialbrowser.Saved {
	return materialbrowser.Saved{Hash: dataString(result.Data, "hash"), DraftError: dataString(result.Data, "draftError")}
}

// Notes use the same debounce engine but are not materials documents.
func (s *app) saveInstruction(ctx context.Context, ref documentSaveRef, content string) (materialbrowser.Saved, error) {
	payload := documentPayload(ref.document())
	payload["overwrite"] = ref.overwrite
	if ref.localTaskRules {
		payload["localTaskRules"], payload["taskPath"], payload["taskCreatedAt"] = true, ref.taskPath, ref.createdAt
		payload["expectedExists"] = ref.expectedExists
	}
	if ref.scope != "" {
		payload["scope"] = ref.scope
	}
	if ref.groupID != "" {
		payload["groupId"] = ref.groupID
	}
	result, err := s.dispatchMaterialsWrite(ctx, ref.taskPath, application.Action{
		Kind: "instructions.save", TaskID: ref.taskID, Path: ref.path, Text: content, Payload: payload,
	})
	return savedDocument(result), err
}
