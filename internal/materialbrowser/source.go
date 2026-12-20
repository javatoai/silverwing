// Package materialbrowser defines the source, access and editing contracts
// shared by task materials and a project checkout.
package materialbrowser

import (
	"path/filepath"
	"strings"

	"silverwing-go/internal/documents"
)

// Source is an immutable view of a directory. OwnerPath identifies the owner
// of the reading session and need not equal the visible directory.
type Source struct {
	ID, OwnerPath, CreatedAt, Root        string
	Status, FailureReason, RequirementURL string
	Permissions                           documents.MaterialsDescriptor
}

// Sources is consumed on the UI thread. Lookup is also used to reconcile
// operations that finish after another directory has been selected.
type Sources interface {
	Current() Source
	Lookup(id string) Source
}

type Fixed struct{ Source }

func (f Fixed) Current() Source { return f.Source }
func (f Fixed) Lookup(id string) Source {
	if id == "" || id != f.ID {
		return Source{}
	}
	return f.Source
}

func (s Source) Ready() bool {
	return strings.EqualFold(strings.TrimSpace(s.Status), "READY") && strings.TrimSpace(s.Root) != ""
}

func (s Source) Failed() bool {
	return strings.EqualFold(strings.TrimSpace(s.Status), "FAILED")
}

func (s Source) DefaultDirectory() string {
	if s.Permissions.OwnedRoot != "" {
		return s.Permissions.OwnedRoot
	}
	if s.Permissions.ReadRoot != "" {
		return s.Permissions.ReadRoot
	}
	return s.Root
}

// WithLegacyPermissions only adapts snapshots without a descriptor. In
// particular, an explicit NONE must never acquire write access from a path.
func (s Source) WithLegacyPermissions(subdirectory string) Source {
	if s.Permissions.Kind != "" || s.Root == "" {
		return s
	}
	root := filepath.Clean(s.Root)
	if scope, local := documents.LocalScope(filepath.Join(root, documents.LocalMaterialsSubdirectory)); local {
		if filepath.Clean(scope.Base) != filepath.Clean(s.OwnerPath) {
			s.Permissions = documents.MaterialsDescriptor{Kind: documents.MaterialsNone, ReadRoot: root}
			return s
		}
		s.Permissions = descriptor(documents.MaterialsLocal, scope)
		return s
	}
	if annual, ok := documents.AnnualScope(filepath.Join(root, "__scope__")); ok && annual.Root == root {
		s.Permissions = documents.MaterialsDescriptor{Kind: documents.MaterialsNone, ReadRoot: root}
		if own, ok := documents.AnnualScope(filepath.Join(root, subdirectory)); ok && own.Root == root {
			s.Permissions = descriptor(documents.MaterialsAnnual, own)
		}
		return s
	}
	s.Permissions = documents.MaterialsDescriptor{Kind: documents.MaterialsLocal, ReadRoot: root, OwnedRoot: root, CanWrite: true}
	return s
}

func descriptor(kind documents.MaterialsKind, scope documents.MaterialsScope) documents.MaterialsDescriptor {
	return documents.MaterialsDescriptor{Kind: kind, ReadRoot: scope.Root, OwnedRoot: scope.Owned, TemporaryRoot: scope.Temporary, CanWrite: true}
}
