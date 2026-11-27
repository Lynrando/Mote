package yjsutil

import (
	"fmt"
	"regexp"
	"strings"
)

const contentFragmentName = "content"

var (
	sha256Re     = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	whitespaceRe = regexp.MustCompile(`\s+`)
)

type blockKind int

const (
	blockParagraph blockKind = iota
	blockHeading
	blockBulletList
	blockTaskList
	blockCodeBlock
	blockBlockquote
)

type parsedBlock struct {
	kind     blockKind
	text     string
	level    int
	language string
	items    []listEntry
}

type listEntry struct {
	text    string
	checked bool
}

// parseBlocks converts plain text or lightweight Markdown into Tiptap v3 schema-compatible blocks.
// All generated node types strictly match Mote's NoteEditor.tsx schema:
// paragraph, heading (levels 1..3), bulletList/listItem, taskList/taskItem, codeBlock, blockquote.
func parseBlocks(input string) []parsedBlock {
	normalized := strings.ReplaceAll(input, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if strings.TrimSpace(normalized) == "" {
		return []parsedBlock{{kind: blockParagraph, text: ""}}
	}

	lines := strings.Split(normalized, "\n")
	var blocks []parsedBlock
	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block: ```lang
		if strings.HasPrefix(trimmed, "```") {
			lang := normalizeCodeLanguage(strings.TrimSpace(strings.TrimPrefix(trimmed, "```")))
			i++
			var codeLines []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
				codeLines = append(codeLines, lines[i])
				i++
			}
			if i < len(lines) {
				i++ // consume closing fence
			}
			blocks = append(blocks, parsedBlock{
				kind:     blockCodeBlock,
				language: lang,
				text:     strings.Join(codeLines, "\n"),
			})
			continue
		}

		// Heading: # / ## / ### (Tiptap NoteEditor configures levels [1, 2, 3])
		if level, text, ok := parseHeadingLine(trimmed); ok {
			blocks = append(blocks, parsedBlock{
				kind:  blockHeading,
				level: level,
				text:  text,
			})
			i++
			continue
		}

		// Task list: - [ ] / - [x] / * [ ] / * [x]
		if entry, ok := parseTaskLine(trimmed); ok {
			entries := []listEntry{entry}
			i++
			for i < len(lines) {
				if next, ok := parseTaskLine(strings.TrimSpace(lines[i])); ok {
					entries = append(entries, next)
					i++
				} else {
					break
				}
			}
			blocks = append(blocks, parsedBlock{
				kind:  blockTaskList,
				items: entries,
			})
			continue
		}

		// Bullet list: - item or * item
		if itemText, ok := parseBulletLine(trimmed); ok {
			entries := []listEntry{{text: itemText}}
			i++
			for i < len(lines) {
				lt := strings.TrimSpace(lines[i])
				if _, isTask := parseTaskLine(lt); isTask {
					break
				}
				if nextText, ok := parseBulletLine(lt); ok {
					entries = append(entries, listEntry{text: nextText})
					i++
				} else {
					break
				}
			}
			blocks = append(blocks, parsedBlock{
				kind:  blockBulletList,
				items: entries,
			})
			continue
		}

		// Blockquote: > text
		if quoteText, ok := parseBlockquoteLine(trimmed); ok {
			var qLines []string
			qLines = append(qLines, quoteText)
			i++
			for i < len(lines) {
				if next, ok := parseBlockquoteLine(strings.TrimSpace(lines[i])); ok {
					qLines = append(qLines, next)
					i++
				} else {
					break
				}
			}
			blocks = append(blocks, parsedBlock{
				kind: blockBlockquote,
				text: strings.Join(qLines, "\n"),
			})
			continue
		}

		// Default: each non-empty line becomes a Tiptap paragraph (preserving line-oriented notes cleanly).
		blocks = append(blocks, parsedBlock{
			kind: blockParagraph,
			text: line,
		})
		i++
	}

	if len(blocks) == 0 {
		return []parsedBlock{{kind: blockParagraph, text: ""}}
	}
	return blocks
}

var codeLanguageAliases = map[string]string{
	"ts":    "typescript",
	"js":    "javascript",
	"py":    "python",
	"sh":    "bash",
	"shell": "bash",
	"zsh":   "bash",
	"yml":   "yaml",
	"md":    "markdown",
	"rs":    "rust",
	"c++":   "cpp",
	"cs":    "csharp",
}

// normalizeCodeLanguage maps common short fence aliases (e.g. ts, js, py, sh, yml, md)
// to canonical language names recognized by Tiptap's MoteCodeBlock selector.
func normalizeCodeLanguage(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "" {
		return ""
	}
	if canonical, ok := codeLanguageAliases[norm]; ok {
		return canonical
	}
	return norm
}

func parseHeadingLine(trimmed string) (int, string, bool) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, "", false
	}
	text := strings.TrimSpace(trimmed[level+1:])
	if text == "" {
		return 0, "", false
	}
	if level > 3 {
		level = 3
	}
	return level, text, true
}

func parseTaskLine(trimmed string) (listEntry, bool) {
	prefixes := []struct {
		prefix  string
		checked bool
	}{
		{"- [ ] ", false},
		{"- [x] ", true},
		{"- [X] ", true},
		{"* [ ] ", false},
		{"* [x] ", true},
		{"* [X] ", true},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(trimmed, p.prefix) {
			return listEntry{
				text:    strings.TrimSpace(strings.TrimPrefix(trimmed, p.prefix)),
				checked: p.checked,
			}, true
		}
	}
	return listEntry{}, false
}

func parseBulletLine(trimmed string) (string, bool) {
	if strings.HasPrefix(trimmed, "- ") {
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), true
	}
	if strings.HasPrefix(trimmed, "* ") {
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "* ")), true
	}
	return "", false
}

func parseBlockquoteLine(trimmed string) (string, bool) {
	if trimmed == ">" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "> ") {
		return strings.TrimPrefix(trimmed, "> "), true
	}
	return "", false
}

func writeBlocksToBuilder(b *updateBuilder, blocks []parsedBlock, initialOrigin *ID) {
	prevOrigin := initialOrigin
	for _, blk := range blocks {
		var blkID ID
		switch blk.kind {
		case blockHeading:
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "heading")
			b.setAttribute(blkID, "level", blk.level)
			if blk.text != "" {
				txtID := b.appendXmlText(blkID, nil)
				b.appendString(txtID, blk.text)
			}
		case blockBulletList:
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "bulletList")
			var prevLI *ID
			for _, entry := range blk.items {
				liID := b.appendXmlElement("", &blkID, prevLI, "listItem")
				pID := b.appendXmlElement("", &liID, nil, "paragraph")
				if entry.text != "" {
					txtID := b.appendXmlText(pID, nil)
					b.appendString(txtID, entry.text)
				}
				liCopy := liID
				prevLI = &liCopy
			}
		case blockTaskList:
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "taskList")
			var prevTI *ID
			for _, entry := range blk.items {
				tiID := b.appendXmlElement("", &blkID, prevTI, "taskItem")
				b.setAttribute(tiID, "checked", entry.checked)
				pID := b.appendXmlElement("", &tiID, nil, "paragraph")
				if entry.text != "" {
					txtID := b.appendXmlText(pID, nil)
					b.appendString(txtID, entry.text)
				}
				tiCopy := tiID
				prevTI = &tiCopy
			}
		case blockCodeBlock:
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "codeBlock")
			if blk.language != "" {
				b.setAttribute(blkID, "language", blk.language)
			}
			if blk.text != "" {
				txtID := b.appendXmlText(blkID, nil)
				b.appendString(txtID, blk.text)
			}
		case blockBlockquote:
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "blockquote")
			var prevP *ID
			for _, line := range strings.Split(blk.text, "\n") {
				pID := b.appendXmlElement("", &blkID, prevP, "paragraph")
				if line != "" {
					txtID := b.appendXmlText(pID, nil)
					b.appendString(txtID, line)
				}
				pCopy := pID
				prevP = &pCopy
			}
		default: // blockParagraph
			blkID = b.appendXmlElement(contentFragmentName, nil, prevOrigin, "paragraph")
			if blk.text != "" {
				txtID := b.appendXmlText(blkID, nil)
				b.appendString(txtID, blk.text)
			}
		}
		idCopy := blkID
		prevOrigin = &idCopy
	}
}

// CreateDocUpdate constructs a valid Yjs v1 binary update containing a Y.XmlFragment("content")
// populated with Tiptap v3 / y-prosemirror compatible XmlElement blocks.
func CreateDocUpdate(markdownOrText string) ([]byte, error) {
	blocks := parseBlocks(markdownOrText)
	b := newUpdateBuilder(randomClientID(nil))
	writeBlocksToBuilder(b, blocks, nil)
	return b.encode(), nil
}

// AppendParagraphsUpdate decodes an existing note's Yjs v1 state (optional snapshot + incremental updates),
// appends new Tiptap-compatible blocks at the end of Y.XmlFragment("content"), and returns ONLY the
// minimal incremental Yjs v1 update. If no existing Yjs state is present, it falls back to CreateDocUpdate.
func AppendParagraphsUpdate(existingSnapshot []byte, existingUpdates [][]byte, text string) ([]byte, error) {
	hasExisting := len(existingSnapshot) > 0
	if !hasExisting {
		for _, u := range existingUpdates {
			if len(u) > 0 {
				hasExisting = true
				break
			}
		}
	}
	if !hasExisting {
		return CreateDocUpdate(text)
	}

	doc := NewDoc()
	if len(existingSnapshot) > 0 {
		if err := doc.ApplyUpdate(existingSnapshot); err != nil {
			return nil, fmt.Errorf("decode existing snapshot: %w", err)
		}
	}
	for i, u := range existingUpdates {
		if len(u) == 0 {
			continue
		}
		if err := doc.ApplyUpdate(u); err != nil {
			return nil, fmt.Errorf("decode existing update[%d]: %w", i, err)
		}
	}

	var origin *ID
	if frag := doc.Share[contentFragmentName]; frag != nil {
		if last := frag.LastItem(); last != nil {
			lastID := last.LastID()
			origin = &lastID
		}
	}

	blocks := parseBlocks(text)
	b := newUpdateBuilder(randomClientID(doc.Clients))
	writeBlocksToBuilder(b, blocks, origin)
	return b.encode(), nil
}

// Projection represents plain-text & attachment metadata extracted from a Yjs document,
// matching web/src/sync/yjsManager.ts extractProjectionFromYDoc().
type Projection struct {
	PlainText     string
	Excerpt       string
	BlobHashes    []string
	CoverBlobHash string
}

// BuildProjectionFromText computes plain_text & excerpt directly from plain text.
func BuildProjectionFromText(text string) (plainText, excerpt string) {
	plainText = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"))
	excerpt = makeExcerpt(plainText)
	return plainText, excerpt
}

func makeExcerpt(plainText string) string {
	collapsed := strings.TrimSpace(whitespaceRe.ReplaceAllString(plainText, " "))
	runes := []rune(collapsed)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return collapsed
}

// ExtractProjection decodes snapshot + updates and computes plain_text, excerpt, blob_hashes, and cover_blob_hash.
func ExtractProjection(snapshot []byte, updates [][]byte) (*Projection, error) {
	doc, err := decodeDoc(snapshot, updates)
	if err != nil {
		return nil, err
	}
	frag := doc.Share[contentFragmentName]
	var (
		lines      []string
		blobHashes []string
	)
	if frag != nil {
		collectTypeProjection(frag, &lines, &blobHashes)
	}
	var cleaned []string
	for _, l := range lines {
		t := strings.TrimRight(l, " \t")
		if t != "" {
			cleaned = append(cleaned, t)
		}
	}
	plainText := strings.TrimSpace(strings.Join(cleaned, "\n"))
	uniqueHashes := dedupeStrings(blobHashes)
	cover := ""
	if len(uniqueHashes) > 0 {
		cover = uniqueHashes[0]
	}
	return &Projection{
		PlainText:     plainText,
		Excerpt:       makeExcerpt(plainText),
		BlobHashes:    uniqueHashes,
		CoverBlobHash: cover,
	}, nil
}

// ExtractMarkdown renders Y.XmlFragment("content") from snapshot + updates into clean GFM Markdown
// and returns all referenced blob SHA-256 hashes.
func ExtractMarkdown(snapshot []byte, updates [][]byte, assetResolver func(sha256 string) string) (string, []string, error) {
	doc, err := decodeDoc(snapshot, updates)
	if err != nil {
		return "", nil, err
	}
	frag := doc.Share[contentFragmentName]
	if frag == nil {
		return "", nil, nil
	}
	if assetResolver == nil {
		assetResolver = func(sha string) string { return "assets/" + sha }
	}
	var blobs []string
	md := renderTypeMarkdown(frag, assetResolver, &blobs, "")
	return md, dedupeStrings(blobs), nil
}

func decodeDoc(snapshot []byte, updates [][]byte) (*Doc, error) {
	doc := NewDoc()
	if len(snapshot) > 0 {
		if err := doc.ApplyUpdate(snapshot); err != nil {
			return nil, fmt.Errorf("decode snapshot: %w", err)
		}
	}
	for i, u := range updates {
		if len(u) == 0 {
			continue
		}
		if err := doc.ApplyUpdate(u); err != nil {
			return nil, fmt.Errorf("decode update[%d]: %w", i, err)
		}
	}
	return doc, nil
}

func extractBlobSHA(t *AbstractType) string {
	for _, key := range []string{"sha256", "data-sha256", "blobHash"} {
		if v, ok := t.GetAttribute(key); ok {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				if sha256Re.MatchString(s) {
					return strings.ToLower(s)
				}
			}
		}
	}
	return ""
}

func collectInlineText(t *AbstractType) string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	for it := t.Start; it != nil; it = it.Right {
		if it.Deleted || it.Content == nil {
			continue
		}
		switch it.Content.Kind {
		case contentString:
			b.WriteString(it.Content.Str)
		case contentType:
			if it.Content.Type != nil {
				b.WriteString(collectInlineText(it.Content.Type))
			}
		}
	}
	return b.String()
}

func collectTypeProjection(t *AbstractType, lines *[]string, blobHashes *[]string) {
	if t == nil {
		return
	}
	if t.TypeRef == typeRefXmlText {
		if txt := collectInlineText(t); txt != "" {
			*lines = append(*lines, txt)
		}
		return
	}
	if t.TypeRef == typeRefXmlElement {
		if sha := extractBlobSHA(t); sha != "" {
			*blobHashes = append(*blobHashes, sha)
		}
		name := strings.ToLower(t.NodeName)
		if name == "moteimage" {
			if v, ok := t.GetAttribute("caption"); ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					*lines = append(*lines, strings.TrimSpace(s))
				}
			}
			return
		}
		if name == "moteattachment" {
			if v, ok := t.GetAttribute("filename"); ok {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					*lines = append(*lines, strings.TrimSpace(s))
				}
			}
			return
		}
	}

	var inlineParts []string
	for it := t.Start; it != nil; it = it.Right {
		if it.Deleted || it.Content == nil {
			continue
		}
		switch it.Content.Kind {
		case contentString:
			inlineParts = append(inlineParts, it.Content.Str)
		case contentType:
			child := it.Content.Type
			if child == nil {
				continue
			}
			if child.TypeRef == typeRefXmlText {
				inlineParts = append(inlineParts, collectInlineText(child))
			} else {
				if len(inlineParts) > 0 {
					*lines = append(*lines, strings.Join(inlineParts, ""))
					inlineParts = inlineParts[:0]
				}
				collectTypeProjection(child, lines, blobHashes)
			}
		}
	}
	if len(inlineParts) > 0 {
		*lines = append(*lines, strings.Join(inlineParts, ""))
	}
}

func renderTypeMarkdown(t *AbstractType, assetResolver func(string) string, blobs *[]string, indent string) string {
	var blocks []string
	for it := t.Start; it != nil; it = it.Right {
		if it.Deleted || it.Content == nil {
			continue
		}
		if it.Content.Kind == contentString {
			if txt := strings.TrimSpace(it.Content.Str); txt != "" {
				blocks = append(blocks, txt)
			}
			continue
		}
		if it.Content.Kind != contentType || it.Content.Type == nil {
			continue
		}
		child := it.Content.Type
		if child.TypeRef == typeRefXmlText {
			if txt := strings.TrimSpace(collectInlineText(child)); txt != "" {
				blocks = append(blocks, txt)
			}
			continue
		}
		if child.TypeRef != typeRefXmlElement {
			continue
		}
		tag := strings.ToLower(child.NodeName)
		switch tag {
		case "heading":
			level := 1
			if v, ok := child.GetAttribute("level"); ok {
				switch n := v.(type) {
				case int64:
					level = int(n)
				case float64:
					level = int(n)
				case int:
					level = n
				}
			}
			if level < 1 {
				level = 1
			}
			if level > 6 {
				level = 6
			}
			blocks = append(blocks, strings.Repeat("#", level)+" "+collectInlineText(child))
		case "paragraph":
			if txt := collectInlineText(child); txt != "" {
				blocks = append(blocks, txt)
			}
		case "blockquote":
			inner := renderTypeMarkdown(child, assetResolver, blobs, "")
			if inner != "" {
				var qLines []string
				for _, l := range strings.Split(inner, "\n") {
					qLines = append(qLines, "> "+l)
				}
				blocks = append(blocks, strings.Join(qLines, "\n"))
			}
		case "codeblock":
			lang := ""
			if v, ok := child.GetAttribute("language"); ok {
				if s, ok := v.(string); ok && s != "plaintext" {
					lang = s
				}
			}
			blocks = append(blocks, fmt.Sprintf("```%s\n%s\n```", lang, collectInlineText(child)))
		case "horizontalrule":
			blocks = append(blocks, "---")
		case "bulletlist":
			var listLines []string
			for li := child.Start; li != nil; li = li.Right {
				if !li.Deleted && li.Content != nil && li.Content.Type != nil {
					listLines = append(listLines, indent+"- "+collectInlineText(li.Content.Type))
				}
			}
			if len(listLines) > 0 {
				blocks = append(blocks, strings.Join(listLines, "\n"))
			}
		case "orderedlist":
			var listLines []string
			idx := 1
			for li := child.Start; li != nil; li = li.Right {
				if !li.Deleted && li.Content != nil && li.Content.Type != nil {
					listLines = append(listLines, fmt.Sprintf("%s%d. %s", indent, idx, collectInlineText(li.Content.Type)))
					idx++
				}
			}
			if len(listLines) > 0 {
				blocks = append(blocks, strings.Join(listLines, "\n"))
			}
		case "tasklist":
			var listLines []string
			for ti := child.Start; ti != nil; ti = ti.Right {
				if !ti.Deleted && ti.Content != nil && ti.Content.Type != nil {
					checked := false
					if v, ok := ti.Content.Type.GetAttribute("checked"); ok {
						switch b := v.(type) {
						case bool:
							checked = b
						case string:
							checked = b == "true"
						}
					}
					mark := " "
					if checked {
						mark = "x"
					}
					listLines = append(listLines, fmt.Sprintf("%s- [%s] %s", indent, mark, collectInlineText(ti.Content.Type)))
				}
			}
			if len(listLines) > 0 {
				blocks = append(blocks, strings.Join(listLines, "\n"))
			}
		case "image", "moteimage":
			sha := extractBlobSHA(child)
			alt := ""
			if v, ok := child.GetAttribute("caption"); ok {
				if s, ok := v.(string); ok {
					alt = s
				}
			} else if v, ok := child.GetAttribute("alt"); ok {
				if s, ok := v.(string); ok {
					alt = s
				}
			}
			if sha != "" {
				*blobs = append(*blobs, sha)
				blocks = append(blocks, fmt.Sprintf("![%s](%s)", alt, assetResolver(sha)))
			}
		case "moteattachment":
			sha := extractBlobSHA(child)
			filename := sha
			if v, ok := child.GetAttribute("filename"); ok {
				if s, ok := v.(string); ok && s != "" {
					filename = s
				}
			}
			if sha != "" {
				*blobs = append(*blobs, sha)
				blocks = append(blocks, fmt.Sprintf("[%s](%s)", filename, assetResolver(sha)))
			}
		default:
			if txt := strings.TrimSpace(collectInlineText(child)); txt != "" {
				blocks = append(blocks, txt)
			}
		}
	}
	return strings.TrimSpace(strings.Join(blocks, "\n\n"))
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
