package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runComment(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote comment <ls|show|add|reply|edit|resolve|reopen|rm> ...")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "ls", "list":
		return r.runCommentList(ctx, opts, rest)
	case "show", "get":
		return r.runCommentShow(ctx, opts, rest)
	case "add", "create":
		return r.runCommentAdd(ctx, opts, rest)
	case "reply":
		return r.runCommentReply(ctx, opts, rest)
	case "edit", "update":
		return r.runCommentEdit(ctx, opts, rest)
	case "resolve":
		return r.runCommentResolve(ctx, opts, rest, true)
	case "reopen", "unresolve":
		return r.runCommentResolve(ctx, opts, rest, false)
	case "rm", "delete":
		return r.runCommentDelete(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown comment subcommand %q (expected ls, show, add, reply, edit, resolve, reopen, or rm)", sub)
	}
}

func (r *Runner) runCommentList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var status string
	fs.StringVar(&status, "status", "open", "Filter by status: open, resolved, or all")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment ls <note-ref> [--status open|resolved|all] [--json]")
	}
	noteRef := strings.TrimSpace(pos[0])

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	threads, err := client.ListNoteComments(ctx, noteRef, status)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(map[string]any{"threads": threads})
	}
	if len(threads) == 0 {
		fmt.Fprintln(r.Out, "No comments found.")
		return nil
	}
	for _, th := range threads {
		r.printCommentThreadSummary(th)
	}
	return nil
}

func (r *Runner) runCommentShow(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment show", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment show <thread-ref> [--json]")
	}
	threadRef := strings.TrimSpace(pos[0])

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	th, err := client.GetCommentThread(ctx, threadRef)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(th)
	}
	r.printCommentThreadDetail(*th)
	return nil
}

func (r *Runner) runCommentAdd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment add", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var (
		quote   string
		blockID string
		author  string
		scope   string
	)
	fs.StringVar(&quote, "quote", "", "Exact text snippet in note to anchor inline comment")
	fs.StringVar(&blockID, "block", "", "Optional block ID to anchor comment")
	fs.StringVar(&author, "author", "", "Author display name (default: You)")
	fs.StringVar(&scope, "scope", "", "Explicit scope: page, inline, or block")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment add <note-ref> <text...> [--quote \"...\"] [--block <block-id>] [--author \"...\"] [--json]")
	}
	noteRef := strings.TrimSpace(pos[0])
	body := strings.TrimSpace(strings.Join(pos[1:], " "))
	if body == "" {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		body = strings.TrimSpace(piped)
	}
	if body == "" {
		return fmt.Errorf("comment text is required")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	created, err := client.CreateNoteComment(ctx, noteRef, noteops.CreateCommentInput{
		NoteID:  noteRef,
		Body:    body,
		Author:  author,
		Scope:   scope,
		BlockID: blockID,
		Quote:   quote,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(created)
	}
	short := created.ShortID
	if short == "" && len(created.ID) >= 8 {
		short = created.ID[:8]
	}
	fmt.Fprintf(r.Out, "Created %s comment %s on %s\n", created.Scope, short, created.NoteID[:min(8, len(created.NoteID))])
	return nil
}

func (r *Runner) runCommentReply(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment reply", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var author string
	fs.StringVar(&author, "author", "", "Author display name (default: You)")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment reply <thread-ref> <text...> [--author \"...\"] [--json]")
	}
	threadRef := strings.TrimSpace(pos[0])
	body := strings.TrimSpace(strings.Join(pos[1:], " "))
	if body == "" {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		body = strings.TrimSpace(piped)
	}
	if body == "" {
		return fmt.Errorf("reply text is required")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	updated, err := client.ReplyCommentThread(ctx, threadRef, author, body)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(updated)
	}
	short := updated.ShortID
	if short == "" {
		short = updated.ID[:min(18, len(updated.ID))]
	}
	fmt.Fprintf(r.Out, "Replied to thread %s (%d messages)\n", short, len(updated.Messages))
	return nil
}

func (r *Runner) runCommentEdit(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment edit", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment edit <msg-ref> <text...> [--json]")
	}
	msgRef := strings.TrimSpace(pos[0])
	body := strings.TrimSpace(strings.Join(pos[1:], " "))
	if body == "" {
		piped, err := r.readPipedInput()
		if err != nil {
			return err
		}
		body = strings.TrimSpace(piped)
	}
	if body == "" {
		return fmt.Errorf("updated comment text is required")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	updated, err := client.EditCommentMessage(ctx, msgRef, body)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(updated)
	}
	fmt.Fprintf(r.Out, "Updated comment in thread %s\n", updated.ID[:min(8, len(updated.ID))])
	return nil
}

func (r *Runner) runCommentResolve(ctx context.Context, opts GlobalOptions, args []string, resolved bool) error {
	cmdName := "comment resolve"
	if !resolved {
		cmdName = "comment reopen"
	}
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var actor string
	fs.StringVar(&actor, "actor", "", "Actor display name (default: You)")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote %s <thread-ref> [--json]", cmdName)
	}
	threadRef := strings.TrimSpace(pos[0])

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	updated, err := client.ResolveCommentThread(ctx, threadRef, resolved, actor)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(updated)
	}
	verb := "Resolved"
	if !resolved {
		verb = "Reopened"
	}
	fmt.Fprintf(r.Out, "%s comment thread %s\n", verb, updated.ID[:min(8, len(updated.ID))])
	return nil
}

func (r *Runner) runCommentDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("comment rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: mote comment rm <thread-or-msg-ref> [--json]")
	}
	ref := strings.TrimSpace(pos[0])

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.DeleteComment(ctx, ref)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if res.ThreadDeleted {
		fmt.Fprintf(r.Out, "Deleted comment thread %s\n", res.ThreadID[:min(8, len(res.ThreadID))])
	} else {
		fmt.Fprintf(r.Out, "Deleted comment message %s\n", res.ID[:min(8, len(res.ID))])
	}
	return nil
}

func (r *Runner) printCommentThreadSummary(th model.CommentThread) {
	statusLabel := "OPEN"
	if th.Resolved {
		statusLabel = "RESOLVED"
	}
	short := th.ShortID
	if short == "" && len(th.ID) >= 8 {
		short = th.ID[:8]
	}
	firstBody := ""
	firstAuthor := "You"
	if len(th.Messages) > 0 {
		firstAuthor = th.Messages[0].Author
		firstBody = th.Messages[0].Body
	}
	if th.QuoteText != "" {
		fmt.Fprintf(r.Out, "%s  [%s] (%s) | %q — %s: %s (%d msg)\n",
			short, statusLabel, th.Scope, th.QuoteText, firstAuthor, firstBody, len(th.Messages))
		return
	}
	fmt.Fprintf(r.Out, "%s  [%s] (%s) %s: %s (%d msg)\n",
		short, statusLabel, th.Scope, firstAuthor, firstBody, len(th.Messages))
}

func (r *Runner) printCommentThreadDetail(th model.CommentThread) {
	statusLabel := "open"
	if th.Resolved {
		statusLabel = "resolved"
	}
	fmt.Fprintf(r.Out, "Thread: %s (%s, scope=%s)\n", th.ID, statusLabel, th.Scope)
	if th.QuoteText != "" {
		fmt.Fprintf(r.Out, "Quote:  | %s\n", th.QuoteText)
	}
	if th.BlockID != "" {
		fmt.Fprintf(r.Out, "Block:  %s\n", th.BlockID)
	}
	for _, m := range th.Messages {
		shortM := m.ShortID
		if shortM == "" && len(m.ID) >= 8 {
			shortM = m.ID[:8]
		}
		ts := time.UnixMilli(m.CreatedAt).Format("2006-01-02 15:04")
		fmt.Fprintf(r.Out, "  [%s] %s (%s): %s\n", shortM, m.Author, ts, m.Body)
	}
}
