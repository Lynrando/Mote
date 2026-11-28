package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

// SeedDemoWorkspace calls POST /api/v1/demo/seed to idempotently populate the Mote showcase dataset.
func (c *Client) SeedDemoWorkspace(ctx context.Context, in noteops.SeedDemoInput) (*noteops.SeedDemoResult, error) {
	var out noteops.SeedDemoResult
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/demo/seed", in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *Runner) runDemo(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("mote demo", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	var reset bool
	fs.BoolVar(&reset, "reset", false, "Reset demo showcase items to their initial state without deleting user data")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (usage: mote demo [--reset] [--json])", fs.Arg(0))
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.SeedDemoWorkspace(ctx, noteops.SeedDemoInput{Reset: reset})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if res.AlreadySeeded {
		fmt.Fprintf(
			r.Out,
			"Seeded Mote demo workspace (already up to date): note=%s collection=%s canvas=%s\n",
			shortID(res.PrimaryNoteID),
			shortID(res.CollectionID),
			shortID(res.WhiteboardID),
		)
		return nil
	}
	fmt.Fprintf(
		r.Out,
		"Seeded Mote demo workspace: %d notes, %d roadmap records (%d views), %d canvas elements, %d comment threads (primary note: %s)\n",
		res.NotesCreated,
		res.RecordsCreated,
		res.ViewsCreated,
		res.ElementsCreated,
		res.CommentsCreated,
		shortID(res.PrimaryNoteID),
	)
	return nil
}
