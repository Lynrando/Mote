package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
)

func (r *Runner) runOpen(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var split bool
	fs.BoolVar(&split, "split", false, "Open destination in a split pane when supported")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote open <mote://-url-or-note-ref> [--split] [--json]")
	}

	rawArg := strings.TrimSpace(fs.Arg(0))
	if rawArg == "" {
		return fmt.Errorf("usage: mote open <mote://-url-or-note-ref> [--split] [--json]")
	}

	var (
		target       model.DeepLinkTarget
		canonicalURL string
	)

	if strings.HasPrefix(strings.ToLower(rawArg), "mote://") {
		parsed, err := model.ParseDeepLink(rawArg)
		if err != nil {
			return err
		}
		if split {
			parsed.Split = true
		}
		target = parsed
		canonicalURL = model.FormatDeepLink(target)
	} else {
		client, cleanup, err := r.openClient(ctx, opts)
		if err != nil {
			return err
		}
		noteID, resolveErr := resolveNoteRefForOpen(ctx, client, rawArg)
		cleanup()
		if resolveErr != nil {
			return resolveErr
		}
		target = model.DeepLinkTarget{
			Kind:  model.DeepLinkNote,
			Ref:   noteID,
			Split: split,
		}
		canonicalURL = model.FormatDeepLink(target)
	}

	// Probe live Mote HTTP server (unless --direct is explicitly forced) and POST /api/v1/desktop/open-url.
	var liveURL string
	switch resolveTransportMode(opts) {
	case transportStrictHTTP:
		liveURL = opts.Server
	case transportAuto:
		if probed, ok := r.probeLocalServer(ctx, opts.DataDir, !opts.DataFlagExplicit); ok {
			liveURL = probed
		}
	}

	if liveURL != "" {
		ipcClient := NewClient(liveURL, opts.Token, r.HTTPClient)
		res, statusCode, err := ipcClient.OpenDesktopURL(ctx, canonicalURL)
		if err == nil && res != nil {
			if opts.JSONOut {
				return r.writeJSON(res)
			}
			fmt.Fprintf(r.Out, "Opened %s\n", res.URL)
			return nil
		}
		if statusCode == http.StatusServiceUnavailable {
			statusRes := OpenDesktopURLResult{
				OK:     false,
				Opened: false,
				Status: "desktop_unavailable",
				URL:    canonicalURL,
				Target: target,
			}
			if opts.JSONOut {
				return r.writeJSON(statusRes)
			}
			fmt.Fprintf(r.Out, "Resolved %s (headless server running; no desktop window attached)\n", canonicalURL)
			return nil
		}
		if err != nil {
			return err
		}
	}

	offlineRes := OpenDesktopURLResult{
		OK:     false,
		Opened: false,
		Status: "offline",
		URL:    canonicalURL,
		Target: target,
	}
	if opts.JSONOut {
		return r.writeJSON(offlineRes)
	}
	fmt.Fprintf(r.Out, "Resolved %s (desktop app is not currently running)\n", canonicalURL)
	return nil
}

func resolveNoteRefForOpen(ctx context.Context, client *Client, ref string) (string, error) {
	note, err := client.GetNote(ctx, ref)
	if err == nil && note != nil {
		return note.ID, nil
	}
	// Also support opening a note by exact title when ref is not a UUID/prefix.
	list, sErr := client.ListOrSearchNotes(ctx, ref, "", "", "", 20, 0)
	if sErr == nil && list != nil {
		var exactMatches []string
		for _, n := range list.Notes {
			if strings.EqualFold(strings.TrimSpace(n.Title), strings.TrimSpace(ref)) {
				exactMatches = append(exactMatches, n.ID)
			}
		}
		if len(exactMatches) == 1 {
			return exactMatches[0], nil
		}
	}
	return "", err
}
