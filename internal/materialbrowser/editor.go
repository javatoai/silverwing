package materialbrowser

import (
	"context"

	"silverwing-go/internal/documents"
)

// Document is captured at read time. A delayed save must not derive its
// destination, baseline or line endings from the currently selected file.
type Document struct {
	SourceID, OwnerPath, CreatedAt, Root, Path string
	Hash, Newline                              string
	HasUTF8BOM, Markdown                       bool
}

type Saved struct {
	Hash, DraftError string
}

// Store is bound to one browser. Draft writes remain independent of the
// checkout write gate so typing can be journalled while the checkout is busy.
type Store interface {
	Save(ctx context.Context, doc Document, content string, overwrite bool) (Saved, error)
	WriteDraft(ctx context.Context, doc Document, content string, discard bool) error
}

func (d Document) Save(ctx context.Context, store Store, content string, overwrite bool) (Saved, error) {
	if err := d.validate(ctx); err != nil {
		return Saved{}, err
	}
	return store.Save(ctx, d, content, overwrite)
}

func (d Document) WriteDraft(ctx context.Context, store Store, content string, discard bool) error {
	if err := d.validate(ctx); err != nil {
		return err
	}
	return store.WriteDraft(ctx, d, content, discard)
}

func (d Document) validate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := documents.NewMarkdownDraftIdentity(d.SourceID, d.OwnerPath, d.Root, d.Path)
	return err
}
