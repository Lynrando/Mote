package db

import (
	"context"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Lynrando/Mote/internal/model"
)

// HybridVectorDim is the fixed dimensionality of pure-Go hashed TF-IDF feature vectors.
const HybridVectorDim = 256

// HybridFeatureVector is an L2-normalized signed feature-hashed vector over word tokens
// and character n-grams (works uniformly across Latin, Cyrillic, and CJK scripts).
type HybridFeatureVector [HybridVectorDim]float32

// HybridSearchCandidate holds a recalled candidate note and its raw SQLite FTS5/lexical score.
type HybridSearchCandidate struct {
	ID        string
	Title     string
	PlainText string
	UpdatedAt int64
	FTSScore  float64
}

var englishStopwords = map[string]struct{}{
	"a": {}, "an": {}, "and": {}, "are": {}, "as": {}, "at": {}, "be": {}, "by": {},
	"for": {}, "from": {}, "has": {}, "have": {}, "how": {}, "in": {}, "into": {},
	"is": {}, "it": {}, "its": {}, "of": {}, "on": {}, "or": {}, "that": {}, "the": {},
	"their": {}, "this": {}, "to": {}, "was": {}, "were": {}, "what": {}, "when": {},
	"where": {}, "which": {}, "who": {}, "will": {}, "with": {},
}

// IsCJKRune reports whether r belongs to Han, Hiragana, Katakana, or Hangul scripts
// where words are commonly written without whitespace delimiters.
func IsCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

// TokenizeHybridQuery splits a natural-language or keyword query into deduplicated lowercase
// search tokens, expanding contiguous CJK phrases (>2 runes) into overlapping 2-grams and 3-grams
// so partial concept matches recall reliably across both English and CJK queries.
func TokenizeHybridQuery(query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}

	var rawTokens []string
	var cur []rune
	curCJK := false
	flush := func() {
		if len(cur) == 0 {
			return
		}
		seg := string(cur)
		if curCJK {
			rawTokens = append(rawTokens, seg)
			if len(cur) > 2 {
				for i := 0; i+2 <= len(cur); i++ {
					rawTokens = append(rawTokens, string(cur[i:i+2]))
				}
			}
			if len(cur) > 3 {
				for i := 0; i+3 <= len(cur); i++ {
					rawTokens = append(rawTokens, string(cur[i:i+3]))
				}
			}
		} else {
			rawTokens = append(rawTokens, seg)
		}
		cur = cur[:0]
	}

	for _, r := range q {
		if r == 0 {
			flush()
			continue
		}
		if IsCJKRune(r) {
			if len(cur) > 0 && !curCJK {
				flush()
			}
			curCJK = true
			cur = append(cur, r)
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			if len(cur) > 0 && curCJK {
				flush()
			}
			if r == '-' && len(cur) == 0 {
				continue
			}
			curCJK = false
			cur = append(cur, unicode.ToLower(r))
			continue
		}
		flush()
	}
	flush()

	// Also split hyphenated words (e.g. "three-way" -> "three-way", "three", "way").
	expanded := make([]string, 0, len(rawTokens))
	for _, tok := range rawTokens {
		tok = strings.Trim(tok, "-_")
		if tok == "" {
			continue
		}
		expanded = append(expanded, tok)
		if strings.ContainsRune(tok, '-') {
			for _, sub := range strings.Split(tok, "-") {
				sub = strings.Trim(sub, "-_")
				if utf8.RuneCountInString(sub) >= 2 {
					expanded = append(expanded, sub)
				}
			}
		}
	}

	seen := make(map[string]struct{}, len(expanded))
	dedup := make([]string, 0, len(expanded))
	nonStop := make([]string, 0, len(expanded))
	for _, tok := range expanded {
		if _, ok := seen[tok]; ok {
			continue
		}
		seen[tok] = struct{}{}
		dedup = append(dedup, tok)
		if _, isStop := englishStopwords[tok]; !isStop {
			nonStop = append(nonStop, tok)
		}
	}
	if len(nonStop) > 0 {
		return nonStop
	}
	return dedup
}

func fnv1aHashRunes(domain byte, runes []rune) uint32 {
	h := uint32(2166136261)
	h = (h ^ uint32(domain)) * 16777619
	for _, r := range runes {
		v := uint32(r)
		h = (h ^ (v & 0xff)) * 16777619
		if v > 0xff {
			h = (h ^ ((v >> 8) & 0xff)) * 16777619
			h = (h ^ ((v >> 16) & 0xff)) * 16777619
		}
	}
	return h
}

// AccumulateHybridFeatures extracts word-token, CJK 2-gram, and character-3-gram feature counts
// scaled by weight into dst (allocating dst if nil).
func AccumulateHybridFeatures(dst map[uint32]float32, text string, weight float32) map[uint32]float32 {
	if dst == nil {
		dst = make(map[uint32]float32, 64)
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || weight <= 0 {
		return dst
	}

	// Normalize whitespace & lowercase runes once.
	normRunes := make([]rune, 0, min(len(trimmed), 4096))
	prevSpace := true
	var wordBuf []rune
	wordCJK := false

	flushWord := func() {
		if len(wordBuf) == 0 {
			return
		}
		if wordCJK {
			for i := range wordBuf {
				// Mild unigram weight for individual CJK characters.
				h1 := fnv1aHashRunes(0x03, wordBuf[i:i+1])
				dst[h1] += weight * 0.35
				if i+2 <= len(wordBuf) {
					h2 := fnv1aHashRunes(0x01, wordBuf[i:i+2])
					dst[h2] += weight * 1.25
				}
			}
		} else {
			wStr := string(wordBuf)
			wFactor := float32(1.15)
			if _, isStop := englishStopwords[wStr]; isStop {
				wFactor = 0.2
			}
			hw := fnv1aHashRunes(0x01, wordBuf)
			dst[hw] += weight * wFactor
		}
		wordBuf = wordBuf[:0]
	}

	const maxIndexedRunes = 16384
	for _, r := range trimmed {
		if len(normRunes) >= maxIndexedRunes {
			break
		}
		lr := unicode.ToLower(r)
		if unicode.IsSpace(lr) {
			flushWord()
			if !prevSpace {
				normRunes = append(normRunes, ' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		normRunes = append(normRunes, lr)

		if IsCJKRune(lr) {
			if len(wordBuf) > 0 && !wordCJK {
				flushWord()
			}
			wordCJK = true
			wordBuf = append(wordBuf, lr)
		} else if unicode.IsLetter(lr) || unicode.IsDigit(lr) {
			if len(wordBuf) > 0 && wordCJK {
				flushWord()
			}
			wordCJK = false
			wordBuf = append(wordBuf, lr)
		} else {
			flushWord()
		}
	}
	flushWord()

	// Character 3-grams over normalized rune stream (captures morphology, prefixes, and CJK triples).
	if len(normRunes) >= 3 {
		for i := 0; i+3 <= len(normRunes); i++ {
			h3 := fnv1aHashRunes(0x02, normRunes[i:i+3])
			dst[h3] += weight * 0.75
		}
	} else if len(normRunes) > 0 {
		hs := fnv1aHashRunes(0x02, normRunes)
		dst[hs] += weight
	}
	return dst
}

// BuildHybridFeatureVector projects weighted feature frequencies into a 256-dimensional signed
// feature-hashed TF-IDF vector and L2-normalizes it to unit length.
func BuildHybridFeatureVector(features map[uint32]float32, idf map[uint32]float32) HybridFeatureVector {
	var vec HybridFeatureVector
	if len(features) == 0 {
		return vec
	}
	for h, tf := range features {
		if tf <= 0 {
			continue
		}
		subTF := float32(1.0 + math.Log(float64(tf)))
		w := subTF
		if idf != nil {
			if idfVal, ok := idf[h]; ok {
				w *= idfVal
			}
		}
		bucket := h & (HybridVectorDim - 1)
		if ((h >> 8) & 1) == 0 {
			vec[bucket] += w
		} else {
			vec[bucket] -= w
		}
	}

	var sumSq float64
	for i := range vec {
		v := float64(vec[i])
		sumSq += v * v
	}
	if sumSq > 0 {
		invNorm := float32(1.0 / math.Sqrt(sumSq))
		for i := range vec {
			vec[i] *= invNorm
		}
	}
	return vec
}

// BuildHybridTextVector builds an L2-normalized 256-dim feature vector directly from text.
func BuildHybridTextVector(text string, idf map[uint32]float32) HybridFeatureVector {
	feats := AccumulateHybridFeatures(nil, text, 1.0)
	return BuildHybridFeatureVector(feats, idf)
}

// CosineSimilarity256 returns the clamped [0, 1] cosine similarity between two L2-normalized vectors.
func CosineSimilarity256(a, b HybridFeatureVector) float64 {
	var dot float64
	for i := 0; i < HybridVectorDim; i++ {
		dot += float64(a[i]) * float64(b[i])
	}
	if dot <= 0 || math.IsNaN(dot) {
		return 0
	}
	if dot > 1 {
		return 1
	}
	return dot
}

// HybridRecallNotes recalls candidate notes from SQLite by combining:
//  1. FTS5 exact/AND phrase match (when all >=3-rune tokens can use notes_fts)
//  2. FTS5 OR-term trigram match with BM25 title/body ranking (-bm25(notes_fts, 0.0, 5.0, 1.0))
//  3. SQL instr(lower(...)) OR-term fallback for 1-2 rune tokens (e.g. 2-char CJK words or "go") and cased Unicode
//  4. Raw tag value substring matches in note_property_values
func (s *SQLStore) HybridRecallNotes(
	ctx context.Context,
	query string,
	tokens []string,
	includeDeleted bool,
	limit int,
) ([]HybridSearchCandidate, error) {
	if len(tokens) == 0 {
		tokens = TokenizeHybridQuery(query)
	}
	trimmedQuery := strings.ToLower(strings.TrimSpace(query))
	if trimmedQuery == "" && len(tokens) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 400
	}

	var (
		ftsTokens   []string
		substrTerms []string
	)
	seenTok := make(map[string]struct{}, len(tokens)+1)
	addToken := func(raw string) {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || strings.ContainsRune(t, 0) {
			return
		}
		if _, dup := seenTok[t]; dup {
			return
		}
		seenTok[t] = struct{}{}
		if utf8.RuneCountInString(t) >= 3 && !hasCasedNonASCII(t) {
			ftsTokens = append(ftsTokens, t)
		} else {
			substrTerms = append(substrTerms, t)
		}
	}
	for _, tok := range tokens {
		addToken(tok)
	}
	if trimmedQuery != "" && utf8.RuneCountInString(trimmedQuery) >= 3 && !hasCasedNonASCII(trimmedQuery) && !strings.ContainsRune(trimmedQuery, 0) {
		if _, dup := seenTok[trimmedQuery]; !dup {
			ftsTokens = append(ftsTokens, trimmedQuery)
		}
	}

	q := s.readDB(ctx)
	byID := make(map[string]*HybridSearchCandidate, 64)
	var order []string

	mergeCandidate := func(id, title, plainText string, updatedAt int64, score float64) {
		if existing, ok := byID[id]; ok {
			if score > existing.FTSScore {
				existing.FTSScore = score
			}
			return
		}
		cand := &HybridSearchCandidate{
			ID:        id,
			Title:     title,
			PlainText: plainText,
			UpdatedAt: updatedAt,
			FTSScore:  score,
		}
		byID[id] = cand
		order = append(order, id)
	}

	// 1. FTS5 OR-term recall with BM25 ranking (covers both multi-term AND hits and partial OR hits).
	if len(ftsTokens) > 0 {
		phrases := make([]string, len(ftsTokens))
		for i, t := range ftsTokens {
			phrases[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
		}
		var sb strings.Builder
		sb.WriteString(`
			SELECT n.id, n.title, n.plain_text, n.updated_at, (-bm25(notes_fts, 5.0, 1.0)) AS rank_score
			FROM notes_fts
			INNER JOIN notes n ON n.fts_rowid = notes_fts.rowid
			WHERE notes_fts MATCH ?
		`)
		if !includeDeleted {
			sb.WriteString(` AND n.deleted_at IS NULL`)
		}
		sb.WriteString(` ORDER BY rank_score DESC LIMIT ?`)

		rows, err := q.QueryContext(ctx, sb.String(), strings.Join(phrases, " OR "), limit)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id, title, pt string
				upd           int64
				bm25Score     float64
			)
			if err := rows.Scan(&id, &title, &pt, &upd, &bm25Score); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if bm25Score < 0 || math.IsNaN(bm25Score) {
				bm25Score = 0
			}
			mergeCandidate(id, title, pt, upd, bm25Score+0.5)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	// 2. Short (1-2 rune, including 2-char CJK concepts like "画布", "导出", "矢量") and cased Unicode OR-term recall.
	if len(substrTerms) > 0 {
		var asciiShort []string
		var goFoldTerms []string
		for _, t := range substrTerms {
			if !hasCasedNonASCII(t) {
				asciiShort = append(asciiShort, t)
			} else {
				goFoldTerms = append(goFoldTerms, t)
			}
		}

		if len(asciiShort) > 0 {
			var sb strings.Builder
			args := make([]any, 0, len(asciiShort)*2+1)
			sb.WriteString(`SELECT n.id, n.title, n.plain_text, n.updated_at FROM notes n WHERE (`)
			for i, t := range asciiShort {
				if i > 0 {
					sb.WriteString(` OR `)
				}
				sb.WriteString(`instr(lower(n.title), ?) > 0 OR instr(lower(n.plain_text), ?) > 0`)
				args = append(args, t, t)
			}
			sb.WriteByte(')')
			if !includeDeleted {
				sb.WriteString(` AND n.deleted_at IS NULL`)
			}
			sb.WriteString(` ORDER BY n.updated_at DESC LIMIT ?`)
			args = append(args, limit)

			rows, err := q.QueryContext(ctx, sb.String(), args...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var (
					id, title, pt string
					upd           int64
				)
				if err := rows.Scan(&id, &title, &pt, &upd); err != nil {
					_ = rows.Close()
					return nil, err
				}
				tl := strings.ToLower(title)
				pl := strings.ToLower(pt)
				hitScore := 0.0
				for _, t := range asciiShort {
					if strings.Contains(tl, t) {
						hitScore += 3.0
					} else if strings.Contains(pl, t) {
						hitScore += 1.0
					}
				}
				mergeCandidate(id, title, pt, upd, hitScore)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()
		}

		if len(goFoldTerms) > 0 {
			var sb strings.Builder
			sb.WriteString(`SELECT n.id, n.title, n.plain_text, n.updated_at FROM notes n`)
			if !includeDeleted {
				sb.WriteString(` WHERE n.deleted_at IS NULL`)
			}
			sb.WriteString(` ORDER BY n.updated_at DESC`)
			rows, err := q.QueryContext(ctx, sb.String())
			if err != nil {
				return nil, err
			}
			matchedGo := 0
			for rows.Next() {
				var (
					id, title, pt string
					upd           int64
				)
				if err := rows.Scan(&id, &title, &pt, &upd); err != nil {
					_ = rows.Close()
					return nil, err
				}
				tl := strings.ToLower(title)
				pl := strings.ToLower(pt)
				hitScore := 0.0
				for _, gt := range goFoldTerms {
					if strings.Contains(tl, gt) {
						hitScore += 3.0
					} else if strings.Contains(pl, gt) {
						hitScore += 1.0
					}
				}
				if hitScore > 0 {
					mergeCandidate(id, title, pt, upd, hitScore)
					matchedGo++
					if matchedGo >= limit {
						break
					}
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()
		}
	}

	// 3. Raw tag value recall in note_property_values (in case tag value_json holds literal matching tokens).
	allRecallTerms := make([]string, 0, len(ftsTokens)+len(substrTerms))
	allRecallTerms = append(allRecallTerms, ftsTokens...)
	allRecallTerms = append(allRecallTerms, substrTerms...)
	if len(allRecallTerms) > 0 {
		var sb strings.Builder
		args := make([]any, 0, len(allRecallTerms)+2)
		sb.WriteString(`
			SELECT n.id, n.title, n.plain_text, n.updated_at
			FROM note_property_values pv
			INNER JOIN notes n ON n.id = pv.note_id
			WHERE pv.property_id = ?
			  AND pv.deleted_at IS NULL
		`)
		args = append(args, model.SysPropTagsID)
		if !includeDeleted {
			sb.WriteString(` AND n.deleted_at IS NULL`)
		}
		sb.WriteString(` AND (`)
		for i, t := range allRecallTerms {
			if i > 0 {
				sb.WriteString(` OR `)
			}
			sb.WriteString(`instr(lower(pv.value_json), ?) > 0`)
			args = append(args, t)
		}
		sb.WriteString(`) LIMIT ?`)
		args = append(args, limit)

		rows, err := q.QueryContext(ctx, sb.String(), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var (
				id, title, pt string
				upd           int64
			)
			if err := rows.Scan(&id, &title, &pt, &upd); err != nil {
				_ = rows.Close()
				return nil, err
			}
			mergeCandidate(id, title, pt, upd, 2.5)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}

	out := make([]HybridSearchCandidate, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out, nil
}
