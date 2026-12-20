package taskmenu

import "testing"

func TestMenuCapabilitiesAreIndependentOfSelection(t *testing.T) {
	state := State{HasBackend: true, HasPath: true, Codex: true, CanMerge: true, MaterialsReady: true}
	for _, cmd := range []Command{OpenCodex, LinkRequirement, RefreshStatuses, MergeMain, CopyDirectory, RegenerateInstructions, CopyMaterials, Pin, Archive, Delete} {
		if !state.Allows(cmd) {
			t.Fatalf("expected available command %v", cmd)
		}
	}
	state.Busy = true
	for _, cmd := range []Command{OpenCodex, LinkRequirement, MergeMain, RegenerateInstructions, Archive, Delete} {
		if state.Allows(cmd) {
			t.Fatalf("busy: admitted command %v", cmd)
		}
	}
	for _, cmd := range []Command{OpenDirectory, CopyDirectory, CopyMaterials, RefreshStatuses} {
		if !state.Allows(cmd) {
			t.Fatalf("busy: lost independent command %v", cmd)
		}
	}
	state.Refreshing = true
	if state.Allows(RefreshStatuses) {
		t.Fatal("admitted duplicate refresh")
	}
	state.Busy, state.Pinned, state.Archived = false, true, true
	if state.Allows(Pin) || state.Allows(Archive) || state.Allows(MergeMain) || !state.Allows(Unpin) || !state.Allows(Restore) {
		t.Fatal("menu did not revalidate the changed pin and archive state")
	}
	state.HasBackend = false
	if state.Allows(OpenDirectory) || !state.Allows(CopyDirectory) || state.Allows(Separator) {
		t.Fatal("invalid offline menu")
	}
}

func TestMaterialsCommandsAreMutuallyExclusive(t *testing.T) {
	for _, tc := range []struct {
		state State
		want  Command
	}{
		{State{}, PrepareMaterials},
		{State{Linked: true}, ConfigureMaterials},
		{State{Linked: true, MaterialsConfigured: true}, AssociateMaterials},
		{State{Linked: true, MaterialsConfigured: true, MaterialsFailed: true}, RetryMaterials},
		{State{Linked: true, MaterialsReady: true, MaterialsFailed: true}, OpenMaterials},
	} {
		tc.state.HasBackend = true
		for _, cmd := range []Command{PrepareMaterials, ConfigureMaterials, AssociateMaterials, RetryMaterials, OpenMaterials} {
			if tc.state.Allows(cmd) != (cmd == tc.want) {
				t.Errorf("%+v: incorrect command %v, want %v", tc.state, cmd, tc.want)
			}
		}
	}
}
