package syncfolder

import (
	"bytes"
	"encoding/json"
	"strings"
)

type parsedBlock struct {
	raw       json.RawMessage
	canon     string
	canonNoID string
	id        string
}

type blockMatchPair struct {
	aIdx int
	bIdx int
}

type blockEditHunk struct {
	start  int // inclusive index in base [0..len(base)]
	end    int // exclusive index in base [start..len(base)]
	blocks []parsedBlock
}

// TryMergeNoteBlocks attempts a lossless block-level ProseMirror merge across top-level
// doc.content blocks.
//
// When baseJSON is non-empty, it performs a 3-way merge aligning blocks via stable attrs.id
// (when present) or canonicalized structural LCS (when absent). Disjoint block modifications,
// deletions of untouched blocks, non-overlapping insertions, and identical edits merge cleanly;
// conflicting modifications to the same block (or modify vs. delete) return ok=false so
// conflict-copy preservation triggers safely.
//
// When baseJSON is empty/nil, it safely merges documents that share a non-empty common block
// sequence with either concurrent non-empty appends to a shared prefix (ordered deterministically)
// or non-overlapping insertions at distinct positions, returning ok=false on any ambiguity.
func TryMergeNoteBlocks(baseJSON, localJSON, remoteJSON json.RawMessage) (merged json.RawMessage, ok bool) {
	localBlocks, localExtra, okL := parseProseMirrorDocBlocks(localJSON)
	remoteBlocks, remoteExtra, okR := parseProseMirrorDocBlocks(remoteJSON)
	if !okL || !okR {
		return nil, false
	}

	extra := localExtra
	if len(extra) == 0 && len(remoteExtra) > 0 {
		extra = remoteExtra
	}

	// Fast path: identical canonical documents.
	if blocks, eq := pickIdenticalBlockList(localBlocks, remoteBlocks); eq {
		return encodeProseMirrorDocBlocks(blocks, extra)
	}

	trimmedBase := bytes.TrimSpace(baseJSON)
	if len(trimmedBase) == 0 || string(trimmedBase) == "null" {
		mergedBlocks, ok := mergeBlocksWithoutBase(localBlocks, remoteBlocks)
		if !ok {
			return nil, false
		}
		return encodeProseMirrorDocBlocks(mergedBlocks, extra)
	}

	baseBlocks, _, okB := parseProseMirrorDocBlocks(trimmedBase)
	if !okB {
		return nil, false
	}

	mergedBlocks, ok := mergeBlocksWithBase(baseBlocks, localBlocks, remoteBlocks)
	if !ok {
		return nil, false
	}
	return encodeProseMirrorDocBlocks(mergedBlocks, extra)
}

func tryMergeNoteTitle(hasBase bool, baseTitle, localTitle, remoteTitle string) (string, bool) {
	if localTitle == remoteTitle {
		return localTitle, true
	}
	if !hasBase {
		return "", false
	}
	if localTitle == baseTitle {
		return remoteTitle, true
	}
	if remoteTitle == baseTitle {
		return localTitle, true
	}
	return "", false
}

func parseProseMirrorDocBlocks(rawJSON json.RawMessage) ([]parsedBlock, map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil, false
	}
	if trimmed[0] == '"' {
		var unwrapped string
		if err := json.Unmarshal(trimmed, &unwrapped); err != nil {
			return nil, nil, false
		}
		trimmed = bytes.TrimSpace([]byte(unwrapped))
		if len(trimmed) == 0 || string(trimmed) == "null" {
			return nil, nil, false
		}
	}
	if trimmed[0] != '{' {
		return nil, nil, false
	}

	var docMap map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &docMap); err != nil || docMap == nil {
		return nil, nil, false
	}

	var docType string
	if rawType, exists := docMap["type"]; !exists || json.Unmarshal(rawType, &docType) != nil || docType != "doc" {
		return nil, nil, false
	}

	var extra map[string]json.RawMessage
	for k, v := range docMap {
		if k == "type" || k == "content" {
			continue
		}
		if extra == nil {
			extra = make(map[string]json.RawMessage)
		}
		extra[k] = v
	}

	var rawItems []json.RawMessage
	if rawContent, exists := docMap["content"]; exists {
		ct := bytes.TrimSpace(rawContent)
		if len(ct) > 0 && string(ct) != "null" {
			if err := json.Unmarshal(ct, &rawItems); err != nil {
				return nil, nil, false
			}
		}
	}

	blocks := make([]parsedBlock, 0, len(rawItems))
	idCounts := make(map[string]int, len(rawItems))

	for _, item := range rawItems {
		var node map[string]any
		if err := json.Unmarshal(item, &node); err != nil || node == nil {
			return nil, nil, false
		}
		typ, _ := node["type"].(string)
		if strings.TrimSpace(typ) == "" {
			return nil, nil, false
		}
		canonBytes, err := json.Marshal(node)
		if err != nil {
			return nil, nil, false
		}
		canon := string(canonBytes)
		canonNoID := canon
		var blkID string

		if attrs, ok := node["attrs"].(map[string]any); ok && attrs != nil {
			if rawID, hasID := attrs["id"]; hasID {
				if idStr, okS := rawID.(string); okS {
					blkID = strings.TrimSpace(idStr)
				}
				attrsCopy := make(map[string]any, len(attrs))
				for ak, av := range attrs {
					if ak == "id" {
						continue
					}
					attrsCopy[ak] = av
				}
				nodeCopy := make(map[string]any, len(node))
				for nk, nv := range node {
					if nk == "attrs" {
						continue
					}
					nodeCopy[nk] = nv
				}
				if len(attrsCopy) > 0 {
					nodeCopy["attrs"] = attrsCopy
				}
				if noIDBytes, err := json.Marshal(nodeCopy); err == nil {
					canonNoID = string(noIDBytes)
				}
			}
		}

		if blkID != "" {
			idCounts[blkID]++
		}
		blocks = append(blocks, parsedBlock{
			raw:       json.RawMessage(canonBytes),
			canon:     canon,
			canonNoID: canonNoID,
			id:        blkID,
		})
	}

	// Ensure ID alignment is strictly 1-to-1 within a document.
	for i := range blocks {
		if blocks[i].id != "" && idCounts[blocks[i].id] > 1 {
			blocks[i].id = ""
		}
	}

	return blocks, extra, true
}

func encodeProseMirrorDocBlocks(blocks []parsedBlock, extra map[string]json.RawMessage) (json.RawMessage, bool) {
	// Reject any merge that would introduce duplicate stable block IDs.
	seenIDs := make(map[string]struct{}, len(blocks))
	for _, b := range blocks {
		if b.id == "" {
			continue
		}
		if _, dup := seenIDs[b.id]; dup {
			return nil, false
		}
		seenIDs[b.id] = struct{}{}
	}

	content := make([]json.RawMessage, 0, max(1, len(blocks)))
	if len(blocks) == 0 {
		content = append(content, json.RawMessage(`{"type":"paragraph"}`))
	} else {
		for _, b := range blocks {
			content = append(content, b.raw)
		}
	}

	if len(extra) == 0 {
		out, err := json.Marshal(struct {
			Type    string            `json:"type"`
			Content []json.RawMessage `json:"content"`
		}{
			Type:    "doc",
			Content: content,
		})
		if err != nil {
			return nil, false
		}
		return json.RawMessage(out), true
	}

	outMap := make(map[string]any, len(extra)+2)
	for k, v := range extra {
		outMap[k] = v
	}
	outMap["type"] = "doc"
	outMap["content"] = content
	out, err := json.Marshal(outMap)
	if err != nil {
		return nil, false
	}
	return json.RawMessage(out), true
}

func mergeBlocksWithBase(base, local, remote []parsedBlock) ([]parsedBlock, bool) {
	matchesA := alignBaseToSide(base, local)
	matchesB := alignBaseToSide(base, remote)

	hunksA, unchangedMapA := buildEditHunks(base, local, matchesA)
	hunksB, unchangedMapB := buildEditHunks(base, remote, matchesB)

	n := len(base)
	out := make([]parsedBlock, 0, max(len(local), len(remote))+4)

	emitUnchangedRange := func(from, to int) {
		for bi := from; bi < to; bi++ {
			li, okL := unchangedMapA[bi]
			ri, okR := unchangedMapB[bi]
			if okL && okR {
				out = append(out, pickUnchangedBlock(base[bi], local[li], remote[ri]))
			} else if okL {
				out = append(out, local[li])
			} else if okR {
				out = append(out, remote[ri])
			} else {
				out = append(out, base[bi])
			}
		}
	}

	cursor := 0
	ia, ib := 0, 0

	for {
		nextA := n + 1
		if ia < len(hunksA) {
			nextA = hunksA[ia].start
		}
		nextB := n + 1
		if ib < len(hunksB) {
			nextB = hunksB[ib].start
		}
		nextPos := min(nextA, nextB)
		if nextPos > n {
			if cursor < n {
				emitUnchangedRange(cursor, n)
			}
			break
		}

		if cursor < nextPos {
			emitUnchangedRange(cursor, nextPos)
			cursor = nextPos
		}

		// 1. Handle pure insertions at gap `cursor` ([cursor..cursor)) before any block range starting at `cursor`.
		hasInsA := ia < len(hunksA) && hunksA[ia].start == cursor && hunksA[ia].end == cursor
		hasInsB := ib < len(hunksB) && hunksB[ib].start == cursor && hunksB[ib].end == cursor
		if hasInsA && hasInsB {
			if same, eq := pickIdenticalBlockList(hunksA[ia].blocks, hunksB[ib].blocks); eq {
				out = append(out, same...)
			} else {
				out = appendOrderedBlockSlices(out, hunksA[ia].blocks, hunksB[ib].blocks)
			}
			ia++
			ib++
			continue
		}
		if hasInsA {
			out = append(out, hunksA[ia].blocks...)
			ia++
			continue
		}
		if hasInsB {
			out = append(out, hunksB[ib].blocks...)
			ib++
			continue
		}

		// 2. Handle replacement/deletion range hunks starting at `cursor` (end > cursor).
		hasRangeA := ia < len(hunksA) && hunksA[ia].start == cursor
		hasRangeB := ib < len(hunksB) && hunksB[ib].start == cursor

		switch {
		case hasRangeA && hasRangeB:
			hA := hunksA[ia]
			hB := hunksB[ib]
			if hA.end != hB.end {
				return nil, false
			}
			same, eq := pickIdenticalBlockList(hA.blocks, hB.blocks)
			if !eq {
				return nil, false
			}
			out = append(out, same...)
			cursor = hA.end
			ia++
			ib++

		case hasRangeA:
			hA := hunksA[ia]
			// Fail if B has any edit or insertion strictly inside [cursor, hA.end).
			if ib < len(hunksB) && hunksB[ib].start < hA.end {
				return nil, false
			}
			out = append(out, hA.blocks...)
			cursor = hA.end
			ia++

		case hasRangeB:
			hB := hunksB[ib]
			// Fail if A has any edit or insertion strictly inside [cursor, hB.end).
			if ia < len(hunksA) && hunksA[ia].start < hB.end {
				return nil, false
			}
			out = append(out, hB.blocks...)
			cursor = hB.end
			ib++
		}
	}

	return out, true
}

func alignBaseToSide(base, side []parsedBlock) []blockMatchPair {
	m, n := len(base), len(side)
	if m == 0 || n == 0 {
		return nil
	}

	weight := func(b, s parsedBlock) int {
		if b.id != "" && s.id != "" {
			if b.id != s.id {
				return 0
			}
			if b.canonNoID == s.canonNoID {
				return 4
			}
			return 3
		}
		if b.canonNoID == s.canonNoID {
			return 2
		}
		return 0
	}

	// Suffix DP so forward reconstruction greedily anchors the earliest matching prefix blocks.
	dp := make([]int, (m+1)*(n+1))
	stride := n + 1
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			best := dp[(i+1)*stride+j]
			if alt := dp[i*stride+(j+1)]; alt > best {
				best = alt
			}
			if w := weight(base[i], side[j]); w > 0 {
				if cand := w + dp[(i+1)*stride+(j+1)]; cand >= best {
					best = cand
				}
			}
			dp[i*stride+j] = best
		}
	}

	var pairs []blockMatchPair
	i, j := 0, 0
	for i < m && j < n {
		if w := weight(base[i], side[j]); w > 0 && dp[i*stride+j] == w+dp[(i+1)*stride+(j+1)] {
			pairs = append(pairs, blockMatchPair{aIdx: i, bIdx: j})
			i++
			j++
			continue
		}
		if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
			i++
		} else {
			j++
		}
	}
	return pairs
}

func buildEditHunks(base, side []parsedBlock, matches []blockMatchPair) ([]blockEditHunk, map[int]int) {
	var hunks []blockEditHunk
	unchanged := make(map[int]int, len(matches))

	prevB, prevS := 0, 0
	for _, mp := range matches {
		if mp.aIdx > prevB || mp.bIdx > prevS {
			hunks = append(hunks, blockEditHunk{
				start:  prevB,
				end:    mp.aIdx,
				blocks: side[prevS:mp.bIdx],
			})
		}
		if base[mp.aIdx].canonNoID != side[mp.bIdx].canonNoID {
			// Matched by stable attrs.id, with substantive block modification in-place.
			hunks = append(hunks, blockEditHunk{
				start:  mp.aIdx,
				end:    mp.aIdx + 1,
				blocks: side[mp.bIdx : mp.bIdx+1],
			})
		} else {
			unchanged[mp.aIdx] = mp.bIdx
		}
		prevB = mp.aIdx + 1
		prevS = mp.bIdx + 1
	}

	if prevB < len(base) || prevS < len(side) {
		hunks = append(hunks, blockEditHunk{
			start:  prevB,
			end:    len(base),
			blocks: side[prevS:],
		})
	}
	return hunks, unchanged
}

func mergeBlocksWithoutBase(local, remote []parsedBlock) ([]parsedBlock, bool) {
	if len(local) == 0 || len(remote) == 0 {
		return nil, false
	}

	// If any stable block ID exists in both documents with different content, both sides
	// modified the same block without agreement -> conflict!
	localByID := make(map[string]parsedBlock, len(local))
	for _, b := range local {
		if b.id != "" {
			localByID[b.id] = b
		}
	}
	for _, b := range remote {
		if b.id != "" {
			if lb, exists := localByID[b.id]; exists && lb.canonNoID != b.canonNoID {
				return nil, false
			}
		}
	}

	anchors := alignExactBlocks(local, remote)
	m := len(anchors)
	if m == 0 {
		return nil, false
	}
	// Without a base ancestor, if one document is a strict subset of the other (zero unanchored
	// blocks on one side), we cannot distinguish an insertion on the longer side from a deletion
	// on the shorter side; fail safe to preserve conflict copies.
	if len(local) == m || len(remote) == m {
		return nil, false
	}

	insL := make([][]parsedBlock, m+1)
	insR := make([][]parsedBlock, m+1)
	prevL, prevR := 0, 0
	for g, anc := range anchors {
		insL[g] = local[prevL:anc.aIdx]
		insR[g] = remote[prevR:anc.bIdx]
		prevL = anc.aIdx + 1
		prevR = anc.bIdx + 1
	}
	insL[m] = local[prevL:]
	insR[m] = remote[prevR:]

	// Check whether any interior/leading gaps have changes.
	hasPriorInsertion := false
	for g := 0; g < m; g++ {
		if len(insL[g]) > 0 && len(insR[g]) > 0 {
			// Overlapping modifications/insertions at the same interior gap without base -> conflict!
			return nil, false
		}
		if len(insL[g]) > 0 || len(insR[g]) > 0 {
			hasPriorInsertion = true
		}
	}

	// Trailing gap `m` can merge concurrent appends ONLY when the shared prefix `0..m-1`
	// matched cleanly with no interior divergences (pure prefix + append A vs prefix + append B).
	if len(insL[m]) > 0 && len(insR[m]) > 0 && hasPriorInsertion {
		return nil, false
	}

	out := make([]parsedBlock, 0, len(local)+len(remote)-m)
	for g := 0; g <= m; g++ {
		switch {
		case len(insL[g]) > 0 && len(insR[g]) > 0:
			if same, eq := pickIdenticalBlockList(insL[g], insR[g]); eq {
				out = append(out, same...)
			} else {
				out = appendOrderedBlockSlices(out, insL[g], insR[g])
			}
		case len(insL[g]) > 0:
			out = append(out, insL[g]...)
		case len(insR[g]) > 0:
			out = append(out, insR[g]...)
		}
		if g < m {
			anc := anchors[g]
			out = append(out, pickDeterministicEqualBlock(local[anc.aIdx], remote[anc.bIdx]))
		}
	}
	return out, true
}

func alignExactBlocks(a, b []parsedBlock) []blockMatchPair {
	m, n := len(a), len(b)
	equal2Way := func(x, y parsedBlock) bool {
		if x.id != "" && y.id != "" && x.id != y.id {
			return false
		}
		return x.canonNoID == y.canonNoID
	}

	dp := make([]int, (m+1)*(n+1))
	stride := n + 1
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			best := dp[(i+1)*stride+j]
			if alt := dp[i*stride+(j+1)]; alt > best {
				best = alt
			}
			if equal2Way(a[i], b[j]) {
				if cand := 1 + dp[(i+1)*stride+(j+1)]; cand >= best {
					best = cand
				}
			}
			dp[i*stride+j] = best
		}
	}

	var pairs []blockMatchPair
	i, j := 0, 0
	for i < m && j < n {
		if equal2Way(a[i], b[j]) && dp[i*stride+j] == 1+dp[(i+1)*stride+(j+1)] {
			pairs = append(pairs, blockMatchPair{aIdx: i, bIdx: j})
			i++
			j++
			continue
		}
		if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
			i++
		} else {
			j++
		}
	}
	return pairs
}

func pickUnchangedBlock(baseBlk, localBlk, remoteBlk parsedBlock) parsedBlock {
	if baseBlk.id != "" {
		return baseBlk
	}
	return pickDeterministicEqualBlock(localBlk, remoteBlk)
}

func pickDeterministicEqualBlock(a, b parsedBlock) parsedBlock {
	if a.id != "" && b.id == "" {
		return a
	}
	if b.id != "" && a.id == "" {
		return b
	}
	if a.canon <= b.canon {
		return a
	}
	return b
}

func pickIdenticalBlockList(a, b []parsedBlock) ([]parsedBlock, bool) {
	if len(a) != len(b) {
		return nil, false
	}
	out := make([]parsedBlock, len(a))
	for i := range a {
		if a[i].id != "" && b[i].id != "" && a[i].id != b[i].id {
			return nil, false
		}
		if a[i].canonNoID != b[i].canonNoID {
			return nil, false
		}
		out[i] = pickDeterministicEqualBlock(a[i], b[i])
	}
	return out, true
}

func compareParsedBlockSlices(a, b []parsedBlock) int {
	limit := min(len(a), len(b))
	for i := 0; i < limit; i++ {
		if cmp := strings.Compare(a[i].canonNoID, b[i].canonNoID); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a[i].canon, b[i].canon); cmp != 0 {
			return cmp
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	default:
		return 0
	}
}

func appendOrderedBlockSlices(dst, a, b []parsedBlock) []parsedBlock {
	if compareParsedBlockSlices(a, b) <= 0 {
		dst = append(dst, a...)
		dst = append(dst, b...)
		return dst
	}
	dst = append(dst, b...)
	dst = append(dst, a...)
	return dst
}

func canonicalJSONBytesEqual(a, b []byte) bool {
	ta := bytes.TrimSpace(a)
	tb := bytes.TrimSpace(b)
	if bytes.Equal(ta, tb) {
		return true
	}
	if len(ta) == 0 || len(tb) == 0 {
		return false
	}
	var va, vb any
	if json.Unmarshal(ta, &va) != nil || json.Unmarshal(tb, &vb) != nil {
		return false
	}
	ca, errA := json.Marshal(va)
	cb, errB := json.Marshal(vb)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ca, cb)
}

