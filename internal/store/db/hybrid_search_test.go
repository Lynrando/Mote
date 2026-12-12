package db_test

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestHybridFeatureVectorAndTokenize(t *testing.T) {
	engToks := db.TokenizeHybridQuery("What is the encrypted cloud sync architecture?")
	if len(engToks) != 4 {
		t.Fatalf("expected 4 non-stopword tokens, got %v", engToks)
	}

	cjkToks := db.TokenizeHybridQuery("画布 导出 矢量")
	if len(cjkToks) != 3 {
		t.Fatalf("expected 3 CJK tokens, got %v", cjkToks)
	}

	v1 := db.BuildHybridTextVector("encrypted cloud sync architecture", nil)
	var sumSq float64
	for _, x := range v1 {
		sumSq += float64(x) * float64(x)
	}
	if math.Abs(sumSq-1.0) > 1e-4 {
		t.Fatalf("expected L2-normalized unit vector, got norm^2=%f", sumSq)
	}

	vSimilar := db.BuildHybridTextVector("cloud sync encryption design", nil)
	vUnrelated := db.BuildHybridTextVector("sourdough bread baking recipe", nil)
	simClose := db.CosineSimilarity256(v1, vSimilar)
	simFar := db.CosineSimilarity256(v1, vUnrelated)
	if simClose <= simFar {
		t.Fatalf("expected similar vector cosine (%f) > unrelated (%f)", simClose, simFar)
	}

	vCJK1 := db.BuildHybridTextVector("无限画布支持矢量导出", nil)
	vCJK2 := db.BuildHybridTextVector("画布 矢量 导出", nil)
	if sim := db.CosineSimilarity256(vCJK1, vCJK2); sim < 0.35 {
		t.Fatalf("expected strong CJK cosine similarity, got %f", sim)
	}
}

func TestSQLStoreHybridRecallNotes(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	err = st.WithTx(ctx, func(tx db.Tx) error {
		notes := []model.Note{
			{
				ID:          "note-sync",
				Title:       "Zero-Knowledge Vault Sync",
				PlainText:   "End-to-end encrypted cloud folder synchronization using HLC clocks.",
				ContentJSON: []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`),
				CreatedAt:   1000,
				UpdatedAt:   2000,
			},
			{
				ID:          "note-cjk",
				Title:       "无限画布设计",
				PlainText:   "支持高清 SVG 矢量图导出与节点连线。",
				ContentJSON: []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`),
				CreatedAt:   1000,
				UpdatedAt:   3000,
			},
			{
				ID:          "note-other",
				Title:       "Grocery List",
				PlainText:   "Apples, bananas, coffee beans.",
				ContentJSON: []byte(`{"type":"doc","content":[{"type":"paragraph"}]}`),
				CreatedAt:   1000,
				UpdatedAt:   4000,
			},
		}
		for _, n := range notes {
			if err := tx.UpsertNote(ctx, n); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed notes: %v", err)
	}

	engHits, err := st.HybridRecallNotes(ctx, "encrypted cloud sync architecture", nil, false, 20)
	if err != nil {
		t.Fatalf("HybridRecallNotes English: %v", err)
	}
	foundSync := false
	for _, h := range engHits {
		if h.ID == "note-sync" {
			foundSync = true
		}
	}
	if !foundSync {
		t.Fatalf("expected note-sync in English OR-term recall, got %+v", engHits)
	}

	cjkHits, err := st.HybridRecallNotes(ctx, "画布 导出 矢量", nil, false, 20)
	if err != nil {
		t.Fatalf("HybridRecallNotes CJK: %v", err)
	}
	foundCJK := false
	for _, h := range cjkHits {
		if h.ID == "note-cjk" {
			foundCJK = true
		}
	}
	if !foundCJK {
		t.Fatalf("expected note-cjk in 2-char CJK OR-term recall, got %+v", cjkHits)
	}
}
