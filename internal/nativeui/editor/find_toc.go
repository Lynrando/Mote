package editor

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	lobetheme "github.com/lobehub/lobe-mygo/pkg/theme"

	"github.com/Lynrando/Mote/internal/nativeui/contracts"
	"github.com/Lynrando/Mote/internal/nativeui/theme"
)

// --- 1. In-Page Find & Replace (⌘F / ⌘⌥F) ---

// FindMatch locates a single match within a block using rune offsets.
type FindMatch struct {
	GlobalIndex int
	BlockID     string
	StartRune   int
	EndRune     int
	Matched     string
}

type findReplaceState struct {
	open          bool
	withReplace   bool
	query         string
	replaceWith   string
	caseSensitive bool
	useRegex      bool
	regexError    string
	matches       []FindMatch
	Current       int
	focusSearch   bool
}

// FindMatchesInDocument searches all text-bearing blocks in doc (recursing through
// columnList/column, toggleHeading/toggleBlock even while collapsed, callout, blockquote,
// lists, tables, codeBlock, and blockMath) and returns matches in document order.
func FindMatchesInDocument(doc *DocumentAST, query string, caseSensitive, useRegex bool) ([]FindMatch, error) {
	if doc == nil || query == "" {
		return nil, nil
	}
	var re *regexp.Regexp
	if useRegex {
		pat := query
		if !caseSensitive {
			pat = "(?i)" + pat
		}
		var err error
		re, err = regexp.Compile(pat)
		if err != nil {
			return nil, err
		}
	}
	var out []FindMatch
	for _, b := range doc.Blocks {
		collectFindMatches(b, query, caseSensitive, re, &out)
	}
	return out, nil
}

func collectFindMatches(b *BlockNode, query string, caseSensitive bool, re *regexp.Regexp, out *[]FindMatch) {
	if b == nil {
		return
	}
	switch b.Type {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock":
		text := InlinesPlainText(b.Inlines)
		findMatchesInString(b.ID, text, query, caseSensitive, re, out)
		return
	case "blockMath":
		findMatchesInString(b.ID, b.AttrString("latex"), query, caseSensitive, re, out)
		return
	}
	for _, ch := range b.Children {
		collectFindMatches(ch, query, caseSensitive, re, out)
	}
}

func findMatchesInString(blockID, text, query string, caseSensitive bool, re *regexp.Regexp, out *[]FindMatch) {
	if text == "" {
		return
	}
	if re != nil {
		locs := re.FindAllStringIndex(text, -1)
		for _, loc := range locs {
			if loc[0] == loc[1] {
				continue
			}
			sr := utf8.RuneCountInString(text[:loc[0]])
			er := sr + utf8.RuneCountInString(text[loc[0]:loc[1]])
			*out = append(*out, FindMatch{
				GlobalIndex: len(*out),
				BlockID:     blockID,
				StartRune:   sr,
				EndRune:     er,
				Matched:     text[loc[0]:loc[1]],
			})
		}
		return
	}
	haystack := text
	needle := query
	if !caseSensitive {
		haystack = strings.ToLower(text)
		needle = strings.ToLower(query)
	}
	if needle == "" {
		return
	}
	offset := 0
	for offset <= len(haystack)-len(needle) {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			break
		}
		byteStart := offset + idx
		byteEnd := byteStart + len(needle)
		// Map byte offsets safely via rune positions (strings.ToLower can occasionally change byte length on rare Unicode, so clamp).
		sr := utf8.RuneCountInString(haystack[:byteStart])
		runeLen := utf8.RuneCountInString(needle)
		textRunes := []rune(text)
		if sr < len(textRunes) {
			er := min(sr+runeLen, len(textRunes))
			*out = append(*out, FindMatch{
				GlobalIndex: len(*out),
				BlockID:     blockID,
				StartRune:   sr,
				EndRune:     er,
				Matched:     string(textRunes[sr:er]),
			})
		}
		offset = byteEnd
	}
}

func (e *BlockEditor) recomputeFindMatches() {
	if !e.find.open || e.find.query == "" {
		e.find.matches = nil
		e.find.Current = 0
		e.find.regexError = ""
		e.findVersion++
		return
	}
	matches, err := FindMatchesInDocument(e.doc, e.find.query, e.find.caseSensitive, e.find.useRegex)
	if err != nil {
		e.find.regexError = err.Error()
		e.find.matches = nil
		e.find.Current = 0
		e.findVersion++
		return
	}
	e.find.regexError = ""
	e.find.matches = matches
	if len(matches) == 0 {
		e.find.Current = 0
	} else if e.find.Current >= len(matches) {
		e.find.Current = 0
	}
	e.findVersion++
}

func (e *BlockEditor) matchesForBlock(blockID string) []FindMatch {
	if !e.find.open || len(e.find.matches) == 0 {
		return nil
	}
	var out []FindMatch
	for _, m := range e.find.matches {
		if m.BlockID == blockID {
			out = append(out, m)
		}
	}
	return out
}

// FindNavigate steps to the next (delta=+1) or previous (delta=-1) search match,
// automatically expanding any closed toggleHeading/toggleBlock ancestors and scrolling into view.
func (e *BlockEditor) FindNavigate(delta int, props contracts.BlockEditorProps) bool {
	if len(e.find.matches) == 0 {
		return false
	}
	n := len(e.find.matches)
	e.find.Current = ((e.find.Current + delta) % n + n) % n
	m := e.find.matches[e.find.Current]
	expanded := e.doc.ExpandAncestorsOf(m.BlockID)
	e.scrollTargetBlockID = m.BlockID
	e.pulseBlockID = m.BlockID
	e.pulseStart = e.now()
	if expanded {
		e.emitChange(props)
	}
	e.invalidate()
	return true
}

// ReplaceCurrentMatch replaces the active search match with e.find.replaceWith.
func (e *BlockEditor) ReplaceCurrentMatch(props contracts.BlockEditorProps, p theme.Palette) bool {
	if props.ReadOnly || len(e.find.matches) == 0 {
		return false
	}
	m := e.find.matches[clampInt(e.find.Current, 0, len(e.find.matches)-1)]
	replaced := e.mutateStructural(props, func() bool {
		e.doc.ExpandAncestorsOf(m.BlockID)
		return e.replaceRuneRangeInBlock(m.BlockID, m.StartRune, m.EndRune, e.find.replaceWith, p)
	})
	if replaced {
		e.recomputeFindMatches()
		if len(e.find.matches) > 0 {
			mNext := e.find.matches[clampInt(e.find.Current, 0, len(e.find.matches)-1)]
			e.doc.ExpandAncestorsOf(mNext.BlockID)
			e.scrollTargetBlockID = mNext.BlockID
		}
	}
	return replaced
}

// ReplaceAllMatches replaces every search match across the document in a single undo step.
func (e *BlockEditor) ReplaceAllMatches(props contracts.BlockEditorProps, p theme.Palette) int {
	if props.ReadOnly || len(e.find.matches) == 0 {
		return 0
	}
	count := len(e.find.matches)
	// Group matches per block and apply from back to front so earlier rune offsets remain valid.
	byBlock := make(map[string][]FindMatch)
	var blockOrder []string
	for _, m := range e.find.matches {
		if _, seen := byBlock[m.BlockID]; !seen {
			blockOrder = append(blockOrder, m.BlockID)
		}
		byBlock[m.BlockID] = append(byBlock[m.BlockID], m)
	}
	e.mutateStructural(props, func() bool {
		didAny := false
		for _, blkID := range blockOrder {
			e.doc.ExpandAncestorsOf(blkID)
			ms := byBlock[blkID]
			for i := len(ms) - 1; i >= 0; i-- {
				if e.replaceRuneRangeInBlock(blkID, ms[i].StartRune, ms[i].EndRune, e.find.replaceWith, p) {
					didAny = true
				}
			}
		}
		return didAny
	})
	e.recomputeFindMatches()
	return count
}

func (e *BlockEditor) replaceRuneRangeInBlock(blockID string, startRune, endRune int, replacement string, p theme.Palette) bool {
	loc, ok := e.doc.FindBlock(blockID)
	if !ok {
		return false
	}
	blk := loc.Block
	switch blk.Type {
	case "blockMath":
		runes := []rune(blk.AttrString("latex"))
		if startRune < 0 || endRune > len(runes) || startRune > endRune {
			return false
		}
		next := string(runes[:startRune]) + replacement + string(runes[endRune:])
		blk.SetAttr("latex", next)
		return true
	case "codeBlock":
		runes := []rune(blk.CodeText())
		if startRune < 0 || endRune > len(runes) || startRune > endRune {
			return false
		}
		next := string(runes[:startRune]) + replacement + string(runes[endRune:])
		blk.SetCodeText(next)
		delete(e.codeStates, blk.ID)
		return true
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
		nextInlines, changed := replaceRuneRangeInInlines(blk.Inlines, startRune, endRune, replacement)
		if !changed {
			return false
		}
		blk.Inlines = nextInlines
		e.rebuildRichStateFromAST(blk, p, -1)
		return true
	}
	return false
}

func replaceRuneRangeInInlines(inlines []InlineNode, startRune, endRune int, replacement string) ([]InlineNode, bool) {
	if startRune < 0 || startRune > endRune {
		return inlines, false
	}
	var out []InlineNode
	pos := 0
	inserted := false
	for _, in := range inlines {
		switch in.Type {
		case "text":
			rs := []rune(in.Text)
			n := len(rs)
			nodeStart := pos
			nodeEnd := pos + n
			pos = nodeEnd

			if nodeEnd <= startRune || nodeStart >= endRune {
				out = append(out, in.Clone())
				continue
			}
			beforeN := max(0, startRune-nodeStart)
			afterN := max(0, nodeEnd-endRune)
			var sb strings.Builder
			if beforeN > 0 {
				sb.WriteString(string(rs[:beforeN]))
			}
			if !inserted {
				sb.WriteString(replacement)
				inserted = true
			}
			if afterN > 0 {
				sb.WriteString(string(rs[n-afterN:]))
			}
			if sb.Len() > 0 {
				cp := in.Clone()
				cp.Text = sb.String()
				out = append(out, cp)
			}
		case "hardBreak":
			nodeStart := pos
			pos++
			if nodeStart >= startRune && nodeStart < endRune {
				if !inserted {
					if replacement != "" {
						out = append(out, InlineNode{Type: "text", Text: replacement})
					}
					inserted = true
				}
				continue
			}
			out = append(out, in.Clone())
		default:
			n := utf8.RuneCountInString(InlinesPlainText([]InlineNode{in}))
			nodeStart := pos
			pos += n
			if pos <= startRune || nodeStart >= endRune {
				out = append(out, in.Clone())
			} else if !inserted {
				if replacement != "" {
					out = append(out, InlineNode{Type: "text", Text: replacement})
				}
				inserted = true
			}
		}
	}
	return out, inserted
}

func (e *BlockEditor) renderFindReplaceOverlay(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if !e.find.open {
		return
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c).
			Absolute().
			Top(14).
			Right(18).
			Width(360).
			Background(p.BgElevated).
			Border(0.5, p.Border).
			Radius(10).
			Padding(8, 10).
			Gap(6).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.14))

		panel.Children(func() {
			// Row 1: Find input + Aa / .* + counter + Prev/Next + Close
			row1 := ui.Row(c).AlignItems(ui.Center).Gap(4)
			row1.Children(func() {
				// Expand replace toggle
				if !props.ReadOnly {
					expBtn := ui.ButtonBase(c).Size(22, 22).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if expBtn.Hovered() {
						expBtn.Background(p.BgHover)
					}
					expBtn.Children(func() {
						ic := lucide.ChevronRight()
						if e.find.withReplace {
							ic = lucide.ChevronDown()
						}
						ui.Icon(c, ic).Size(12, 12).TextColor(p.TextSecondary)
					})
					if expBtn.Clicked() {
						e.find.withReplace = !e.find.withReplace
					}
				}

				inp := ui.TextInputBase(c, &e.find.query).
					Grow(1).MinWidth(100).
					FontSize(12.5).TextColor(p.Text).
					Background(p.BgSubtle).Border(0.5, p.Border).Radius(6).Padding(4, 8).
					Placeholder("页内查找…").PlaceholderColor(p.TextTertiary)
				if e.find.focusSearch {
					inp.Focus()
					e.find.focusSearch = false
				}
				if inp.Changed() {
					e.recomputeFindMatches()
					if len(e.find.matches) > 0 {
						e.FindNavigate(0, props)
					}
				}
				if inp.Shortcut(0, ui.KeyEnter) {
					e.FindNavigate(1, props)
				}
				if inp.Shortcut(ui.Shift, ui.KeyEnter) {
					e.FindNavigate(-1, props)
				}
				if inp.Shortcut(0, ui.KeyEscape) {
					e.closeFindReplace()
				}

				// Match count badge ("3 / 12")
				countLabel := "0 / 0"
				if len(e.find.matches) > 0 {
					countLabel = fmt.Sprintf("%d / %d", e.find.Current+1, len(e.find.matches))
				}
				ui.Text(c, countLabel).Font("monospace").FontSize(11).TextColor(p.TextTertiary).SingleLine().PaddingX(3)

				// Case-sensitive (Aa) toggle
				caseBtn := ui.ButtonBase(c).Height(22).Padding(0, 5).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if e.find.caseSensitive {
					caseBtn.Background(p.PrimarySoft)
				} else if caseBtn.Hovered() {
					caseBtn.Background(p.BgHover)
				}
				caseBtn.Children(func() {
					col := p.TextSecondary
					if e.find.caseSensitive {
						col = p.Primary
					}
					ui.Text(c, "Aa").FontSize(11).FontWeight(600).TextColor(col)
				})
				if caseBtn.Clicked() {
					e.find.caseSensitive = !e.find.caseSensitive
					e.recomputeFindMatches()
				}

				// Regex (.*) toggle
				reBtn := ui.ButtonBase(c).Height(22).Padding(0, 5).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if e.find.useRegex {
					reBtn.Background(p.PrimarySoft)
				} else if reBtn.Hovered() {
					reBtn.Background(p.BgHover)
				}
				reBtn.Children(func() {
					col := p.TextSecondary
					if e.find.useRegex {
						col = p.Primary
					}
					ui.Text(c, ".*").Font("monospace").FontSize(11).FontWeight(600).TextColor(col)
				})
				if reBtn.Clicked() {
					e.find.useRegex = !e.find.useRegex
					e.recomputeFindMatches()
				}

				// Prev / Next
				prevBtn := ui.ButtonBase(c).Size(22, 22).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if prevBtn.Hovered() {
					prevBtn.Background(p.BgHover)
				}
				prevBtn.Children(func() {
					ui.Icon(c, lucide.ChevronUp()).Size(13, 13).TextColor(p.TextSecondary)
				})
				if prevBtn.Clicked() {
					e.FindNavigate(-1, props)
				}

				nextBtn := ui.ButtonBase(c).Size(22, 22).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if nextBtn.Hovered() {
					nextBtn.Background(p.BgHover)
				}
				nextBtn.Children(func() {
					ui.Icon(c, lucide.ChevronDown()).Size(13, 13).TextColor(p.TextSecondary)
				})
				if nextBtn.Clicked() {
					e.FindNavigate(1, props)
				}

				// Close
				closeBtn := ui.ButtonBase(c).Size(22, 22).Radius(4).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if closeBtn.Hovered() {
					closeBtn.Background(p.BgHover)
				}
				closeBtn.Children(func() {
					ui.Icon(c, lucide.X()).Size(13, 13).TextColor(p.TextSecondary)
				})
				if closeBtn.Clicked() {
					e.closeFindReplace()
				}
			})

			if e.find.regexError != "" {
				ui.Text(c, "正则无效: "+e.find.regexError).FontSize(11).TextColor(p.Danger).PaddingStart(26)
			}

			// Row 2: Replace controls
			if e.find.withReplace && !props.ReadOnly {
				row2 := ui.Row(c).AlignItems(ui.Center).Gap(4).PaddingStart(26)
				row2.Children(func() {
					rIn := ui.TextInputBase(c, &e.find.replaceWith).
						Grow(1).MinWidth(100).
						FontSize(12.5).TextColor(p.Text).
						Background(p.BgSubtle).Border(0.5, p.Border).Radius(6).Padding(4, 8).
						Placeholder("替换为…").PlaceholderColor(p.TextTertiary)
					if rIn.Shortcut(0, ui.KeyEscape) {
						e.closeFindReplace()
					}
					oneBtn := action.Button(c, "替换", action.ButtonProps{Variant: action.Default, Size: lobetheme.Small})
					if oneBtn.Clicked() {
						e.ReplaceCurrentMatch(props, p)
					}
					allBtn := action.Button(c, "全部", action.ButtonProps{Variant: action.Default, Size: lobetheme.Small})
					if allBtn.Clicked() {
						e.ReplaceAllMatches(props, p)
					}
				})
			}
		})
	})
}

func (e *BlockEditor) closeFindReplace() {
	e.find.open = false
	e.findVersion++
	if e.focusedBlockID != "" {
		e.requestFocusBlockID = e.focusedBlockID
	} else if len(e.doc.Blocks) > 0 {
		e.requestFocusBlockID = e.doc.Blocks[0].ID
	}
}

// --- 2. Left-Edge Minimal ≡ Outline Trigger & Floating Outline Popover ---

func (e *BlockEditor) renderFloatingToc(c *ui.Context, props contracts.BlockEditorProps, p theme.Palette) {
	if !props.ShowTOC || props.Compact {
		return
	}
	refs := ExtractHeadingRefs(e.doc)
	if len(refs) == 0 {
		return
	}

	tocRoot := ui.Row(c).Key("editor-toc-root").
		Absolute().
		Left(12).
		Top(26).
		AlignItems(ui.Start).
		Gap(6).
		ZIndex(20)
	expanded := e.tocOpen || tocRoot.Hovered() || e.tocHoverSticky

	tocRoot.Children(func() {
		// Minimal left-edge ≡ outline icon trigger (zero paper width taken).
		trig := ui.ButtonBase(c.Key("editor-toc-trigger")).
			Label("文档大纲").
			Size(28, 28).
			Radius(6).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			KeepFocus()
		if e.tocOpen || trig.Hovered() {
			trig.Background(p.BgHover)
		}
		trigCol := p.TextTertiary
		if expanded || trig.Hovered() {
			trigCol = p.Text
		}
		trig.Children(func() {
			ui.Icon(c, lucide.AlignLeft()).Size(15, 15).TextColor(trigCol)
		})
		if trig.Clicked() {
			e.tocOpen = !e.tocOpen
		}

		if !expanded {
			return
		}

		// Expanded state: Quiet.md floating outline card anchored cleanly beside ≡.
		card := ui.Column(c).Key("editor-toc-card").
			Width(228).
			MaxHeight(360).
			Background(p.BgElevated).
			Radius(theme.RadiusCard).
			Padding(8).
			Gap(3).
			KeepFocus()
		p.ApplyHairlineRing(card)
		p.ApplyFloatingShadow(card)
		card.Children(func() {
			hdr := ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(2, 8, 4, 8)
			hdr.Children(func() {
				ui.Text(c, "目录大纲").FontSize(11).FontWeight(600).TextColor(p.TextTertiary).Grow(1).SingleLine()
				if e.tocOpen {
					closeBtn := ui.ButtonBase(c.Key("editor-toc-close")).
						Label("关闭大纲").
						Size(20, 20).
						Radius(4).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						KeepFocus()
					if closeBtn.Hovered() {
						closeBtn.Background(p.BgHover)
					}
					closeBtn.Children(func() {
						ui.Icon(c, lucide.X()).Size(12, 12).TextColor(p.TextTertiary)
					})
					if closeBtn.Clicked() {
						e.tocOpen = false
					}
				}
			})

			sc := ui.Scroll(c).MaxHeight(316)
			sc.Children(func() {
				list := ui.Column(c).Gap(1)
				list.Children(func() {
					for idx, ref := range refs {
						indent := float32(max(0, ref.Item.Level-1) * 10)
						active := e.activeHeadingBlockID == ref.BlockID
						btn := ui.ButtonBase(c.Key("toc-item-" + itoa(idx) + "-" + ref.BlockID)).
							WidthPercent(100).
							Padding(5, 8).PaddingStart(8 + indent).
							Radius(6).Gap(4).
							Justify(ui.Start).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							KeepFocus()
						if active {
							btn.Background(p.BgHover)
						} else if btn.Hovered() {
							btn.Background(p.BgHover)
						}
						btn.Children(func() {
							fg := p.TextSecondary
							weight := 400
							if active {
								fg = p.Link
								weight = 500
							}
							if ref.Item.Kind == "toggleHeading" {
								ui.Text(c, "▸").FontSize(10).TextColor(p.TextTertiary)
							}
							ui.Text(c, ref.Item.Text).FontSize(12).FontWeight(weight).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							target := ref
							e.tocOpen = false
							e.scrollToHeadingRef(target, props)
						}
					}
				})
			})
		})
	})
}

func (e *BlockEditor) scrollToHeadingRef(ref HeadingRef, props contracts.BlockEditorProps) {
	expanded := e.doc.ExpandAncestorsOf(ref.BlockID)
	if loc, ok := e.doc.FindBlock(ref.BlockID); ok && (loc.Block.Type == "toggleHeading" || loc.Block.Type == "toggleBlock") && !loc.Block.IsToggleOpen() {
		loc.Block.SetToggleOpen(true)
		expanded = true
	}
	e.activeHeadingBlockID = ref.BlockID
	e.scrollTargetBlockID = ref.BlockID
	e.pulseBlockID = ref.BlockID
	e.pulseStart = e.now()
	if expanded {
		e.emitChange(props)
	}
	e.invalidate()
}
