package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (r *Runner) runBoardRename(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board rename", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote board rename <board-ref> <new-title> [--json]")
	}
	boardRef := fs.Arg(0)
	newTitle := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
	if newTitle == "" {
		return fmt.Errorf("new whiteboard title cannot be empty")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	wb, err := client.UpdateWhiteboard(ctx, boardRef, noteops.UpdateWhiteboardInput{
		Title: &newTitle,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	fmt.Fprintf(r.Out, "Renamed whiteboard %s  %s\n", shortID(wb.ID), wb.Title)
	return nil
}

func (r *Runner) runBoardMove(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board mv", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		folder string
		toRoot bool
		inbox  bool
	)
	fs.StringVar(&folder, "folder", "", "Target folder path or ID")
	fs.BoolVar(&toRoot, "root", false, "Move whiteboard to workspace root (unfoldered)")
	fs.BoolVar(&inbox, "inbox", false, "Alias for --root")

	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote board mv <board-ref> (--folder <path|id> | --root) [--json]")
	}
	if inbox {
		toRoot = true
	}
	hasFolder := strings.TrimSpace(folder) != ""
	if (hasFolder && toRoot) || (!hasFolder && !toRoot) {
		return fmt.Errorf("specify exactly one target: --folder <path|id> or --root")
	}

	boardRef := fs.Arg(0)
	patch := noteops.UpdateWhiteboardInput{}
	if toRoot {
		patch.HasFolderID = true
		patch.FolderID = nil
	} else {
		f := strings.TrimSpace(folder)
		patch.Folder = &f
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	wb, err := client.UpdateWhiteboard(ctx, boardRef, patch)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	loc := "Root"
	if wb.FolderID != nil {
		loc = *wb.FolderID
	}
	display := wb.Title
	if display == "" {
		display = "(untitled)"
	}
	fmt.Fprintf(r.Out, "Moved whiteboard %s  %s -> %s\n", shortID(wb.ID), display, loc)
	return nil
}

func (r *Runner) runBoardPin(ctx context.Context, opts GlobalOptions, args []string, pinned bool) error {
	subName := "board pin"
	if !pinned {
		subName = "board unpin"
	}
	fs := flag.NewFlagSet(subName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		if pinned {
			return fmt.Errorf("usage: mote board pin <board-ref> [--json]")
		}
		return fmt.Errorf("usage: mote board unpin <board-ref> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	p := model.FlexBool(pinned)
	wb, err := client.UpdateWhiteboard(ctx, fs.Arg(0), noteops.UpdateWhiteboardInput{
		Pinned: &p,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	verb := "Pinned"
	if !pinned {
		verb = "Unpinned"
	}
	display := wb.Title
	if display == "" {
		display = "(untitled)"
	}
	fmt.Fprintf(r.Out, "%s whiteboard %s  %s\n", verb, shortID(wb.ID), display)
	return nil
}

func (r *Runner) runBoardHide(ctx context.Context, opts GlobalOptions, args []string, hidden bool) error {
	subName := "board hide"
	if !hidden {
		subName = "board unhide"
	}
	fs := flag.NewFlagSet(subName, flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		if hidden {
			return fmt.Errorf("usage: mote board hide <board-ref> [--json]")
		}
		return fmt.Errorf("usage: mote board unhide <board-ref> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	h := model.FlexBool(hidden)
	wb, err := client.UpdateWhiteboard(ctx, fs.Arg(0), noteops.UpdateWhiteboardInput{
		Hidden: &h,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	verb := "Hidden"
	if !hidden {
		verb = "Unhidden"
	}
	display := wb.Title
	if display == "" {
		display = "(untitled)"
	}
	fmt.Fprintf(r.Out, "%s whiteboard %s  %s\n", verb, shortID(wb.ID), display)
	return nil
}

func (r *Runner) runBoardSVG(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board svg", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var outPath string
	fs.StringVar(&outPath, "out", "", "Optional output .svg file path")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote board svg <board-ref> [--out <file.svg>] [--json]")
	}
	boardRef := fs.Arg(0)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	svg, err := client.ExportWhiteboardSVG(ctx, boardRef)
	if err != nil {
		return err
	}

	if strings.TrimSpace(outPath) != "" {
		cleanPath := filepath.Clean(outPath)
		if dir := filepath.Dir(cleanPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create directory %s: %w", dir, err)
			}
		}
		if err := os.WriteFile(cleanPath, []byte(svg), 0o644); err != nil {
			return fmt.Errorf("write svg %s: %w", cleanPath, err)
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{
				"out_path": cleanPath,
				"bytes":    len(svg),
				"svg":      svg,
			})
		}
		fmt.Fprintf(r.Out, "Exported whiteboard SVG (%d bytes) to %s\n", len(svg), cleanPath)
		return nil
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"bytes": len(svg),
			"svg":   svg,
		})
	}
	fmt.Fprintln(r.Out, svg)
	return nil
}

func (r *Runner) runBoardClear(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board clear", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote board clear <board-ref> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	wb, err := client.ClearWhiteboardElements(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	display := wb.Title
	if display == "" {
		display = "(untitled)"
	}
	fmt.Fprintf(r.Out, "Cleared whiteboard %s  %s (0 elements)\n", shortID(wb.ID), display)
	return nil
}

func (r *Runner) runBoardElement(ctx context.Context, opts GlobalOptions, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: mote board element <ls|add|update|connect|rm> [args...]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "ls", "list":
		return r.runBoardElementList(ctx, opts, rest)
	case "add", "create", "new":
		return r.runBoardElementAdd(ctx, opts, rest)
	case "update", "edit", "set":
		return r.runBoardElementUpdate(ctx, opts, rest)
	case "connect", "link":
		return r.runBoardElementConnect(ctx, opts, rest)
	case "rm", "delete", "remove":
		return r.runBoardElementDelete(ctx, opts, rest)
	default:
		return fmt.Errorf("unknown board element subcommand %q (expected ls, add, update, connect, or rm)", sub)
	}
}

func (r *Runner) runBoardElementList(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board element ls", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote board element ls <board-ref> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ListWhiteboardElements(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	if len(res.Elements) == 0 {
		fmt.Fprintln(r.Out, "(no elements)")
		return nil
	}
	for _, el := range res.Elements {
		r.printWhiteboardElementLine(el)
	}
	return nil
}

func (r *Runner) runBoardElementAdd(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board element add", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		elType      string
		text        string
		title       string
		label       string
		posX        float64
		posY        float64
		width       float64
		height      float64
		widthLong   float64
		heightLong  float64
		fill        string
		stroke      string
		colorAlias  string
		strokeWidth float64
		strokeStyle string
		styleAlias  string
		tone        string
		noteRef     string
		mode        string
		routing     string
	)
	fs.StringVar(&elType, "type", "", "Element type (rect|ellipse|diamond|frame|sticky|text|line|arrow|pen|noteCard)")
	fs.StringVar(&text, "text", "", "Element text")
	fs.StringVar(&title, "title", "", "Element title (for frame or noteCard)")
	fs.StringVar(&label, "label", "", "Connector label (for line or arrow)")
	fs.Float64Var(&posX, "x", 0, "Canvas X coordinate")
	fs.Float64Var(&posY, "y", 0, "Canvas Y coordinate")
	fs.Float64Var(&width, "w", 0, "Element width")
	fs.Float64Var(&widthLong, "width", 0, "Element width")
	fs.Float64Var(&height, "h", 0, "Element height")
	fs.Float64Var(&heightLong, "height", 0, "Element height")
	fs.StringVar(&fill, "fill", "", "Fill color token or hex")
	fs.StringVar(&stroke, "stroke", "", "Stroke color token or hex")
	fs.StringVar(&colorAlias, "color", "", "Alias for --stroke")
	fs.Float64Var(&strokeWidth, "stroke-width", 0, "Stroke width")
	fs.StringVar(&strokeStyle, "stroke-style", "", "Stroke style (solid|dashed)")
	fs.StringVar(&styleAlias, "style", "", "Alias for --stroke-style")
	fs.StringVar(&tone, "tone", "", "Sticky note tone (sun|mint|sky|rose|sand)")
	fs.StringVar(&noteRef, "note", "", "Note UUID, prefix, or title (for noteCard)")
	fs.StringVar(&mode, "mode", "", "Note card display mode (compact|expanded)")
	fs.StringVar(&routing, "routing", "", "Connector routing (straight|curved|orthogonal)")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 1 || strings.TrimSpace(elType) == "" {
		return fmt.Errorf("usage: mote board element add <board-ref> --type <rect|ellipse|diamond|frame|sticky|text|line|arrow|noteCard> [--text ...] [--x N] [--y N] [--w N] [--h N] [--fill ...] [--stroke ...] [--stroke-style solid|dashed] [--tone sun|mint|sky|rose|sand] [--note <note-ref>] [--mode compact|expanded] [--json]")
	}

	boardRef := fs.Arg(0)
	in := noteops.AddWhiteboardElementInput{
		Type:        elType,
		FillColor:   fill,
		StrokeColor: firstNonEmpty(stroke, colorAlias),
		StrokeStyle: firstNonEmpty(strokeStyle, styleAlias),
		StickyTone:  tone,
		NoteID:      noteRef,
		DisplayMode: mode,
		Routing:     routing,
	}
	if visited["text"] {
		in.Text = &text
	}
	if visited["title"] {
		in.Title = &title
	}
	if visited["label"] {
		in.Label = &label
	}
	if visited["x"] {
		in.X = &posX
	}
	if visited["y"] {
		in.Y = &posY
	}
	if visited["w"] {
		in.Width = &width
	} else if visited["width"] {
		in.Width = &widthLong
	}
	if visited["h"] {
		in.Height = &height
	} else if visited["height"] {
		in.Height = &heightLong
	}
	if visited["stroke-width"] {
		in.StrokeWidth = &strokeWidth
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.AddWhiteboardElement(ctx, boardRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Added %s %s at (%.0f, %.0f) on whiteboard %s (%d elements)\n",
		res.Element.Type, res.Element.ID, res.Element.X, res.Element.Y, shortID(res.Whiteboard.ID), res.Whiteboard.ElementCount)
	return nil
}

func (r *Runner) runBoardElementUpdate(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board element update", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		text        string
		title       string
		label       string
		posX        float64
		posY        float64
		width       float64
		height      float64
		widthLong   float64
		heightLong  float64
		fill        string
		stroke      string
		colorAlias  string
		strokeWidth float64
		strokeStyle string
		styleAlias  string
		tone        string
		mode        string
		routing     string
		zIndex      int
	)
	fs.StringVar(&text, "text", "", "Updated text")
	fs.StringVar(&title, "title", "", "Updated title")
	fs.StringVar(&label, "label", "", "Updated connector label")
	fs.Float64Var(&posX, "x", 0, "Updated X coordinate")
	fs.Float64Var(&posY, "y", 0, "Updated Y coordinate")
	fs.Float64Var(&width, "w", 0, "Updated width")
	fs.Float64Var(&widthLong, "width", 0, "Updated width")
	fs.Float64Var(&height, "h", 0, "Updated height")
	fs.Float64Var(&heightLong, "height", 0, "Updated height")
	fs.StringVar(&fill, "fill", "", "Updated fill color")
	fs.StringVar(&stroke, "stroke", "", "Updated stroke color")
	fs.StringVar(&colorAlias, "color", "", "Alias for --stroke")
	fs.Float64Var(&strokeWidth, "stroke-width", 0, "Updated stroke width")
	fs.StringVar(&strokeStyle, "stroke-style", "", "Updated stroke style (solid|dashed)")
	fs.StringVar(&styleAlias, "style", "", "Alias for --stroke-style")
	fs.StringVar(&tone, "tone", "", "Updated sticky tone (sun|mint|sky|rose|sand)")
	fs.StringVar(&mode, "mode", "", "Updated noteCard display mode (compact|expanded)")
	fs.StringVar(&routing, "routing", "", "Updated connector routing (straight|curved|orthogonal)")
	fs.IntVar(&zIndex, "z-index", 0, "Updated z-index order")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote board element update <board-ref> <elem-ref> [--text ...] [--x N] [--y N] [--w N] [--h N] [--fill ...] [--stroke ...] [--stroke-style solid|dashed] [--tone ...] [--mode compact|expanded] [--json]")
	}

	boardRef := fs.Arg(0)
	elemRef := fs.Arg(1)
	in := noteops.UpdateWhiteboardElementInput{}
	hasAny := false

	if visited["text"] {
		in.Text = &text
		hasAny = true
	}
	if visited["title"] {
		in.Title = &title
		hasAny = true
	}
	if visited["label"] {
		in.Label = &label
		hasAny = true
	}
	if visited["x"] {
		in.X = &posX
		hasAny = true
	}
	if visited["y"] {
		in.Y = &posY
		hasAny = true
	}
	if visited["w"] {
		in.Width = &width
		hasAny = true
	} else if visited["width"] {
		in.Width = &widthLong
		hasAny = true
	}
	if visited["h"] {
		in.Height = &height
		hasAny = true
	} else if visited["height"] {
		in.Height = &heightLong
		hasAny = true
	}
	if visited["fill"] {
		in.FillColor = &fill
		hasAny = true
	}
	if visited["stroke"] {
		in.StrokeColor = &stroke
		hasAny = true
	} else if visited["color"] {
		in.StrokeColor = &colorAlias
		hasAny = true
	}
	if visited["stroke-width"] {
		in.StrokeWidth = &strokeWidth
		hasAny = true
	}
	if visited["stroke-style"] {
		in.StrokeStyle = &strokeStyle
		hasAny = true
	} else if visited["style"] {
		in.StrokeStyle = &styleAlias
		hasAny = true
	}
	if visited["tone"] {
		in.StickyTone = &tone
		hasAny = true
	}
	if visited["mode"] {
		in.DisplayMode = &mode
		hasAny = true
	}
	if visited["routing"] {
		in.Routing = &routing
		hasAny = true
	}
	if visited["z-index"] {
		in.ZIndex = &zIndex
		hasAny = true
	}
	if !hasAny {
		return fmt.Errorf("specify at least one field flag to update (e.g. --text, --x, --y, --w, --h, --fill, --stroke, --tone, --mode)")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.UpdateWhiteboardElement(ctx, boardRef, elemRef, in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Updated %s %s on whiteboard %s\n", res.Element.Type, res.Element.ID, shortID(res.Whiteboard.ID))
	return nil
}

func (r *Runner) runBoardElementConnect(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board element connect", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		connType       string
		label          string
		textAlias      string
		fromAnchor     string
		toAnchor       string
		routing        string
		style          string
		strokeStyle    string
		color          string
		strokeAlias    string
		strokeWidth    float64
		startArrowhead string
		endArrowhead   string
	)
	fs.StringVar(&connType, "type", "arrow", "Connector type (arrow|line)")
	fs.StringVar(&label, "label", "", "Optional connector label")
	fs.StringVar(&textAlias, "text", "", "Alias for --label")
	fs.StringVar(&fromAnchor, "from-anchor", "", "Source anchor (top|right|bottom|left|center; auto if omitted)")
	fs.StringVar(&toAnchor, "to-anchor", "", "Target anchor (top|right|bottom|left|center; auto if omitted)")
	fs.StringVar(&routing, "routing", "", "Connector routing (straight|curved|orthogonal)")
	fs.StringVar(&style, "style", "", "Stroke style (solid|dashed)")
	fs.StringVar(&strokeStyle, "stroke-style", "", "Alias for --style")
	fs.StringVar(&color, "color", "", "Stroke color token or hex")
	fs.StringVar(&strokeAlias, "stroke", "", "Alias for --color")
	fs.Float64Var(&strokeWidth, "stroke-width", 0, "Stroke width")
	fs.StringVar(&startArrowhead, "start-arrowhead", "", "Start arrowhead (none|arrow)")
	fs.StringVar(&endArrowhead, "end-arrowhead", "", "End arrowhead (none|arrow)")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}
	if fs.NArg() < 3 {
		return fmt.Errorf("usage: mote board element connect <board-ref> <from-elem-ref> <to-elem-ref> [--label ...] [--from-anchor ...] [--to-anchor ...] [--routing straight|curved|orthogonal] [--style solid|dashed] [--color ...] [--json]")
	}

	in := noteops.ConnectWhiteboardElementsInput{
		Type:           connType,
		FromElementID:  fs.Arg(1),
		ToElementID:    fs.Arg(2),
		FromAnchor:     fromAnchor,
		ToAnchor:       toAnchor,
		Label:          firstNonEmpty(label, textAlias),
		Routing:        routing,
		StrokeStyle:    firstNonEmpty(style, strokeStyle),
		StrokeColor:    firstNonEmpty(color, strokeAlias),
		StartArrowhead: startArrowhead,
		EndArrowhead:   endArrowhead,
	}
	if visited["stroke-width"] {
		in.StrokeWidth = &strokeWidth
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.ConnectWhiteboardElements(ctx, fs.Arg(0), in)
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fromDesc := in.FromElementID
	if res.Element.StartBinding != nil {
		fromDesc = fmt.Sprintf("%s(%s)", res.Element.StartBinding.ElementID, res.Element.StartBinding.Anchor)
	}
	toDesc := in.ToElementID
	if res.Element.EndBinding != nil {
		toDesc = fmt.Sprintf("%s(%s)", res.Element.EndBinding.ElementID, res.Element.EndBinding.Anchor)
	}
	fmt.Fprintf(r.Out, "Connected %s -> %s via %s %s (%d elements)\n",
		fromDesc, toDesc, res.Element.Type, res.Element.ID, res.Whiteboard.ElementCount)
	return nil
}

func (r *Runner) runBoardElementDelete(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board element rm", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: mote board element rm <board-ref> <elem-ref> [--json]")
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	res, err := client.DeleteWhiteboardElement(ctx, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(res)
	}
	fmt.Fprintf(r.Out, "Deleted element %s from whiteboard %s (%d elements)\n",
		res.ElementID, shortID(res.Whiteboard.ID), res.Whiteboard.ElementCount)
	return nil
}

func (r *Runner) printWhiteboardElementLine(el noteops.WhiteboardElement) {
	summary := ""
	switch el.Type {
	case "noteCard":
		summary = el.Title
		if el.DisplayMode != "" {
			summary += " [" + el.DisplayMode + "]"
		}
	case "frame":
		summary = el.Title
	case "arrow", "line":
		fromStr := "?"
		if el.StartBinding != nil {
			fromStr = el.StartBinding.ElementID + ":" + el.StartBinding.Anchor
		} else if el.StartPoint != nil {
			fromStr = fmt.Sprintf("(%.0f,%.0f)", el.StartPoint.X, el.StartPoint.Y)
		}
		toStr := "?"
		if el.EndBinding != nil {
			toStr = el.EndBinding.ElementID + ":" + el.EndBinding.Anchor
		} else if el.EndPoint != nil {
			toStr = fmt.Sprintf("(%.0f,%.0f)", el.EndPoint.X, el.EndPoint.Y)
		}
		summary = fmt.Sprintf("%s -> %s", fromStr, toStr)
		if el.Label != "" {
			summary += fmt.Sprintf(" %q", el.Label)
		}
	case "sticky":
		summary = firstNonEmptyLine(el.Text)
		if el.Tone != "" {
			summary = strings.TrimSpace("[" + el.Tone + "] " + summary)
		}
	default:
		summary = firstNonEmptyLine(el.Text)
	}
	if runes := []rune(summary); len(runes) > 96 {
		summary = string(runes[:95]) + "…"
	}
	if summary != "" {
		summary = "  " + summary
	}
	fmt.Fprintf(r.Out, "%-18s  %-9s  (%.0f, %.0f) %.0fx%.0f%s\n",
		el.ID, el.Type, el.X, el.Y, el.Width, el.Height, summary)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (r *Runner) runBoardFromMermaid(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board from-mermaid", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var (
		filePath  string
		codeSrc   string
		folder    string
		intoBoard string
	)
	fs.StringVar(&filePath, "file", "", "Path to Mermaid diagram file (or '-' for stdin)")
	fs.StringVar(&codeSrc, "code", "", "Inline Mermaid diagram source")
	fs.StringVar(&folder, "folder", "", "Optional target folder path or ID")
	fs.StringVar(&intoBoard, "into", "", "Populate an existing whiteboard instead of creating a new one")

	visited, err := parseSubcommandFlags(fs, &opts, args)
	if err != nil {
		return err
	}

	if visited["file"] && visited["code"] && strings.TrimSpace(filePath) != "" && strings.TrimSpace(codeSrc) != "" {
		return fmt.Errorf("specify either --file <path|-> or --code <src>, not both")
	}

	var mermaidSrc string
	switch {
	case visited["code"]:
		mermaidSrc = codeSrc
	case visited["file"]:
		trimmedPath := strings.TrimSpace(filePath)
		if trimmedPath == "" {
			return fmt.Errorf("--file path cannot be empty")
		}
		if trimmedPath == "-" {
			if r.In == nil {
				return fmt.Errorf("stdin is not available")
			}
			raw, readErr := io.ReadAll(io.LimitReader(r.In, 4<<20))
			if readErr != nil {
				return fmt.Errorf("read mermaid from stdin: %w", readErr)
			}
			mermaidSrc = string(raw)
		} else {
			cleanPath := filepath.Clean(trimmedPath)
			raw, readErr := os.ReadFile(cleanPath)
			if readErr != nil {
				return fmt.Errorf("read mermaid file %s: %w", cleanPath, readErr)
			}
			mermaidSrc = string(raw)
		}
	case !r.StdinIsTTY && r.In != nil:
		raw, readErr := io.ReadAll(io.LimitReader(r.In, 4<<20))
		if readErr != nil {
			return fmt.Errorf("read mermaid from stdin: %w", readErr)
		}
		mermaidSrc = string(raw)
	}

	title := strings.TrimSpace(strings.Join(fs.Args(), " "))
	intoRef := strings.TrimSpace(intoBoard)
	if (intoRef == "" && title == "") || strings.TrimSpace(mermaidSrc) == "" {
		return fmt.Errorf("usage: mote board from-mermaid <title> [--file <path|->] [--code <src>] [--folder <ref>] [--into <board-ref>] [--json]")
	}

	// Validate Mermaid upfront before opening client.
	rawScene, thumb, _, err := noteops.MermaidToWhiteboardScene(mermaidSrc)
	if err != nil {
		return err
	}

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if intoRef != "" {
		existing, err := client.GetWhiteboard(ctx, intoRef)
		if err != nil {
			return err
		}
		mergedScene, mergedThumb, _, err := noteops.MergeMermaidIntoWhiteboardScene(existing.SceneJSON, mermaidSrc, false)
		if err != nil {
			return err
		}
		patch := noteops.UpdateWhiteboardInput{
			SceneJSON:    &mergedScene,
			ThumbnailSVG: &mergedThumb,
		}
		if title != "" {
			patch.Title = &title
		}
		if f := strings.TrimSpace(folder); f != "" {
			patch.Folder = &f
		}
		wb, err := client.UpdateWhiteboard(ctx, existing.ID, patch)
		if err != nil {
			return err
		}
		if opts.JSONOut {
			return r.writeJSON(wb)
		}
		display := wb.Title
		if display == "" {
			display = "(untitled)"
		}
		fmt.Fprintf(r.Out, "Imported Mermaid into whiteboard %s  %s (%d elements)\n", shortID(wb.ID), display, wb.ElementCount)
		return nil
	}

	wb, err := client.CreateWhiteboard(ctx, noteops.CreateWhiteboardInput{
		Title:        title,
		Folder:       strings.TrimSpace(folder),
		SceneJSON:    rawScene,
		ThumbnailSVG: thumb,
	})
	if err != nil {
		return err
	}
	if opts.JSONOut {
		return r.writeJSON(wb)
	}
	display := wb.Title
	if display == "" {
		display = "(untitled)"
	}
	fmt.Fprintf(r.Out, "Created whiteboard %s  %s from Mermaid (%d elements)\n", shortID(wb.ID), display, wb.ElementCount)
	return nil
}

func (r *Runner) runBoardToMermaid(ctx context.Context, opts GlobalOptions, args []string) error {
	fs := flag.NewFlagSet("board to-mermaid", flag.ContinueOnError)
	fs.SetOutput(r.ErrOut)

	var outPath string
	fs.StringVar(&outPath, "out", "", "Optional output Mermaid (.mmd) file path")
	if _, err := parseSubcommandFlags(fs, &opts, args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mote board to-mermaid <board-ref> [--out <path>] [--json]")
	}
	boardRef := fs.Arg(0)

	client, cleanup, err := r.openClient(ctx, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	wb, err := client.GetWhiteboard(ctx, boardRef)
	if err != nil {
		return err
	}
	mermaidCode, elemCount := noteops.WhiteboardSceneToMermaid(wb.SceneJSON)

	if strings.TrimSpace(outPath) != "" {
		cleanPath := filepath.Clean(outPath)
		if dir := filepath.Dir(cleanPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create directory %s: %w", dir, err)
			}
		}
		fileContent := mermaidCode
		if !strings.HasSuffix(fileContent, "\n") {
			fileContent += "\n"
		}
		if err := os.WriteFile(cleanPath, []byte(fileContent), 0o644); err != nil {
			return fmt.Errorf("write mermaid %s: %w", cleanPath, err)
		}
		if opts.JSONOut {
			return r.writeJSON(map[string]any{
				"whiteboard_id": wb.ID,
				"title":         wb.Title,
				"element_count": elemCount,
				"out_path":      cleanPath,
				"bytes":         len(mermaidCode),
				"mermaid":       mermaidCode,
			})
		}
		fmt.Fprintf(r.Out, "Exported whiteboard Mermaid (%d bytes) to %s\n", len(mermaidCode), cleanPath)
		return nil
	}

	if opts.JSONOut {
		return r.writeJSON(map[string]any{
			"whiteboard_id": wb.ID,
			"title":         wb.Title,
			"element_count": elemCount,
			"bytes":         len(mermaidCode),
			"mermaid":       mermaidCode,
		})
	}
	fmt.Fprintln(r.Out, mermaidCode)
	return nil
}
