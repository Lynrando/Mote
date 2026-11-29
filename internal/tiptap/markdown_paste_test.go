package tiptap_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/tiptap"
)

func TestMarkdownPasteInlineMarksAndNestedSyntax(t *testing.T) {
	cases := []struct {
		name     string
		md       string
		wantJSON []string
		noJSON   []string
	}{
		{
			name:     "bold_asterisks",
			md:       "Hello **world**!",
			wantJSON: []string{`"text":"world"`, `"type":"bold"`},
		},
		{
			name:     "bold_underscores",
			md:       "Hello __world__!",
			wantJSON: []string{`"text":"world"`, `"type":"bold"`},
		},
		{
			name:     "italic_asterisks",
			md:       "Hello *world*!",
			wantJSON: []string{`"text":"world"`, `"type":"italic"`},
		},
		{
			name:     "italic_underscores",
			md:       "Hello _world_!",
			wantJSON: []string{`"text":"world"`, `"type":"italic"`},
		},
		{
			name:     "bold_italic_triple",
			md:       "***important*** and ___urgent___",
			wantJSON: []string{`"text":"important"`, `"text":"urgent"`, `"type":"bold"`, `"type":"italic"`},
		},
		{
			name:     "nested_bold_and_italic",
			md:       "**bold *italic*** and *italic **bold** end*",
			wantJSON: []string{`"text":"bold "`, `"text":"italic"`, `"text":"bold"`, `"text":" end"`, `"type":"bold"`, `"type":"italic"`},
		},
		{
			name:     "strike_code_link_math_wikilink",
			md:       "~~old~~ `go test` [Mote](https://example.com) $E=mc^2$ [[Spec#API]]",
			wantJSON: []string{`"type":"strike"`, `"type":"code"`, `"href":"https://example.com"`, `"type":"inlineMath"`, `"latex":"E=mc^2"`, `"type":"noteLink"`, `"heading":"API"`},
		},
		{
			name:     "link_with_balanced_parens_and_title",
			md:       `Read [Go](https://en.wikipedia.org/wiki/Go_(programming_language) "Go Lang") now`,
			wantJSON: []string{`"text":"Go"`, `"href":"https://en.wikipedia.org/wiki/Go_(programming_language)"`},
		},
		{
			name:     "bold_containing_code_with_asterisks",
			md:       "**use `a**b` safely**",
			wantJSON: []string{`"text":"a**b"`, `"type":"code"`, `"type":"bold"`},
		},
		{
			name:     "highlight_and_underline",
			md:       "==marked== and <u>underlined</u>",
			wantJSON: []string{`"text":"marked"`, `"type":"highlight"`, `"text":"underlined"`, `"type":"underline"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := string(tiptap.MarkdownToDocBytes(tc.md))
			for _, w := range tc.wantJSON {
				if !strings.Contains(raw, w) {
					t.Fatalf("input %q: expected JSON to contain %s, got:\n%s", tc.md, w, raw)
				}
			}
			for _, nw := range tc.noJSON {
				if strings.Contains(raw, nw) {
					t.Fatalf("input %q: expected JSON NOT to contain %s, got:\n%s", tc.md, nw, raw)
				}
			}
		})
	}
}

func TestMarkdownPasteFalsePositiveProtection(t *testing.T) {
	plainCases := []string{
		"foo_bar_baz",
		"my__var__name and _private_var and MAX_RETRY_COUNT",
		"Budget is $100 and $200, range $100-$200, single $100$",
		"Env vars $HOME/$USER and ${FOO}/${BAR}",
		"Price $50 ($USD)",
		"https://example.com/_test_/foo_bar?q=$a+$b",
		"https://example.com/a*b*c/~~v1~~",
		"if (a == 1 && b == 2) { x = a * b * c; }",
		"src/**/*.ts",
		">= 5",
		">100ms",
		">>> print(1)",
		"![Unresolved](https://example.com/pic.png)",
	}

	for _, text := range plainCases {
		raw := tiptap.MarkdownToDocBytes(text)
		var doc struct {
			Type    string `json:"type"`
			Content []struct {
				Type    string `json:"type"`
				Content []struct {
					Type  string `json:"type"`
					Text  string `json:"text"`
					Marks []any  `json:"marks"`
				} `json:"content"`
			} `json:"content"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %q: %v", text, err)
		}
		if len(doc.Content) != 1 || doc.Content[0].Type != "paragraph" {
			t.Fatalf("input %q: expected single paragraph, got %s", text, string(raw))
		}
		if len(doc.Content[0].Content) != 1 || doc.Content[0].Content[0].Type != "text" ||
			len(doc.Content[0].Content[0].Marks) != 0 || doc.Content[0].Content[0].Text != text {
			t.Fatalf("input %q: expected untouched plain text with zero marks, got %s", text, string(raw))
		}
	}
}

func TestMarkdownPasteTablesShortDashesTildeFencesAndInfoStrings(t *testing.T) {
	md := strings.Join([]string{
		"| Col A | Col B |",
		"| - | :-: |",
		"| `a | b` | Line 1<br/>Line 2 |",
		"",
		"~~~py",
		"print('tilde')",
		"~~~",
		"",
		"```go title=\"main.go\"",
		"package main",
		"```",
		"",
		"- - -",
	}, "\n")

	raw := string(tiptap.MarkdownToDocBytes(md))
	for _, want := range []string{
		`"type":"table"`,
		`"type":"tableHeader"`,
		`"text":"a | b"`,
		`"type":"hardBreak"`,
		`"language":"python"`,
		`"text":"print('tilde')"`,
		`"language":"go"`,
		`"text":"package main"`,
		`"type":"horizontalRule"`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("expected JSON to contain %s, got:\n%s", want, raw)
		}
	}
}
