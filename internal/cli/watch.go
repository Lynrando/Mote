package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/config"
	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/events"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/store/db"
	"github.com/Lynrando/Mote/internal/store/db/sqlite"
)

const offlineWatchPollInterval = 400 * time.Millisecond

func (r *Runner) runWatch(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		eventsCSV string
		noteRef   string
		maxEvents int
		timeout   time.Duration
	)
	fs.StringVar(&eventsCSV, "events", "", "Comma-separated event categories to watch (comment,note,collection,board,sync)")
	fs.StringVar(&noteRef, "note", "", "Filter events to a specific note reference (UUID, short prefix, or title)")
	fs.IntVar(&maxEvents, "max-events", 0, "Stop cleanly after emitting N matching events (0 = unlimited)")
	fs.DurationVar(&timeout, "timeout", 0, "Stop cleanly after duration expires (e.g. 5s, 500ms; 0 = unlimited)")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if maxEvents < 0 {
		return fmt.Errorf("--max-events must be >= 0")
	}
	if timeout < 0 {
		return fmt.Errorf("--timeout must be >= 0")
	}

	watchCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		watchCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	switch resolveTransportMode(opts) {
	case transportStrictHTTP:
		return r.watchSSE(watchCtx, opts.Server, opts.Token, eventsCSV, noteRef, maxEvents)
	case transportDirectLocal:
		return r.watchDirectSQLite(watchCtx, opts.DataDir, eventsCSV, noteRef, maxEvents)
	default:
		if liveURL, ok := r.probeLocalServer(watchCtx, opts.DataDir, !opts.DataFlagExplicit); ok {
			return r.watchSSE(watchCtx, liveURL, opts.Token, eventsCSV, noteRef, maxEvents)
		}
		return r.watchDirectSQLite(watchCtx, opts.DataDir, eventsCSV, noteRef, maxEvents)
	}
}

func (r *Runner) emitWatchEventLine(ev model.ChangeEvent) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err == nil {
		raw = compact.Bytes()
	}
	raw = append(raw, '\n')
	if _, err := r.Out.Write(raw); err != nil {
		return err
	}
	flushWriter(r.Out)
	return nil
}

func flushWriter(w io.Writer) {
	switch f := w.(type) {
	case interface{ Flush() error }:
		_ = f.Flush()
	case http.Flusher:
		f.Flush()
	}
}

func (r *Runner) watchSSE(
	ctx context.Context,
	serverURL, token, eventsCSV, noteRef string,
	maxEvents int,
) error {
	baseURL := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if baseURL == "" {
		baseURL = defaultLocalServerURL
	}

	resolvedNoteID := ""
	trimmedNote := strings.TrimSpace(noteRef)
	if trimmedNote != "" {
		probeClient := NewClient(baseURL, token, r.HTTPClient)
		if n, err := probeClient.GetNote(ctx, trimmedNote); err == nil && n != nil {
			resolvedNoteID = n.ID
		}
	}
	filter := events.ParseFilter(eventsCSV, resolvedNoteID, trimmedNote)

	q := url.Values{}
	if strings.TrimSpace(eventsCSV) != "" {
		q.Set("events", strings.TrimSpace(eventsCSV))
	}
	if resolvedNoteID != "" {
		q.Set("note_id", resolvedNoteID)
	} else if trimmedNote != "" {
		q.Set("note_id", trimmedNote)
	}
	endpoint := baseURL + "/api/v1/events"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}

	streamClient := &http.Client{Timeout: 0}
	if r.HTTPClient != nil && r.HTTPClient.Transport != nil {
		streamClient.Transport = r.HTTPClient.Transport
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}

	resp, err := streamClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("connect SSE stream %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("SSE stream %s returned HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	var (
		curEvent string
		dataBuf  strings.Builder
		emitted  int
	)

	processFrame := func() (done bool, err error) {
		rawData := strings.TrimSpace(dataBuf.String())
		evName := curEvent
		curEvent = ""
		dataBuf.Reset()
		if rawData == "" || (evName != "" && evName != "change") {
			return false, nil
		}
		var ev model.ChangeEvent
		if err := json.Unmarshal([]byte(rawData), &ev); err != nil {
			return false, nil
		}
		if !filter.Matches(ev) {
			return false, nil
		}
		if err := r.emitWatchEventLine(ev); err != nil {
			return false, err
		}
		emitted++
		if maxEvents > 0 && emitted >= maxEvents {
			return true, nil
		}
		return false, nil
	}

	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			switch {
			case trimmed == "":
				done, pErr := processFrame()
				if pErr != nil {
					return pErr
				}
				if done {
					return nil
				}
			case strings.HasPrefix(trimmed, ":"):
				// SSE comment / keepalive
			case strings.HasPrefix(trimmed, "event:"):
				curEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
			case strings.HasPrefix(trimmed, "data:"):
				if dataBuf.Len() > 0 {
					dataBuf.WriteByte('\n')
				}
				dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(trimmed, "data:")))
			}
		}
		if readErr != nil {
			if dataBuf.Len() > 0 {
				if done, pErr := processFrame(); pErr != nil {
					return pErr
				} else if done {
					return nil
				}
			}
			if ctx.Err() != nil || errors.Is(readErr, io.EOF) || errors.Is(readErr, context.Canceled) || errors.Is(readErr, context.DeadlineExceeded) {
				return nil
			}
			return readErr
		}
	}
}

type entityPollStamp struct {
	updatedAt int64
	deleted   bool
	noteID    string // used by comment threads
}

type sqliteWatchSnapshot struct {
	notes       map[string]entityPollStamp
	comments    map[string]entityPollStamp
	collections map[string]entityPollStamp
	boards      map[string]entityPollStamp
}

func captureSQLiteWatchSnapshot(ctx context.Context, st *db.SQLStore) (*sqliteWatchSnapshot, error) {
	notes, err := st.ListNotesMetadata(ctx)
	if err != nil {
		return nil, err
	}
	threads, err := st.ListCommentThreads(ctx, true)
	if err != nil {
		return nil, err
	}
	msgs, err := st.ListCommentMessages(ctx, true)
	if err != nil {
		return nil, err
	}
	dbs, err := st.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	boards, err := st.ListWhiteboardSummaries(ctx, true, true)
	if err != nil {
		return nil, err
	}

	snap := &sqliteWatchSnapshot{
		notes:       make(map[string]entityPollStamp, len(notes)),
		comments:    make(map[string]entityPollStamp, len(threads)),
		collections: make(map[string]entityPollStamp, len(dbs)),
		boards:      make(map[string]entityPollStamp, len(boards)),
	}

	for _, n := range notes {
		upd := n.UpdatedAt
		if n.DeletedAt != nil && *n.DeletedAt > upd {
			upd = *n.DeletedAt
		}
		snap.notes[n.ID] = entityPollStamp{
			updatedAt: upd,
			deleted:   n.DeletedAt != nil,
		}
	}

	maxMsgByThread := make(map[string]int64, len(threads))
	for _, m := range msgs {
		ts := m.UpdatedAt
		if m.DeletedAt != nil && *m.DeletedAt > ts {
			ts = *m.DeletedAt
		}
		if ts > maxMsgByThread[m.ThreadID] {
			maxMsgByThread[m.ThreadID] = ts
		}
	}
	for _, th := range threads {
		upd := max(th.UpdatedAt, maxMsgByThread[th.ID])
		if th.ResolvedAt != nil && *th.ResolvedAt > upd {
			upd = *th.ResolvedAt
		}
		if th.DeletedAt != nil && *th.DeletedAt > upd {
			upd = *th.DeletedAt
		}
		snap.comments[th.ID] = entityPollStamp{
			updatedAt: upd,
			deleted:   th.DeletedAt != nil,
			noteID:    th.NoteID,
		}
	}

	for _, d := range dbs {
		upd := d.UpdatedAt
		if d.DeletedAt != nil && *d.DeletedAt > upd {
			upd = *d.DeletedAt
		}
		snap.collections[d.ID] = entityPollStamp{
			updatedAt: upd,
			deleted:   d.DeletedAt != nil,
		}
	}

	for _, wb := range boards {
		upd := wb.UpdatedAt
		if wb.DeletedAt != nil && *wb.DeletedAt > upd {
			upd = *wb.DeletedAt
		}
		snap.boards[wb.ID] = entityPollStamp{
			updatedAt: upd,
			deleted:   wb.DeletedAt != nil,
		}
	}

	return snap, nil
}

func diffPollStamps(entity string, prev, curr map[string]entityPollStamp, useNoteID bool) []model.ChangeEvent {
	type timedEv struct {
		ts int64
		ev model.ChangeEvent
	}
	var out []timedEv

	for id, cur := range curr {
		old, existed := prev[id]
		if !existed {
			action := "upsert"
			if cur.deleted {
				action = "delete"
			}
			evID := id
			if useNoteID && cur.noteID != "" {
				evID = cur.noteID
			}
			out = append(out, timedEv{
				ts: cur.updatedAt,
				ev: model.ChangeEvent{Entity: entity, ID: evID, Action: action},
			})
			continue
		}
		if cur.updatedAt != old.updatedAt || cur.deleted != old.deleted {
			action := "upsert"
			if cur.deleted && !old.deleted {
				action = "delete"
			}
			evID := id
			if useNoteID && cur.noteID != "" {
				evID = cur.noteID
			}
			out = append(out, timedEv{
				ts: cur.updatedAt,
				ev: model.ChangeEvent{Entity: entity, ID: evID, Action: action},
			})
		}
	}

	for id, old := range prev {
		if _, still := curr[id]; !still {
			evID := id
			if useNoteID && old.noteID != "" {
				evID = old.noteID
			}
			out = append(out, timedEv{
				ts: old.updatedAt + 1,
				ev: model.ChangeEvent{Entity: entity, ID: evID, Action: "delete"},
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ts != out[j].ts {
			return out[i].ts < out[j].ts
		}
		return out[i].ev.ID < out[j].ev.ID
	})

	evs := make([]model.ChangeEvent, len(out))
	for i, item := range out {
		evs[i] = item.ev
	}
	return evs
}

func (r *Runner) watchDirectSQLite(
	ctx context.Context,
	dataDir, eventsCSV, noteRef string,
	maxEvents int,
) error {
	cfg := config.Defaults()
	if strings.TrimSpace(dataDir) != "" {
		cfg.DataDir = dataDir
	}
	if err := cfg.Finalize(); err != nil {
		return err
	}

	store, err := sqlite.Open(ctx, cfg.DBPath())
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("open local mote db (%s): %w", cfg.DBPath(), err)
	}
	defer store.Close()

	resolvedNoteID := ""
	trimmedNote := strings.TrimSpace(noteRef)
	if trimmedNote != "" {
		ops := noteops.NewService(store, nil)
		if n, gErr := ops.GetNote(ctx, trimmedNote); gErr == nil && n != nil {
			resolvedNoteID = n.ID
		}
	}
	filter := events.ParseFilter(eventsCSV, resolvedNoteID, trimmedNote)

	prevSnap, err := captureSQLiteWatchSnapshot(ctx, store)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}

	ticker := time.NewTicker(offlineWatchPollInterval)
	defer ticker.Stop()

	var (
		seq     uint64
		emitted int
	)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			currSnap, sErr := captureSQLiteWatchSnapshot(ctx, store)
			if sErr != nil {
				if ctx.Err() != nil {
					return nil
				}
				continue
			}

			// Re-resolve note reference lazily if the target note was created after watch started.
			if trimmedNote != "" && resolvedNoteID == "" {
				ops := noteops.NewService(store, nil)
				if n, gErr := ops.GetNote(ctx, trimmedNote); gErr == nil && n != nil {
					resolvedNoteID = n.ID
					filter = events.ParseFilter(eventsCSV, resolvedNoteID, trimmedNote)
				}
			}

			var batch []model.ChangeEvent
			batch = append(batch, diffPollStamps("note", prevSnap.notes, currSnap.notes, false)...)
			batch = append(batch, diffPollStamps("comment", prevSnap.comments, currSnap.comments, true)...)
			batch = append(batch, diffPollStamps("database", prevSnap.collections, currSnap.collections, false)...)
			batch = append(batch, diffPollStamps("whiteboard", prevSnap.boards, currSnap.boards, false)...)
			prevSnap = currSnap

			for _, ev := range batch {
				if !filter.Matches(ev) {
					continue
				}
				seq++
				ev.Seq = seq
				if err := r.emitWatchEventLine(ev); err != nil {
					return err
				}
				emitted++
				if maxEvents > 0 && emitted >= maxEvents {
					return nil
				}
			}
		}
	}
}
