package design

import (
	"runtime"
	"strings"
	"unicode"
)

const macShortcutRunes = "⌘⇧⌥⌃↵⌫⎋"

// FormatShortcut adapts a macOS glyph shortcut string (e.g. "⌘K", "⌘⇧N", "⌥Space", "⌘↵")
// for the current OS. On darwin it returns macShortcut unchanged; on linux and windows it maps
// macOS symbols to Ctrl/Shift/Alt/Enter/Backspace/Esc separated by "+", collapsing trailing "+".
func FormatShortcut(macShortcut string) string {
	return formatShortcutForOS(macShortcut, runtime.GOOS)
}

// FormatShortcutTokens splits a macOS glyph shortcut string into individual display keycap tokens
// suitable for Kbd rendering on the current OS (e.g. ["⌘", "⇧", "K"] on darwin,
// ["Ctrl", "Shift", "K"] on linux and windows).
func FormatShortcutTokens(macShortcut string) []string {
	return formatShortcutTokensForOS(macShortcut, runtime.GOOS)
}

func formatShortcutForOS(macShortcut, goos string) string {
	if goos == "darwin" || macShortcut == "" {
		return macShortcut
	}
	if !strings.ContainsAny(macShortcut, macShortcutRunes) {
		return macShortcut
	}
	tokens := formatShortcutTokensForOS(macShortcut, goos)
	return strings.Join(tokens, "+")
}

func formatShortcutTokensForOS(macShortcut, goos string) []string {
	raw := strings.TrimSpace(macShortcut)
	if raw == "" {
		return nil
	}
	isMac := goos == "darwin"
	runes := []rune(raw)
	tokens := make([]string, 0, len(runes))
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	hasMoreNonSpace := func(from int) bool {
		for j := from; j < len(runes); j++ {
			if !unicode.IsSpace(runes[j]) {
				return true
			}
		}
		return false
	}
	emitMod := func(macTok, otherTok string) {
		flush()
		if isMac {
			tokens = append(tokens, macTok)
			return
		}
		// Avoid duplicating "Ctrl" when both ⌃ and ⌘ appear in one chord.
		if otherTok == "Ctrl" {
			for _, existing := range tokens {
				if existing == "Ctrl" {
					return
				}
			}
		}
		tokens = append(tokens, otherTok)
	}
	for i, r := range runes {
		switch r {
		case '⌘':
			emitMod("⌘", "Ctrl")
		case '⌃':
			emitMod("⌃", "Ctrl")
		case '⌥':
			emitMod("⌥", "Alt")
		case '⇧':
			emitMod("⇧", "Shift")
		case '↵':
			emitMod("↵", "Enter")
		case '⌫':
			emitMod("⌫", "Backspace")
		case '⎋':
			emitMod("⎋", "Esc")
		case '+':
			if (buf.Len() > 0 || len(tokens) > 0) && hasMoreNonSpace(i+1) {
				flush()
			} else {
				buf.WriteRune(r)
			}
		default:
			if unicode.IsSpace(r) {
				flush()
			} else {
				buf.WriteRune(r)
			}
		}
	}
	flush()
	return tokens
}
