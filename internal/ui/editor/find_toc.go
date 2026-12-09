package editor

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"github.com/Lynrando/Mote/internal/design"
	"github.com/Lynrando/Mote/internal/theme"
	"github.com/Lynrando/Mote/internal/ui/contracts"
)

// --- 1. In-Page Find & Replace (⌘F / ⌘⌥F) built strictly on design.Popover + design.TextField + design.GhostButton ---

// FindMatch locates a single match within a block using rune offsets.
type FindMatch struct {
	GlobalIndex int
	BlockID     string
	StartRune   int
	EndRune     int
	Matched     string
}

type findReplaceState struct {
	open           bool
	withReplace    bool
	query          string
	replaceWith    string
	caseSensitive  bool
	useRegex       bool
	regexError     string
	matches        []FindMatch
	matchesByBlock map[string][]FindMatch
	Current        int
	focusSearch    bool
	queryHandle    ui.Handle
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
	case "codeBlock":
		text := InlinesPlainText(b.Inlines)
		findMatchesInString(b.ID, text, query, caseSensitive, re, false, out)
		return
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
		text := InlinesDisplayPlainText(b.Inlines)
		findMatchesInString(b.ID, text, query, caseSensitive, re, true, out)
		return
	case "blockMath":
		findMatchesInString(b.ID, b.AttrString("latex"), query, caseSensitive, re, false, out)
		return
	case "htmlBlock":
		plain, _ := cachedHTMLProjection(b.AttrString("html"))
		findMatchesInString(b.ID, plain, query, caseSensitive, re, false, out)
		return
	case "moteImage":
		findMatchesInString(b.ID, b.AttrString("caption"), query, caseSensitive, re, false, out)
		return
	case "moteAttachment":
		findMatchesInString(b.ID, b.AttrString("filename"), query, caseSensitive, re, false, out)
		return
	case "moteWhiteboard", "moteCollection":
		findMatchesInString(b.ID, b.AttrString("title"), query, caseSensitive, re, false, out)
		return
	}
	for _, ch := range b.Children {
		collectFindMatches(ch, query, caseSensitive, re, out)
	}
}

func findMatchesInString(blockID, text, query string, caseSensitive bool, re *regexp.Regexp, skipObjectReplacement bool, out *[]FindMatch) {
	if text == "" {
		return
	}
	if re != nil {
		locs := re.FindAllStringIndex(text, -1)
		prevByte := 0
		prevRune := 0
		for _, loc := range locs {
			if loc[0] == loc[1] {
				continue
			}
			prevRune += utf8.RuneCountInString(text[prevByte:loc[0]])
			sr := prevRune
			matched := text[loc[0]:loc[1]]
			er := sr + utf8.RuneCountInString(matched)
			prevRune = er
			prevByte = loc[1]
			if skipObjectReplacement && strings.ContainsRune(matched, richtext.ObjectReplacement) {
				continue
			}
			*out = append(*out, FindMatch{
				GlobalIndex: len(*out),
				BlockID:     blockID,
				StartRune:   sr,
				EndRune:     er,
				Matched:     matched,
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
	prevByte := 0
	prevRune := 0
	var textRunes []rune
	runeLen := utf8.RuneCountInString(needle)
	for offset <= len(haystack)-len(needle) {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			break
		}
		byteStart := offset + idx
		byteEnd := byteStart + len(needle)
		sr := prevRune + utf8.RuneCountInString(haystack[prevByte:byteStart])
		prevByte = byteEnd
		prevRune = sr + runeLen
		if caseSensitive {
			matched := text[byteStart:byteEnd]
			if !skipObjectReplacement || !strings.ContainsRune(matched, richtext.ObjectReplacement) {
				*out = append(*out, FindMatch{
					GlobalIndex: len(*out),
					BlockID:     blockID,
					StartRune:   sr,
					EndRune:     prevRune,
					Matched:     matched,
				})
			}
		} else {
			if textRunes == nil {
				textRunes = []rune(text)
			}
			if sr < len(textRunes) {
				er := min(sr+runeLen, len(textRunes))
				matched := string(textRunes[sr:er])
				if !skipObjectReplacement || !strings.ContainsRune(matched, richtext.ObjectReplacement) {
					*out = append(*out, FindMatch{
						GlobalIndex: len(*out),
						BlockID:     blockID,
						StartRune:   sr,
						EndRune:     er,
						Matched:     matched,
					})
				}
			}
		}
		offset = byteEnd
	}
}

func (e *BlockEditor) recomputeFindMatches() {
	if !e.find.open || e.find.query == "" {
		e.find.matches = nil
		e.find.matchesByBlock = nil
		e.find.Current = 0
		e.find.regexError = ""
		e.findVersion++
		return
	}
	matches, err := FindMatchesInDocument(e.doc, e.find.query, e.find.caseSensitive, e.find.useRegex)
	if err != nil {
		e.find.regexError = err.Error()
		e.find.matches = nil
		e.find.matchesByBlock = nil
		e.find.Current = 0
		e.findVersion++
		return
	}
	e.find.regexError = ""
	e.find.matches = matches
	if len(matches) == 0 {
		e.find.matchesByBlock = nil
		e.find.Current = 0
	} else {
		byBlock := make(map[string][]FindMatch, min(len(matches), 64))
		for _, m := range matches {
			byBlock[m.BlockID] = append(byBlock[m.BlockID], m)
		}
		e.find.matchesByBlock = byBlock
		if e.find.Current < 0 || e.find.Current >= len(matches) {
			e.find.Current = 0
		}
	}
	e.findVersion++
}

func (e *BlockEditor) matchesForBlock(blockID string) []FindMatch {
	if !e.find.open || len(e.find.matches) == 0 {
		return nil
	}
	if e.find.matchesByBlock != nil {
		return e.find.matchesByBlock[blockID]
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
// automatically expanding any closed toggleHeading/toggleBlock ancestors.
func (e *BlockEditor) FindNavigate(delta int, props contracts.BlockEditorProps) bool {
	if len(e.find.matches) == 0 {
		return false
	}
	n := len(e.find.matches)
	e.find.Current = ((e.find.Current+delta)%n + n) % n
	m := e.find.matches[e.find.Current]
	expanded := e.doc.ExpandAncestorsOf(m.BlockID)
	e.scrollTargetBlockID = m.BlockID
	e.pulseBlockID = m.BlockID
	e.pulseStart = e.now()
	if expanded && !props.ReadOnly {
		e.emitChange(props)
	}
	e.invalidate()
	return true
}

// ReplaceCurrentMatch replaces the active search match with e.find.replaceWith.
func (e *BlockEditor) ReplaceCurrentMatch(props contracts.BlockEditorProps) bool {
	if props.ReadOnly || !e.find.open || e.find.query == "" {
		return false
	}
	e.flushPendingEditsToHistory(true)
	e.recomputeFindMatches()
	if len(e.find.matches) == 0 {
		return false
	}
	idx := clampInt(e.find.Current, 0, len(e.find.matches)-1)
	e.find.Current = idx
	m := e.find.matches[idx]
	if loc, ok := e.doc.FindBlock(m.BlockID); ok && loc.Block != nil && !isFindReplaceableBlock(loc.Block.Type) {
		if len(e.find.matches) > 1 {
			nextIdx := (idx + 1) % len(e.find.matches)
			e.find.Current = nextIdx
			mNext := e.find.matches[nextIdx]
			e.doc.ExpandAncestorsOf(mNext.BlockID)
			e.scrollTargetBlockID = mNext.BlockID
		}
		e.notifyToast("info", "Skipped match", blockDisplayName(loc.Block.Type)+" text cannot be replaced here.")
		e.invalidate()
		return false
	}
	replaced := e.mutateStructural(props, func() bool {
		e.doc.ExpandAncestorsOf(m.BlockID)
		return e.replaceRuneRangeInBlock(m.BlockID, m.StartRune, m.EndRune, e.find.replaceWith)
	})
	if replaced {
		if len(e.find.matches) > 0 {
			nextIdx := clampInt(e.find.Current, 0, len(e.find.matches)-1)
			e.find.Current = nextIdx
			mNext := e.find.matches[nextIdx]
			e.doc.ExpandAncestorsOf(mNext.BlockID)
			e.scrollTargetBlockID = mNext.BlockID
		}
	}
	return replaced
}

// ReplaceAllMatches replaces every search match across the document in a single undo step.
func (e *BlockEditor) ReplaceAllMatches(props contracts.BlockEditorProps) int {
	if props.ReadOnly || !e.find.open || e.find.query == "" {
		return 0
	}
	e.flushPendingEditsToHistory(true)
	e.recomputeFindMatches()
	if len(e.find.matches) == 0 {
		return 0
	}
	byBlock := make(map[string][]FindMatch)
	var blockOrder []string
	for _, m := range e.find.matches {
		if _, seen := byBlock[m.BlockID]; !seen {
			blockOrder = append(blockOrder, m.BlockID)
		}
		byBlock[m.BlockID] = append(byBlock[m.BlockID], m)
	}
	replacedCount := 0
	e.mutateStructural(props, func() bool {
		didAny := false
		rep := e.find.replaceWith
		for _, blkID := range blockOrder {
			e.doc.ExpandAncestorsOf(blkID)
			ms := byBlock[blkID]
			loc, ok := e.doc.FindBlock(blkID)
			if !ok || loc.Block == nil {
				continue
			}
			blk := loc.Block
			switch blk.Type {
			case "blockMath":
				runes := []rune(blk.AttrString("latex"))
				repRunes := []rune(rep)
				n := e.applyBatchedRuneReplaces(&runes, ms, repRunes)
				if n > 0 {
					blk.SetAttr("latex", string(runes))
					replacedCount += n
					didAny = true
				}
			case "moteImage":
				runes := []rune(blk.AttrString("caption"))
				repRunes := []rune(rep)
				n := e.applyBatchedRuneReplaces(&runes, ms, repRunes)
				if n > 0 {
					blk.SetAttr("caption", string(runes))
					replacedCount += n
					didAny = true
				}
			case "codeBlock":
				runes := []rune(blk.CodeText())
				repRunes := []rune(rep)
				n := e.applyBatchedRuneReplaces(&runes, ms, repRunes)
				if n > 0 {
					blk.SetCodeText(string(runes))
					delete(e.codeStates, blk.ID)
					replacedCount += n
					didAny = true
				}
			case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary":
				totalRunes := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
				repRuneLen := utf8.RuneCountInString(rep)
				inlines := blk.Inlines
				blkChanged := false
				for i := len(ms) - 1; i >= 0; i-- {
					sr, er := ms[i].StartRune, ms[i].EndRune
					if sr < 0 || er > totalRunes || sr > er {
						continue
					}
					nextInlines, changed := replaceRuneRangeInInlines(inlines, sr, er, rep)
					if changed {
						inlines = nextInlines
						totalRunes += repRuneLen - (er - sr)
						replacedCount++
						blkChanged = true
					}
				}
				if blkChanged {
					blk.Inlines = inlines
					e.rebuildRichStateFromAST(blk, -1)
					didAny = true
				}
			}
		}
		return didAny
	})
	if replacedCount == 1 {
		e.notifyToast("info", "Replaced 1 match", "")
	} else if replacedCount > 1 {
		e.notifyToast("info", fmt.Sprintf("Replaced %d matches", replacedCount), "")
	}
	return replacedCount
}

func (e *BlockEditor) applyBatchedRuneReplaces(runes *[]rune, ms []FindMatch, repRunes []rune) int {
	src := *runes
	count := 0
	// Fast forward build across sorted non-overlapping matches.
	var out []rune
	cursor := 0
	inOrder := true
	for _, m := range ms {
		if m.StartRune < cursor || m.EndRune > len(src) || m.StartRune > m.EndRune {
			inOrder = false
			break
		}
		if out == nil {
			out = make([]rune, 0, len(src))
		}
		out = append(out, src[cursor:m.StartRune]...)
		out = append(out, repRunes...)
		cursor = m.EndRune
		count++
	}
	if inOrder {
		if count > 0 {
			out = append(out, src[cursor:]...)
			*runes = out
		}
		return count
	}
	// Fallback reverse-order replacement if any matches overlap or are unsorted.
	count = 0
	for i := len(ms) - 1; i >= 0; i-- {
		sr, er := ms[i].StartRune, ms[i].EndRune
		if sr < 0 || er > len(src) || sr > er {
			continue
		}
		next := make([]rune, 0, len(src)-(er-sr)+len(repRunes))
		next = append(next, src[:sr]...)
		next = append(next, repRunes...)
		next = append(next, src[er:]...)
		src = next
		count++
	}
	if count > 0 {
		*runes = src
	}
	return count
}

func isFindReplaceableBlock(blkType string) bool {
	switch blkType {
	case "paragraph", "heading", "toggleHeadingSummary", "toggleBlockSummary", "codeBlock", "blockMath", "moteImage":
		return true
	default:
		return false
	}
}

func (e *BlockEditor) replaceRuneRangeInBlock(blockID string, startRune, endRune int, replacement string) bool {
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
	case "moteImage":
		runes := []rune(blk.AttrString("caption"))
		if startRune < 0 || endRune > len(runes) || startRune > endRune {
			return false
		}
		next := string(runes[:startRune]) + replacement + string(runes[endRune:])
		blk.SetAttr("caption", next)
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
		totalRunes := utf8.RuneCountInString(InlinesDisplayPlainText(blk.Inlines))
		if startRune < 0 || endRune > totalRunes || startRune > endRune {
			return false
		}
		nextInlines, changed := replaceRuneRangeInInlines(blk.Inlines, startRune, endRune, replacement)
		if !changed {
			return false
		}
		blk.Inlines = nextInlines
		e.rebuildRichStateFromAST(blk, -1)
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
		case "noteLink":
			display := noteLinkDisplayLabel(in.Attrs)
			if display == "" {
				display = "Untitled"
			}
			rs := []rune(display)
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
				if cp.Attrs == nil {
					cp.Attrs = map[string]any{}
				}
				spliced := sb.String()
				if strings.TrimSpace(attrStr(cp.Attrs, "heading")) != "" {
					if newLabel, newHeading, hasSep := strings.Cut(spliced, " › "); hasSep {
						cp.Attrs["label"] = newLabel
						cp.Attrs["heading"] = newHeading
					} else {
						cp.Attrs["label"] = spliced
						delete(cp.Attrs, "heading")
					}
				} else {
					cp.Attrs["label"] = spliced
				}
				out = append(out, cp)
			}
		case "inlineMath":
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
			if len(in.RawJSON) > 0 {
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
			}
			out = append(out, in.Clone())
		}
	}
	return out, inserted
}

func (e *BlockEditor) renderFindReplaceOverlay(c *ui.Context, props contracts.BlockEditorProps) {
	if !e.find.open {
		return
	}
	ui.Overlay(c, func() {
		rightOff := float32(16) + max(float32(0), props.RightOverlayWidth)
		findW := float32(404)
		if winW, _ := c.Size(); winW > 0 && rightOff+findW > winW-16 {
			findW = max(280, winW-rightOff-16)
		}
		pop := design.NewPopover("find-box").
			Width(findW).
			Render(c, func(c *ui.Context) {
				ui.Column(c).Padding(10, 12).Gap(0).Children(func() {
					// Row 1: Find input + Aa / .* + counter + Prev/Next + Close
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
						if !props.ReadOnly {
							expBtn := ui.ButtonBase(c.Key("find-expand")).
								Label("Toggle replace").
								Tooltip("Toggle replace (⌘⌥F)").
								Size(24, 24).
								Radius(design.SurfaceRadiusControl()).
								Center().
								FocusRing(false).
								KeepFocus().
								Cursor(ui.CursorPointer).
								Transition(design.WithMotion(c, design.TransitionColors())).
								OnClick(func() {
									e.find.withReplace = !e.find.withReplace
									e.invalidate()
								})
							if expBtn.Hovered() {
								expBtn.Background(design.ColorWashHover())
							}
							rotTarget := float32(0)
							if e.find.withReplace {
								rotTarget = 90
							}
							rot := rotTarget
							if !c.Preferences().ReduceMotion && !c.Instant() {
								anim := design.AnimDisclosure
								if !e.find.withReplace {
									anim = design.AnimDisclosureOut
								}
								rot = expBtn.AnimateTo("chev-rot", rotTarget, anim)
							}
							expBtn.Children(func() {
								ui.Box(c).Size(14, 14).Center().TransformOrigin(0.5, 0.5).Rotate(rot).Children(func() {
									design.Icon(c, "chevron-right", 14, design.ColorMutedForeground())
								})
							})
						}

						// Search input inside design.Field (FieldSm)
						fieldWrap := ui.Box(c).Grow(1).MinWidth(100)
						fieldWrap.Children(func() {
							var findIn ui.Element
							findField := design.NewField("find-query-field").
								Size(design.FieldSm).
								Invalid(e.find.regexError != "").
								PaddingRight(7).
								Render(c, func(c *ui.Context) {
									inp := ui.TextInputBase(c.Key("find-query-input"), &e.find.query).
										Grow(1).FillHeight().MinWidth(0).
										Font(theme.UIFamily()).
										FontSize(design.GeoOf().Text).
										TextColor(design.ColorForeground()).
										Placeholder("Find in page…").
										PlaceholderColor(design.ColorFieldPlaceholder()).
										CaretColor(theme.Caret()).
										SelectionColor(theme.Selection()).
										FocusRing(false).
										Label("Find in page…").
										OnTextKey(func(k ui.TextKey) bool {
											if k.Key == ui.KeyEnter {
												if k.Text() != e.find.query {
													e.find.query = k.Text()
													e.recomputeFindMatches()
												}
												if k.Mods&ui.Shift != 0 {
													e.FindNavigate(-1, props)
												} else {
													e.FindNavigate(1, props)
												}
												return true
											}
											return false
										})
									inp.Bind(&e.find.queryHandle)
									findIn = inp
									if e.find.focusSearch {
										design.FocusSelectAll(c, &e.find.queryHandle, inp)
										e.find.focusSearch = false
									}
									if inp.Changed() {
										e.recomputeFindMatches()
										if len(e.find.matches) > 0 {
											e.FindNavigate(0, props)
										}
									}
									if inp.Submitted() {
										if c.Modifiers()&ui.Shift != 0 {
											e.FindNavigate(-1, props)
										} else {
											e.FindNavigate(1, props)
										}
									}
									if inp.Shortcut(0, ui.KeyEscape) {
										e.closeFindReplace()
									}
									if e.find.query != "" {
										design.FieldClearButton(c, "find-query-clear", "Clear search", func() {
											e.find.query = ""
											e.recomputeFindMatches()
											inp.Focus()
										})
									}

									countLabel := ""
									countCol := design.ColorMutedForeground()
									if e.find.regexError != "" {
										countLabel = "Invalid"
										countCol = design.ColorDestructive()
									} else if len(e.find.matches) > 0 {
										countLabel = fmt.Sprintf("%d / %d", e.find.Current+1, len(e.find.matches))
									} else if e.find.query != "" {
										countLabel = "No matches"
									}
									if countLabel != "" {
										ui.Box(c).MinWidth(48).AlignItems(ui.End).Shrink(0).Children(func() {
											ui.Text(c, countLabel).
												SingleLine().
												Font(theme.MonoFamily()).
												FontSize(11).
												TextColor(countCol)
										})
									}
								})
							design.AttachFieldFocus(findField, findIn)
						})

						design.GhostButton("find-case").
							Size(design.ButtonXs).
							Label("Aa").
							Tooltip("Match case").
							Selected(e.find.caseSensitive).
							KeepFocus().
							OnClick(func() {
								e.find.caseSensitive = !e.find.caseSensitive
								e.recomputeFindMatches()
							}).
							Render(c)

						design.GhostButton("find-regex").
							Size(design.ButtonXs).
							Label(".*").
							Tooltip("Use regular expression").
							Selected(e.find.useRegex).
							KeepFocus().
							OnClick(func() {
								e.find.useRegex = !e.find.useRegex
								e.recomputeFindMatches()
							}).
							Render(c)

						design.GhostButton("find-prev").
							Size(design.ButtonXs).
							Icon("chevron-up").
							Tooltip("Previous match (⇧↵)").
							Disabled(len(e.find.matches) == 0).
							KeepFocus().
							OnClick(func() {
								e.FindNavigate(-1, props)
							}).
							Render(c)

						design.GhostButton("find-next").
							Size(design.ButtonXs).
							Icon("chevron-down").
							Tooltip("Next match (↵)").
							Disabled(len(e.find.matches) == 0).
							KeepFocus().
							OnClick(func() {
								e.FindNavigate(1, props)
							}).
							Render(c)

						design.GhostButton("find-close").
							Size(design.ButtonXs).
							Icon("x").
							Tooltip("Close (Esc)").
							KeepFocus().
							OnClick(func() {
								e.closeFindReplace()
							}).
							Render(c)
					})

					errHost := ui.Box(c).Key("find-regex-err-slot").FillWidth().Shrink(0)
					lastErr := ui.Local(errHost, "err", func() string { return "" })
					if e.find.regexError != "" {
						*lastErr = e.find.regexError
					}
					errHost.Children(func() {
						design.Disclosure(c, "find-regex-err", e.find.regexError != "", func() {
							ui.Box(c).FillWidth().Padding(4, 0, 0, 28).Children(func() {
								ui.Text(c, humanizeRegexError(*lastErr)).
									Font(theme.UIFamily()).
									FontSize(11).
									TextColor(design.ColorDestructive())
							})
						})
					})

					// Row 2: Replace controls
					design.Disclosure(c, "find-replace-row", e.find.withReplace && !props.ReadOnly, func() {
						ui.Row(c).
							FillWidth().
							AlignItems(ui.Center).
							Gap(6).
							Padding(6, 0, 0, 28).
							Children(func() {
								ui.Box(c).Grow(1).MinWidth(100).Children(func() {
									var repIn ui.Element
									repField := design.NewField("find-replace-field").
										Size(design.FieldSm).
										PaddingRight(7).
										Render(c, func(c *ui.Context) {
											repInp := ui.TextInputBase(c.Key("find-replace-input"), &e.find.replaceWith).
												Grow(1).FillHeight().MinWidth(0).
												Font(theme.UIFamily()).
												FontSize(design.GeoOf().Text).
												TextColor(design.ColorForeground()).
												Placeholder("Replace with…").
												PlaceholderColor(design.ColorFieldPlaceholder()).
												CaretColor(theme.Caret()).
												SelectionColor(theme.Selection()).
												FocusRing(false).
												Label("Replace with…")
											repIn = repInp
											if repInp.Shortcut(0, ui.KeyEnter) || repInp.Submitted() {
												e.ReplaceCurrentMatch(props)
											}
											if repInp.Shortcut(0, ui.KeyEscape) {
												e.closeFindReplace()
											}
											if e.find.replaceWith != "" {
												design.FieldClearButton(c, "find-replace-clear", "Clear replacement", func() {
													e.find.replaceWith = ""
													repInp.Focus()
												})
											}
										})
									design.AttachFieldFocus(repField, repIn)
								})
								canReplace := e.find.query != "" && len(e.find.matches) > 0
								design.OutlineButton("find-replace-one").
									Size(design.ButtonSm).
									Label("Replace").
									Disabled(!canReplace).
									KeepFocus().
									OnClick(func() {
										e.ReplaceCurrentMatch(props)
									}).
									Render(c)
								if canReplace {
									design.PrimaryButton("find-replace-all").
										Size(design.ButtonSm).
										Label("Replace all").
										KeepFocus().
										OnClick(func() {
											e.ReplaceAllMatches(props)
										}).
										Render(c)
								} else {
									design.OutlineButton("find-replace-all").
										Size(design.ButtonSm).
										Label("Replace all").
										Disabled(true).
										KeepFocus().
										Render(c)
								}
							})
					})
				})
			})
		findTop := max(float32(62), e.rootBounds.Y+8)
		if props.Compact {
			findTop = max(float32(10), e.rootBounds.Y+8)
		}
		pop.Absolute().Top(findTop).Right(rightOff)
		if pop.Shortcut(0, ui.KeyEnter) {
			e.FindNavigate(1, props)
		}
		if pop.Shortcut(ui.Shift, ui.KeyEnter) {
			e.FindNavigate(-1, props)
		}
		e.trackOverlay(pop)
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

// --- 2. Left-Edge Minimal ≡ Outline Trigger (design.GhostButton Tool) & Floating design.Popover TOC ---

func (e *BlockEditor) cachedDocHeadingRefs() []HeadingRef {
	if e.doc == nil {
		return nil
	}
	if e.cachedHeadingRefsVer == e.headingVersion && e.cachedHeadingRefsVer > 0 {
		return e.cachedHeadingRefs
	}
	e.cachedHeadingRefs = ExtractHeadingRefs(e.doc)
	e.cachedHeadingRefsVer = e.headingVersion
	return e.cachedHeadingRefs
}

func (e *BlockEditor) renderFloatingToc(c *ui.Context, rootEl ui.Element, props contracts.BlockEditorProps) {
	if !props.ShowTOC || props.Compact {
		return
	}
	refs := e.cachedDocHeadingRefs()
	if len(refs) == 0 {
		return
	}

	tocRoot := ui.Row(c).Key("editor-toc-root").
		Absolute().
		Left(12).
		Top(24).
		AlignItems(ui.Start).
		Gap(6).
		ZIndex(20).
		Transition(design.WithMotion(c, design.TransitionOpacity()))
	tocRootHovered := tocRoot.Hovered()

	tocRoot.Children(func() {
		trigIcon := "catalogue-list"
		trigTip := "Table of contents"
		if e.tocOpen {
			trigIcon = "catalogue-collapse"
			trigTip = "Collapse table of contents"
		}
		trig := design.GhostButton("editor-toc-trigger").
			Size(design.ButtonTool).
			Icon(trigIcon).
			Tooltip(trigTip).
			Selected(e.tocOpen).
			KeepFocus().
			OnClick(func() {
				if e.tocOpen {
					e.tocOpen = false
					e.tocHoverSticky = false
					e.tocSuppressHover = true
				} else {
					e.tocOpen = true
				}
				e.invalidate()
			}).
			Render(c)
		if !e.tocOpen && e.tocHoverSticky {
			trig.Background(design.ColorWashHover())
		}
		trig.Label("Outline")

		trigHovered := trig.Hovered()
		if !trigHovered {
			e.tocSuppressHover = false
		} else if !e.tocSuppressHover {
			e.tocHoverSticky = true
		}

		if e.tocHoverSticky && !trigHovered {
			inHalo := tocRootHovered
			if !inHalo {
				if px, py, over := rootEl.PointerPosition(); over {
					tb := tocRoot.Bounds()
					rb := rootEl.Bounds()
					if tb.W > 0 && tb.H > 0 {
						relX := tb.X - rb.X
						relY := tb.Y - rb.Y
						inHalo = px >= relX-8 && px <= relX+tb.W+10 && py >= relY-8 && py <= relY+tb.H+10
					}
				}
			}
			if !inHalo {
				e.tocHoverSticky = false
			}
		}

		expanded := e.tocOpen || e.tocHoverSticky
		// Only claim window-level Esc when pinned (tocOpen) and no higher overlay is active,
		// or for hover-only TOC when the editor is otherwise completely idle (no overlay, drawer,
		// focused text input, or block selection) so passive hover never steals Esc from other layers.
		canClaimEsc := (e.tocOpen && !e.hasNonTOCOverlay()) ||
			(e.tocHoverSticky && !e.hasNonTOCOverlay() && props.RightOverlayWidth <= 0 &&
				!c.FocusTakesText() && e.selectedBlockID == "" && len(e.selectedBlockIDs) == 0)
		if expanded && canClaimEsc && c.Shortcut(0, ui.KeyEscape) {
			e.tocOpen = false
			e.tocHoverSticky = false
			e.tocSuppressHover = true
			expanded = false
			e.invalidate()
		}
		if !expanded {
			return
		}

		popBuilder := design.NewPopover("editor-toc-card").
			Menu().
			Width(232).
			Fit(360)
		if e.tocOpen && !e.tocHoverSticky {
			popBuilder.OnClickOutside(func() {
				e.tocOpen = false
			})
		}
		pop := popBuilder.Render(c, func(c *ui.Context) {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 12).Height(design.MenuLabelH).Children(func() {
				ui.Text(c, "Outline").
					SingleLine().
					Font(theme.UIFamily()).
					FontSize(design.TextXS).
					FontWeight(500).
					TextColor(design.ColorMutedForeground())
			})

			design.MenuSeparator(c)

			ui.Column(c).Gap(1).Children(func() {
				for idx, ref := range refs {
					target := ref
					indent := float32(max(0, ref.Item.Level-1) * 12)
					active := e.activeHeadingBlockID == ref.BlockID
					btn := ui.ButtonBase(c.Key("toc-item-"+itoa(idx)+"-"+ref.BlockID)).
						Label(ref.Item.Text).
						Tooltip(ref.Item.Text).
						Margin(0, design.GeoOf().MenuPad).
						Height(design.MenuRowH).
						Padding(0, 8, 0, 8+indent).
						Radius(design.GeoOf().MenuRowR).
						Gap(5).
						Justify(ui.Start).
						AlignItems(ui.Center).
						FocusRing(false).
						Cursor(ui.CursorPointer).
						KeepFocus().
						Transition(design.WithMotion(c, design.TransitionColors()))
					if active || btn.Hovered() {
						btn.Background(design.ColorAccent())
					}
					btn.Children(func() {
						fg := design.ColorMutedForeground()
						if active {
							fg = design.ColorForeground()
						} else if btn.Hovered() {
							fg = design.ColorAccentForeground()
						}
						if ref.Item.Kind == "toggleHeading" {
							design.Icon(c, "chevron-right", 12, design.ColorMutedForeground())
						}
						ui.Text(c, ref.Item.Text).
							SingleLine().
							Grow(1).
							MinWidth(0).
							Font(theme.UIFamily()).
							FontSize(12.5).
							FontWeight(500).
							TextColor(fg)
					})
					if btn.Clicked() {
						e.tocOpen = false
						e.tocHoverSticky = false
						e.tocSuppressHover = true
						e.scrollToHeadingRef(target, props)
					}
				}
			})
		})
		pop.KeepFocus()
		e.trackOverlay(pop)
	})
}

func humanizeRegexError(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "error parsing regexp: ")
	if idx := strings.Index(s, ": `"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = strings.ReplaceAll(s, "(?i)", "")
	if s == "" {
		return "Invalid regex pattern"
	}
	return "Invalid regex pattern: " + s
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
	if expanded && !props.ReadOnly {
		e.emitChange(props)
	}
	e.invalidate()
}
