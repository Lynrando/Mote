package noteops

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

const (
	// SearchModeFTS uses strict all-terms lexical FTS5/substring search (default).
	SearchModeFTS = "fts"
	// SearchModeHybrid combines FTS5 + OR-term recall with pure-Go hashed character-3-gram &
	// word-token TF-IDF cosine similarity reranking, structural boosts, and recency tie-break.
	SearchModeHybrid = "hybrid"
)

// ParseSearchMode validates and normalizes a search mode parameter ("", "fts", or "hybrid").
func ParseSearchMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", SearchModeFTS:
		return SearchModeFTS, nil
	case SearchModeHybrid:
		return SearchModeHybrid, nil
	default:
		return "", &BadRequestError{
			Code:    "invalid_search_mode",
			Message: fmt.Sprintf("invalid search mode %q (expected fts or hybrid)", raw),
		}
	}
}

type hybridNoteRecaller interface {
	HybridRecallNotes(ctx context.Context, query string, tokens []string, includeDeleted bool, limit int) ([]db.HybridSearchCandidate, error)
}

// HybridSearchNotes performs hybrid lexical + pure-Go TF-IDF vector search over notes.
func (s *Service) HybridSearchNotes(ctx context.Context, in SearchNotesInput) (*NoteListResult, error) {
	in.Mode = SearchModeHybrid
	return s.SearchNotes(ctx, in)
}

// SearchDetailedWithMode executes GET /api/v1/search?q=&limit=&hidden=&mode= returning ranked hits with snippets.
func (s *Service) SearchDetailedWithMode(ctx context.Context, query string, limit int, vis VisibilityFilter, mode string) (*SearchResult, error) {
	normMode, err := ParseSearchMode(mode)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if limit <= 0 {
		limit = 30
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if query == "" {
		return &SearchResult{Results: []SearchHit{}}, nil
	}

	in := SearchNotesInput{
		Query:      query,
		Mode:       normMode,
		Scope:      "all",
		Visibility: vis,
		Limit:      limit,
	}
	var (
		ws     *workspaceSnapshot
		scored []scoredNote
	)
	if normMode == SearchModeHybrid {
		ws, scored, err = s.hybridSearchScored(ctx, in)
	} else {
		ws, scored, err = s.searchScored(ctx, in)
	}
	if err != nil {
		return nil, err
	}

	snippetTerms := strings.Fields(strings.ToLower(query))
	if normMode == SearchModeHybrid {
		toks := db.TokenizeHybridQuery(query)
		if len(toks) > 0 {
			snippetTerms = toks
		}
	}
	end := min(limit, len(scored))
	hits := make([]SearchHit, 0, end)
	for _, item := range scored[:end] {
		sum := ws.buildNoteSummary(item.note)
		hits = append(hits, SearchHit{
			ID:              sum.ID,
			ShortID:         sum.ShortID,
			Title:           sum.Title,
			Excerpt:         sum.Excerpt,
			Snippet:         buildSearchSnippet(item.note.PlainText, sum.Excerpt, snippetTerms),
			MatchedHeading:  s.resolveMatchedHeading(ctx, item.note, snippetTerms),
			FolderID:        sum.FolderID,
			FolderPath:      sum.FolderPath,
			DatabaseID:      sum.DatabaseID,
			Tags:            sum.Tags,
			UpdatedAt:       sum.UpdatedAt,
			HiddenAt:        sum.HiddenAt,
			Hidden:          sum.Hidden,
			EffectiveHidden: sum.EffectiveHidden,
		})
	}
	return &SearchResult{Results: hits}, nil
}

type hybridScoredCandidate struct {
	note  model.Note
	score float64
}

func (s *Service) hybridSearchScored(ctx context.Context, in SearchNotesInput) (*workspaceSnapshot, []scoredNote, error) {
	rawQuery := strings.TrimSpace(in.Query)
	if rawQuery == "" {
		return nil, nil, nil
	}
	queryLower := strings.ToLower(rawQuery)
	tokens := db.TokenizeHybridQuery(rawQuery)
	if len(tokens) == 0 {
		tokens = strings.Fields(queryLower)
	}
	if len(tokens) == 0 {
		return nil, nil, nil
	}

	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	if scope == "" {
		if strings.TrimSpace(in.Folder) != "" {
			scope = "folder"
		} else {
			scope = "all"
		}
	}

	recaller, hasSQLRecall := s.store.(hybridNoteRecaller)
	plainGetter, hasPlainGetter := s.store.(noteSearcher)

	var (
		ws  *workspaceSnapshot
		err error
	)
	if hasSQLRecall {
		ws, err = s.loadWorkspaceMetadata(ctx)
	} else {
		ws, err = s.loadWorkspace(ctx)
	}
	if err != nil {
		return nil, nil, err
	}

	var targetFolderSet map[string]bool
	if strings.TrimSpace(in.Folder) != "" {
		f, fErr := ws.resolveFolderRef(in.Folder, false)
		if fErr != nil {
			return nil, nil, fErr
		}
		includeSub := true
		if in.IncludeSubfolders != nil {
			includeSub = *in.IncludeSubfolders
		}
		if includeSub {
			targetFolderSet = ws.folderSubtreeSet(f.ID)
		} else {
			targetFolderSet = map[string]bool{f.ID: true}
		}
	}

	targetTagID := ""
	if strings.TrimSpace(in.Tag) != "" {
		targetTagID = ws.resolveTagOptionID(in.Tag)
	}

	tagLabelLower := make(map[string]string, len(ws.tagLabelByID))
	for id, lbl := range ws.tagLabelByID {
		tagLabelLower[id] = strings.ToLower(lbl)
	}
	folderPathLower := make(map[string]string, len(ws.folderPaths))
	for id, fp := range ws.folderPaths {
		folderPathLower[id] = strings.ToLower(fp)
	}

	// Build scoped & visibility-filtered active candidate universe first so hidden notes NEVER leak.
	scopedByID := make(map[string]model.Note, len(ws.notes))
	for _, n := range ws.notes {
		if !matchesScope(ws, n, scope, targetFolderSet) {
			continue
		}
		if scope != "trash" && !in.Visibility.Matches(ws.isNoteEffectiveHidden(n)) {
			continue
		}
		if targetTagID != "" && !noteHasTag(ws, n.ID, targetTagID) {
			continue
		}
		scopedByID[n.ID] = n
	}
	if len(scopedByID) == 0 {
		return ws, nil, nil
	}

	type rawCandidate struct {
		note     model.Note
		ftsScore float64
	}
	candMap := make(map[string]*rawCandidate, 64)

	// 1. Recall from SQLite FTS5 + OR-term lexical search.
	if hasSQLRecall {
		includeDel := scope == "trash"
		rows, rErr := recaller.HybridRecallNotes(ctx, rawQuery, tokens, includeDel, 400)
		if rErr != nil {
			return nil, nil, rErr
		}
		for _, r := range rows {
			meta, ok := scopedByID[r.ID]
			if !ok {
				continue
			}
			meta.PlainText = r.PlainText
			candMap[r.ID] = &rawCandidate{
				note:     meta,
				ftsScore: r.FTSScore,
			}
		}
	}

	// 2. Recall notes matching resolved tag labels or folder paths (or full scan when store lacks SQL recall).
	var needPlainIDs []string
	for id, n := range scopedByID {
		if _, already := candMap[id]; already {
			continue
		}
		metaHit := false
		for _, tid := range ws.noteTagIDs(n.ID) {
			lbl := tagLabelLower[tid]
			if lbl == "" {
				lbl = strings.ToLower(tid)
			}
			for _, tok := range tokens {
				if strings.Contains(lbl, tok) {
					metaHit = true
					break
				}
			}
			if metaHit {
				break
			}
		}
		if !metaHit {
			if eff := ws.resolveNoteFolder(n.FolderID); eff != nil {
				fp := folderPathLower[*eff]
				for _, tok := range tokens {
					if fp != "" && strings.Contains(fp, tok) {
						metaHit = true
						break
					}
				}
			}
		}
		if !metaHit && !hasSQLRecall {
			tl := strings.ToLower(n.Title)
			pl := strings.ToLower(n.PlainText)
			for _, tok := range tokens {
				if strings.Contains(tl, tok) || strings.Contains(pl, tok) {
					metaHit = true
					break
				}
			}
		}
		if metaHit {
			cp := n
			candMap[id] = &rawCandidate{note: cp, ftsScore: 2.0}
			if hasSQLRecall && hasPlainGetter && cp.PlainText == "" {
				needPlainIDs = append(needPlainIDs, id)
			}
		}
	}

	if len(needPlainIDs) > 0 && hasPlainGetter {
		ptMap, pErr := plainGetter.GetNotesPlainText(ctx, needPlainIDs)
		if pErr != nil {
			return nil, nil, pErr
		}
		for _, id := range needPlainIDs {
			if c, ok := candMap[id]; ok {
				c.note.PlainText = ptMap[id]
			}
		}
	}

	if len(candMap) == 0 {
		return ws, nil, nil
	}

	// Prepare per-candidate feature maps and document frequencies for dynamic TF-IDF weighting.
	type docBundle struct {
		cand       *rawCandidate
		feats      map[uint32]float32
		titleLower string
		bodyLower  string
		tagsLower  []string
		folderPath string
		firstLines []string
	}
	bundles := make([]docBundle, 0, len(candMap))
	dfCounts := make(map[uint32]int, 512)
	tokDF := make([]int, len(tokens))
	maxFTS := 0.0

	for _, c := range candMap {
		if c.ftsScore > maxFTS {
			maxFTS = c.ftsScore
		}
		tl := strings.ToLower(strings.TrimSpace(c.note.Title))
		bl := strings.ToLower(c.note.PlainText)
		var tagsL []string
		for _, tid := range ws.noteTagIDs(c.note.ID) {
			lbl := tagLabelLower[tid]
			if lbl == "" {
				lbl = strings.ToLower(tid)
			}
			if lbl != "" {
				tagsL = append(tagsL, lbl)
			}
		}
		fp := ""
		if eff := ws.resolveNoteFolder(c.note.FolderID); eff != nil {
			fp = folderPathLower[*eff]
		}

		var headLines []string
		for _, line := range strings.SplitN(bl, "\n", 12) {
			clean := strings.TrimSpace(line)
			if clean != "" {
				headLines = append(headLines, clean)
				if len(headLines) >= 4 {
					break
				}
			}
		}

		feats := make(map[uint32]float32, 96)
		db.AccumulateHybridFeatures(feats, c.note.Title, 2.6)
		if len(tagsL) > 0 {
			db.AccumulateHybridFeatures(feats, strings.Join(tagsL, " "), 2.2)
		}
		if fp != "" {
			db.AccumulateHybridFeatures(feats, fp, 1.2)
		}
		if len(headLines) > 0 {
			db.AccumulateHybridFeatures(feats, strings.Join(headLines, " "), 1.4)
		}
		db.AccumulateHybridFeatures(feats, c.note.PlainText, 1.0)

		for h := range feats {
			dfCounts[h]++
		}
		for ti, tok := range tokens {
			inTag := false
			for _, tg := range tagsL {
				if strings.Contains(tg, tok) {
					inTag = true
					break
				}
			}
			if strings.Contains(tl, tok) || inTag || (fp != "" && strings.Contains(fp, tok)) || strings.Contains(bl, tok) {
				tokDF[ti]++
			}
		}

		bundles = append(bundles, docBundle{
			cand:       c,
			feats:      feats,
			titleLower: tl,
			bodyLower:  bl,
			tagsLower:  tagsL,
			folderPath: fp,
			firstLines: headLines,
		})
	}

	// Build IDF weights over the active workspace total note count (not just recalled subset)
	// so selective terms shared across the top recalled hits retain high discriminative weight.
	corpusSize := max(len(scopedByID), len(bundles)+1)
	idf := make(map[uint32]float32, len(dfCounts))
	for h, df := range dfCounts {
		idf[h] = float32(math.Log(1.0 + float64(corpusSize+1)/float64(df+1)))
	}

	tokWeights := make([]float64, len(tokens))
	var totalTokWeight float64
	for ti := range tokens {
		w := math.Log(1.2 + float64(corpusSize+1)/float64(tokDF[ti]+1))
		tokWeights[ti] = w
		totalTokWeight += w
	}
	if totalTokWeight <= 0 {
		totalTokWeight = 1
	}

	queryFeats := db.AccumulateHybridFeatures(nil, rawQuery, 1.5)
	for _, tok := range tokens {
		db.AccumulateHybridFeatures(queryFeats, tok, 1.0)
	}
	queryVec := db.BuildHybridFeatureVector(queryFeats, idf)

	nowMs := s.nowMs()
	ranked := make([]hybridScoredCandidate, 0, len(bundles))

	for _, b := range bundles {
		docVec := db.BuildHybridFeatureVector(b.feats, idf)
		cosine := db.CosineSimilarity256(queryVec, docVec)

		var (
			matchedWeight float64
			titleHits     float64
			tagHits       float64
			headingHits   float64
			matchedTokens int
		)
		for ti, tok := range tokens {
			tw := tokWeights[ti]
			hitAny := false
			if b.titleLower != "" && strings.Contains(b.titleLower, tok) {
				titleHits += tw
				hitAny = true
			}
			for _, tg := range b.tagsLower {
				if strings.Contains(tg, tok) {
					tagHits += tw
					hitAny = true
					break
				}
			}
			for _, hl := range b.firstLines {
				if strings.Contains(hl, tok) {
					headingHits += tw
					hitAny = true
					break
				}
			}
			if b.folderPath != "" && strings.Contains(b.folderPath, tok) {
				hitAny = true
			}
			if b.bodyLower != "" && strings.Contains(b.bodyLower, tok) {
				hitAny = true
			}
			if hitAny {
				matchedWeight += tw
				matchedTokens++
			}
		}

		coverage := matchedWeight / totalTokWeight
		normBM25 := 0.0
		if maxFTS > 0 {
			normBM25 = math.Log1p(b.cand.ftsScore) / math.Log1p(maxFTS)
		}
		lexicalScore := 0.55*coverage + 0.45*normBM25

		// Exact & structural boost (title, tags, headings, exact phrase).
		structural := 0.0
		if b.titleLower != "" {
			if b.titleLower == queryLower {
				structural += 1.0
			} else if strings.Contains(b.titleLower, queryLower) {
				structural += 0.65
			}
		}
		if len(tokens) > 1 && strings.Contains(b.bodyLower, queryLower) {
			structural += 0.35
		}
		structural += 0.45 * (titleHits / totalTokWeight)
		structural += 0.35 * (tagHits / totalTokWeight)
		structural += 0.20 * (headingHits / totalTokWeight)
		if structural > 1.5 {
			structural = 1.5
		}

		// Mild recency tie-break (0 .. 0.03).
		ageDays := 0.0
		if nowMs > b.cand.note.UpdatedAt && b.cand.note.UpdatedAt > 0 {
			ageDays = float64(nowMs-b.cand.note.UpdatedAt) / (1000.0 * 60.0 * 60.0 * 24.0)
		}
		recency := 1.0 / (1.0 + ageDays/30.0)

		combined := 0.38*lexicalScore + 0.34*cosine + 0.25*structural + 0.03*recency
		if matchedTokens == 0 && cosine < 0.12 {
			continue
		}
		ranked = append(ranked, hybridScoredCandidate{
			note:  b.cand.note,
			score: combined,
		})
	}

	sort.Slice(ranked, func(i, j int) bool {
		if math.Abs(ranked[i].score-ranked[j].score) > 1e-9 {
			return ranked[i].score > ranked[j].score
		}
		if ranked[i].note.UpdatedAt != ranked[j].note.UpdatedAt {
			return ranked[i].note.UpdatedAt > ranked[j].note.UpdatedAt
		}
		return ranked[i].note.ID > ranked[j].note.ID
	})

	out := make([]scoredNote, len(ranked))
	for i, r := range ranked {
		out[i] = scoredNote{
			note:  r.note,
			score: int(math.Round(r.score * 10000)),
		}
	}
	return ws, out, nil
}
