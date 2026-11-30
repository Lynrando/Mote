package noteops_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func TestMutualWikilinksSequentialAndConcurrentBackfill(t *testing.T) {
	ctx := context.Background()

	t.Run("sequential_forward_wikilink_backfilled", func(t *testing.T) {
		svc, _, _ := setupNoteOps(t)

		n1, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   "交易规则速查手册",
			Content: "详见 [[A股波段交易体系 - Analysis]]。",
		})
		if err != nil {
			t.Fatalf("CreateNote n1: %v", err)
		}

		n2, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
			Title:   "A股波段交易体系 - Analysis",
			Content: "参考 [[交易规则速查手册]]。",
		})
		if err != nil {
			t.Fatalf("CreateNote n2: %v", err)
		}

		got1, err := svc.GetNote(ctx, n1.ID)
		if err != nil {
			t.Fatalf("GetNote n1: %v", err)
		}
		got2, err := svc.GetNote(ctx, n2.ID)
		if err != nil {
			t.Fatalf("GetNote n2: %v", err)
		}

		if !strings.Contains(string(got1.ContentJSON), `"targetId":"`+n2.ID+`"`) {
			t.Fatalf("expected n1 forward wikilink backfilled with targetId=%s, got content_json=%s", n2.ID, string(got1.ContentJSON))
		}
		if !strings.Contains(string(got2.ContentJSON), `"targetId":"`+n1.ID+`"`) {
			t.Fatalf("expected n2 wikilink bound to targetId=%s, got content_json=%s", n1.ID, string(got2.ContentJSON))
		}
		if len(got1.Backlinks) != 1 || got1.Backlinks[0].NoteID != n2.ID {
			t.Fatalf("expected n1 backlink from n2, got %+v", got1.Backlinks)
		}
		if len(got2.Backlinks) != 1 || got2.Backlinks[0].NoteID != n1.ID {
			t.Fatalf("expected n2 backlink from n1, got %+v", got2.Backlinks)
		}
	})

	t.Run("concurrent_mutual_wikilinks_always_resolve_both_directions", func(t *testing.T) {
		svc, _, _ := setupNoteOps(t)

		for round := 0; round < 6; round++ {
			titleA := fmt.Sprintf("交易规则速查手册 R%d", round)
			titleB := fmt.Sprintf("A股波段交易体系 - Analysis R%d", round)

			var (
				wg       sync.WaitGroup
				nA, nB   *noteops.NoteDetail
				errA     error
				errB     error
				startCh  = make(chan struct{})
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startCh
				nA, errA = svc.CreateNote(ctx, noteops.CreateNoteInput{
					Title:   titleA,
					Content: fmt.Sprintf("主线逻辑见 [[%s]]。", titleB),
				})
			}()
			go func() {
				defer wg.Done()
				<-startCh
				nB, errB = svc.CreateNote(ctx, noteops.CreateNoteInput{
					Title:   titleB,
					Content: fmt.Sprintf("速查见 [[%s]]。", titleA),
				})
			}()
			close(startCh)
			wg.Wait()

			if errA != nil || errB != nil {
				t.Fatalf("round %d concurrent create failed: errA=%v errB=%v", round, errA, errB)
			}

			gotA, err := svc.GetNote(ctx, nA.ID)
			if err != nil {
				t.Fatalf("round %d GetNote A: %v", round, err)
			}
			gotB, err := svc.GetNote(ctx, nB.ID)
			if err != nil {
				t.Fatalf("round %d GetNote B: %v", round, err)
			}

			if !strings.Contains(string(gotA.ContentJSON), `"targetId":"`+nB.ID+`"`) {
				t.Fatalf("round %d: expected A -> B targetId=%s resolved, got content_json=%s", round, nB.ID, string(gotA.ContentJSON))
			}
			if !strings.Contains(string(gotB.ContentJSON), `"targetId":"`+nA.ID+`"`) {
				t.Fatalf("round %d: expected B -> A targetId=%s resolved, got content_json=%s", round, nA.ID, string(gotB.ContentJSON))
			}
			if len(gotA.Backlinks) != 1 || gotA.Backlinks[0].NoteID != nB.ID {
				t.Fatalf("round %d: expected A backlink from B, got %+v", round, gotA.Backlinks)
			}
			if len(gotB.Backlinks) != 1 || gotB.Backlinks[0].NoteID != nA.ID {
				t.Fatalf("round %d: expected B backlink from A, got %+v", round, gotB.Backlinks)
			}
		}
	})
}
