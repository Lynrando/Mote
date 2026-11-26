package sync

import (
	"sort"

	"github.com/Lynrando/Mote/internal/model"
)

// FolderTreeIndex is the deterministic projection computed by ResolveFolderTree.
type FolderTreeIndex struct {
	// AcyclicParent maps folderID -> parentID after Phase 1 full-graph cycle detachment.
	AcyclicParent map[string]*string
	// EffectiveParent maps folderID -> nearest non-deleted ancestor folderID (nil = root).
	EffectiveParent map[string]*string
	// DetachedCycles contains folder IDs whose outgoing parent edge was logically detached to break a cycle.
	DetachedCycles map[string]bool
	// DetachedList is the sorted list of detached folder IDs.
	DetachedList []string

	byID map[string]model.Folder
}

// ResolveFolderTree runs the exact two-phase pure algorithm shared between Go server and TS client:
//   Phase 1: Build the functional graph over ALL non-purged folders (alive + soft-deleted) and
//            logically detach the outgoing edge of arg min(parent_hlc, id) in every cycle.
//   Phase 2: On the resulting acyclic forest, resolve each folder's nearest alive ancestor
//            (deleted_at == nil), falling back to nil (root / Inbox) if none exists.
func ResolveFolderTree(allNonPurgedFolders []model.Folder) *FolderTreeIndex {
	byID := make(map[string]model.Folder, len(allNonPurgedFolders))
	ids := make([]string, 0, len(allNonPurgedFolders))
	for _, f := range allNonPurgedFolders {
		byID[f.ID] = f
		ids = append(ids, f.ID)
	}
	sort.Strings(ids)

	acyclicParent := make(map[string]*string, len(allNonPurgedFolders))
	detached := make(map[string]bool)

	for _, id := range ids {
		f := byID[id]
		if f.ParentID == nil || *f.ParentID == "" {
			acyclicParent[id] = nil
			continue
		}
		if *f.ParentID == id {
			// Defensive self-loop detachment.
			acyclicParent[id] = nil
			detached[id] = true
			continue
		}
		p := *f.ParentID
		acyclicParent[id] = &p
	}

	// Phase 1: Cycle detection and deterministic breaking across ALL non-purged folders.
	// state: 0 = unvisited, 1 = on current path, 2 = completed.
	state := make(map[string]uint8, len(ids))
	for _, startID := range ids {
		if state[startID] != 0 {
			continue
		}
		var path []string
		pathIdx := make(map[string]int)

		curr := startID
		for {
			if state[curr] == 2 {
				break
			}
			if idx, inPath := pathIdx[curr]; inPath {
				// Cycle detected: path[idx:]
				cycle := path[idx:]
				victim := cycle[0]
				for _, cand := range cycle[1:] {
					if lessCycleEdge(byID[cand], byID[victim]) {
						victim = cand
					}
				}
				acyclicParent[victim] = nil
				detached[victim] = true
				break
			}
			state[curr] = 1
			pathIdx[curr] = len(path)
			path = append(path, curr)

			nextPtr := acyclicParent[curr]
			if nextPtr == nil || *nextPtr == "" {
				break
			}
			if _, exists := byID[*nextPtr]; !exists {
				// Parent does not exist in graph (e.g. not yet synced or purged); no cycle possible.
				break
			}
			curr = *nextPtr
		}

		for _, node := range path {
			state[node] = 2
		}
	}

	detachedList := make([]string, 0, len(detached))
	for id := range detached {
		detachedList = append(detachedList, id)
	}
	sort.Strings(detachedList)

	idx := &FolderTreeIndex{
		AcyclicParent:   acyclicParent,
		EffectiveParent: make(map[string]*string, len(ids)),
		DetachedCycles:  detached,
		DetachedList:    detachedList,
		byID:            byID,
	}

	// Phase 2: Nearest alive ancestor resolution on the acyclic forest.
	for _, id := range ids {
		idx.EffectiveParent[id] = idx.NearestAliveAncestor(acyclicParent[id])
	}
	return idx
}

// NearestAliveAncestor walks up the acyclic forest starting at startID (inclusive)
// and returns the first folder ID with deleted_at == nil, or nil if none exists.
func (idx *FolderTreeIndex) NearestAliveAncestor(startID *string) *string {
	if idx == nil || startID == nil || *startID == "" {
		return nil
	}
	curr := *startID
	for curr != "" {
		f, exists := idx.byID[curr]
		if !exists {
			return nil
		}
		if f.DeletedAt == nil {
			res := f.ID
			return &res
		}
		next := idx.AcyclicParent[f.ID]
		if next == nil || *next == "" {
			return nil
		}
		curr = *next
	}
	return nil
}

// ResolveNoteFolder returns the effective alive folder ID for a note (or nil for Inbox).
func (idx *FolderTreeIndex) ResolveNoteFolder(folderID *string) *string {
	return idx.NearestAliveAncestor(folderID)
}

func lessCycleEdge(a, b model.Folder) bool {
	if a.ParentHLC != b.ParentHLC {
		return a.ParentHLC < b.ParentHLC
	}
	return a.ID < b.ID
}
