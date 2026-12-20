package desktop

// restoreMaterialsDraftForOpening keeps the draft visible while the caller
// reads the selected file again. The disk read must still reach
// seedMarkdownAutosave so external changes are checked against the draft's
// original baseline rather than accepted as a new baseline.
func (s *materialsController) restoreMaterialsDraftForOpening(path, key string) {
	if documentKindForPath(path) == "markdown" {
		ref, ok := s.documentSaveRef(key)
		if !ok || !markdownSaveRefWritable(ref) || ref.kind != "material-markdown" {
			return
		}
	}
	if draft, ok := s.state.documentDrafts[path]; ok {
		s.state.documentContent = draft
		s.state.documentDirty = true
	}
	if s.state.markdownAutosave == nil {
		return
	}
	if key == "" {
		return
	}
	if ref, ok := s.documentSaveRef(key); ok {
		s.state.documentHash = ref.hash
	}
	content, ok := s.state.markdownAutosave.Content(key)
	if !ok {
		return
	}
	status := s.state.markdownAutosave.Status(key)
	s.state.documentContent = content
	s.state.documentDirty = status.Dirty
	if status.Dirty {
		if s.state.documentDrafts == nil {
			s.state.documentDrafts = make(map[string]string)
		}
		if s.state.documentDirtyMap == nil {
			s.state.documentDirtyMap = make(map[string]bool)
		}
		s.state.documentDrafts[path] = content
		s.state.documentDirtyMap[path] = true
	} else {
		// A save can finish while another document is selected. Its autosave
		// state is authoritative even if the path-only UI cache is still dirty.
		delete(s.state.documentDrafts, path)
		delete(s.state.documentDirtyMap, path)
	}
}
