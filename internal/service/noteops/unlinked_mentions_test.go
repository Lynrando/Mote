package noteops_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

func TestUnlinkedMentionsDetectionAndLinking(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer st.Close()

	broker := events.NewBroker()
	evCh, unsub := broker.Subscribe()
	defer unsub()

	svc := noteops.NewService(st, broker)

	// 1. Short 1-rune title (< 2 runes) returns empty slice.
	oneChar, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "X",
		Content: "Single character title",
	})
	if err != nil {
		t.Fatalf("CreateNote X: %v", err)
	}

	// 2. Target notes: "Go" (2-char ASCII testing word boundaries vs "Good") and "知识图谱" (CJK natural boundary).
	goTarget, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Go",
		Content: "Go systems programming language.",
	})
	if err != nil {
		t.Fatalf("CreateNote Go: %v", err)
	}
	cjkTarget, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "知识图谱",
		Content: "双向链接与图谱可视化。",
	})
	if err != nil {
		t.Fatalf("CreateNote CJK: %v", err)
	}

	// False-positive note: has "Good" and "Golang", NOT standalone "Go".
	_, err = svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "False Positive Check",
		Content: "Good morning! Golang is fast and ergonomic.",
	})
	if err != nil {
		t.Fatalf("CreateNote False Positive: %v", err)
	}

	// Already-linked note: already contains [[Go]] so must NOT appear in unlinked mentions.
	_, err = svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Already Linked Note",
		Content: "We already link to [[Go]] here and mention Go again.",
	})
	if err != nil {
		t.Fatalf("CreateNote Already Linked: %v", err)
	}

	// Hidden mentioning note: must respect HiddenFilter (exclude / only / all).
	hiddenSrc, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title:   "Hidden Go Mention",
		Content: "Secret internal service written in Go.",
		Hidden:  model.FlexBool(true),
	})
	if err != nil {
		t.Fatalf("CreateNote Hidden: %v", err)
	}

	// Rich source note containing:
	// - plain prose mentions ("Go" and lowercase "go")
	// - bold mention ("**Go**")
	// - inline code (`Go`) -> MUST BE SKIPPED
	// - external link ([Go](https://go.dev)) -> MUST BE SKIPPED
	// - fenced codeBlock containing Go -> MUST BE SKIPPED
	// - CJK mention without spaces ("构建本地知识图谱引擎")
	richSrc, err := svc.CreateNote(ctx, noteops.CreateNoteInput{
		Title: "Backend Architecture",
		Content: strings.Join([]string{
			"We build Mote in Go because go compiles fast, and **Go** has great tooling. Good things happen.",
			"Skip inline `Go` and skip [Go](https://go.dev) hyperlink.",
			"```go\n// Go inside codeBlock must not be linked\nfmt.Println(\"Go\")\n```",
			"同时利用知识图谱连接所有笔记。",
		}, "\n\n"),
	})
	if err != nil {
		t.Fatalf("CreateNote Rich Source: %v", err)
	}

	// Drain creation SSE events.
drainLoop:
	for {
		select {
		case <-evCh:
		default:
			break drainLoop
		}
	}

	// Verify 1-char title returns empty slice.
	shortMentions, err := svc.GetUnlinkedMentions(ctx, oneChar.ID)
	if err != nil {
		t.Fatalf("GetUnlinkedMentions(X): %v", err)
	}
	if len(shortMentions) != 0 {
		t.Fatalf("expected 0 mentions for 1-char title, got %+v", shortMentions)
	}

	// Verify Go unlinked mentions with VisibilityExcludeHidden excludes hiddenSrc, excludes "Good", excludes already-linked.
	visExcl, err := svc.GetUnlinkedMentions(ctx, goTarget.ID, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("GetUnlinkedMentions(Go, exclude): %v", err)
	}
	if len(visExcl) != 1 || visExcl[0].SourceNoteID != richSrc.ID {
		t.Fatalf("expected strictly [richSrc] for Go (exclude hidden), got %+v", visExcl)
	}
	if visExcl[0].MatchedText != "Go" || !strings.Contains(visExcl[0].Context, "We build Mote in Go") {
		t.Fatalf("unexpected MatchedText/Context: %+v", visExcl[0])
	}

	// Verify VisibilityOnlyHidden returns hiddenSrc.
	visOnly, err := svc.GetUnlinkedMentions(ctx, goTarget.ID, noteops.VisibilityOnlyHidden)
	if err != nil {
		t.Fatalf("GetUnlinkedMentions(Go, only): %v", err)
	}
	if len(visOnly) != 1 || visOnly[0].SourceNoteID != hiddenSrc.ID {
		t.Fatalf("expected strictly [hiddenSrc] for Go (only hidden), got %+v", visOnly)
	}

	// Verify CJK natural boundary detection without spaces.
	cjkMentions, err := svc.GetUnlinkedMentions(ctx, cjkTarget.ID, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("GetUnlinkedMentions(CJK): %v", err)
	}
	if len(cjkMentions) != 1 || cjkMentions[0].SourceNoteID != richSrc.ID || cjkMentions[0].Count != 1 {
		t.Fatalf("expected 1 CJK unlinked mention in richSrc, got %+v", cjkMentions)
	}

	// Link unlinked mentions of "Go" inside richSrc:
	// Only the 3 prose occurrences ("Go", "go", "**Go**") should be linked;
	// "Good", inline `Go`, [Go](https://go.dev), and codeBlock "Go" MUST remain untouched!
	updatedNote, linkedCount, err := svc.LinkUnlinkedMention(ctx, richSrc.ID, goTarget.ID)
	if err != nil {
		t.Fatalf("LinkUnlinkedMention: %v", err)
	}
	if linkedCount != 3 {
		t.Fatalf("expected linkedCount=3 (skipping Good, inline code, link mark, codeBlock), got %d\ncontent_json=%s",
			linkedCount, string(updatedNote.ContentJSON))
	}

	// Verify revision snapshot was recorded, note_links updated, and SSE event published!
	revs, err := svc.ListNoteRevisions(ctx, richSrc.ID)
	if err != nil || len(revs) == 0 {
		t.Fatalf("expected revision snapshot before linking, revs=%+v err=%v", revs, err)
	}
	bl, err := svc.GetBacklinks(ctx, goTarget.ID)
	if err != nil {
		t.Fatalf("GetBacklinks(Go): %v", err)
	}
	foundRichBacklink := false
	for _, b := range bl.Backlinks {
		if b.NoteID == richSrc.ID {
			foundRichBacklink = true
		}
	}
	if !foundRichBacklink {
		t.Fatalf("expected richSrc in Go's backlinks after LinkUnlinkedMention, got %+v", bl.Backlinks)
	}

	// Verify SSE event emitted for updated source note.
	sawSSE := false
	select {
	case ev := <-evCh:
		if ev.Entity == "note" && ev.ID == richSrc.ID && ev.Action == "upsert" {
			sawSSE = true
		}
	default:
	}
	if !sawSSE {
		t.Fatalf("expected note upsert SSE event for %s", richSrc.ID)
	}

	// Verify richSrc no longer shows up in GetUnlinkedMentions(Go), and calling LinkUnlinkedMention again is idempotent (0 linked).
	afterMentions, err := svc.GetUnlinkedMentions(ctx, goTarget.ID, noteops.VisibilityExcludeHidden)
	if err != nil {
		t.Fatalf("GetUnlinkedMentions after link: %v", err)
	}
	if len(afterMentions) != 0 {
		t.Fatalf("expected 0 unlinked mentions for Go after linking, got %+v", afterMentions)
	}
	_, secondCount, err := svc.LinkUnlinkedMention(ctx, richSrc.ID, goTarget.ID)
	if err != nil || secondCount != 0 {
		t.Fatalf("expected idempotent second LinkUnlinkedMention count=0, got count=%d err=%v", secondCount, err)
	}
}
