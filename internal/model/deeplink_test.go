package model

import "testing"

func TestParseAndFormatDeepLink(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		want      DeepLinkTarget
		canonical string
	}{
		{
			name:  "note simple",
			input: "mote://note/0195f8b0-1234",
			want: DeepLinkTarget{
				Kind: DeepLinkNote,
				Ref:  "0195f8b0-1234",
			},
			canonical: "mote://note/0195f8b0-1234",
		},
		{
			name:  "note with block heading and split",
			input: "mote://note/Work%2FArchitecture?block=blk_1&heading=Overview%20%26%20Goals&split=1",
			want: DeepLinkTarget{
				Kind:    DeepLinkNote,
				Ref:     "Work/Architecture",
				Block:   "blk_1",
				Heading: "Overview & Goals",
				Split:   true,
			},
			canonical: "mote://note/Work%2FArchitecture?block=blk_1&heading=Overview+%26+Goals&split=1",
		},
		{
			name:  "note with multi-segment folder path and CJK",
			input: "mote://note/工程/知识图谱设计?split=true",
			want: DeepLinkTarget{
				Kind:  DeepLinkNote,
				Ref:   "工程/知识图谱设计",
				Split: true,
			},
			canonical: "mote://note/%E5%B7%A5%E7%A8%8B%2F%E7%9F%A5%E8%AF%86%E5%9B%BE%E8%B0%B1%E8%AE%BE%E8%AE%A1?split=1",
		},
		{
			name:  "collection canonical",
			input: "mote://collection/col-123?view=board&row=rec-9&split=1",
			want: DeepLinkTarget{
				Kind:  DeepLinkCollection,
				Ref:   "col-123",
				View:  "board",
				Row:   "rec-9",
				Split: true,
			},
			canonical: "mote://collection/col-123?view=board&row=rec-9&split=1",
		},
		{
			name:  "collection db alias",
			input: "mote://db/Reading%20List?view=gallery&row=book-1",
			want: DeepLinkTarget{
				Kind: DeepLinkCollection,
				Ref:  "Reading List",
				View: "gallery",
				Row:  "book-1",
			},
			canonical: "mote://collection/Reading%20List?view=gallery&row=book-1",
		},
		{
			name:  "board canonical",
			input: "mote://board/wb-42?split=1",
			want: DeepLinkTarget{
				Kind:  DeepLinkBoard,
				Ref:   "wb-42",
				Split: true,
			},
			canonical: "mote://board/wb-42?split=1",
		},
		{
			name:  "board canvas alias",
			input: "mote://canvas/System%20Map",
			want: DeepLinkTarget{
				Kind: DeepLinkBoard,
				Ref:  "System Map",
			},
			canonical: "mote://board/System%20Map",
		},
		{
			name:  "graph root",
			input: "mote://graph",
			want: DeepLinkTarget{
				Kind: DeepLinkGraph,
			},
			canonical: "mote://graph",
		},
		{
			name:  "graph focused note",
			input: "mote://graph?note=note-77",
			want: DeepLinkTarget{
				Kind: DeepLinkGraph,
				Ref:  "note-77",
				Note: "note-77",
			},
			canonical: "mote://graph?note=note-77",
		},
		{
			name:  "search query",
			input: "mote://search?q=encrypted+cloud+sync",
			want: DeepLinkTarget{
				Kind:  DeepLinkSearch,
				Query: "encrypted cloud sync",
			},
			canonical: "mote://search?q=encrypted+cloud+sync",
		},
		{
			name:  "home",
			input: "MOTE://home",
			want: DeepLinkTarget{
				Kind: DeepLinkHome,
			},
			canonical: "mote://home",
		},
		{
			name:  "relay https endpoint normalized",
			input: "mote://relay?url=HTTPS%3A%2F%2FRelay.Example.COM%2F&code=pair_code-1234",
			want: DeepLinkTarget{
				Kind:     DeepLinkRelay,
				Endpoint: "https://relay.example.com",
				Code:     "pair_code-1234",
			},
			canonical: "mote://relay?url=https%3A%2F%2Frelay.example.com&code=pair_code-1234",
		},
		{
			name:  "relay loopback http localhost",
			input: "mote://relay?url=http%3A%2F%2Flocalhost%3A8787%2F&code=AbCdEf12_34-56",
			want: DeepLinkTarget{
				Kind:     DeepLinkRelay,
				Endpoint: "http://localhost:8787",
				Code:     "AbCdEf12_34-56",
			},
			canonical: "mote://relay?url=http%3A%2F%2Flocalhost%3A8787&code=AbCdEf12_34-56",
		},
		{
			name:  "relay loopback http ipv4",
			input: "mote://relay?url=http%3A%2F%2F127.0.0.1%3A9000%2Fapi%2F&code=12345678",
			want: DeepLinkTarget{
				Kind:     DeepLinkRelay,
				Endpoint: "http://127.0.0.1:9000/api",
				Code:     "12345678",
			},
			canonical: "mote://relay?url=http%3A%2F%2F127.0.0.1%3A9000%2Fapi&code=12345678",
		},
		{
			name:  "relay loopback http ipv6",
			input: "mote://relay?url=http%3A%2F%2F%5B%3A%3A1%5D%3A8787%2F&code=12345678",
			want: DeepLinkTarget{
				Kind:     DeepLinkRelay,
				Endpoint: "http://[::1]:8787",
				Code:     "12345678",
			},
			canonical: "mote://relay?url=http%3A%2F%2F%5B%3A%3A1%5D%3A8787&code=12345678",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseDeepLink(tc.input)
			if err != nil {
				t.Fatalf("ParseDeepLink(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("ParseDeepLink(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
			formatted := FormatDeepLink(got)
			if formatted != tc.canonical {
				t.Fatalf("FormatDeepLink(%+v) = %q, want %q", got, formatted, tc.canonical)
			}
			roundTrip, err := ParseDeepLink(formatted)
			if err != nil {
				t.Fatalf("round-trip ParseDeepLink(%q) failed: %v", formatted, err)
			}
			if roundTrip != tc.want {
				t.Fatalf("round-trip ParseDeepLink(%q) = %+v, want %+v", formatted, roundTrip, tc.want)
			}
		})
	}
}

func TestParseDeepLinkRejectsInvalidURLs(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"https://example.com/note/123",
		"mote://",
		"mote://note",
		"mote://note/",
		"mote://collection/",
		"mote://db/",
		"mote://board/",
		"mote://canvas/",
		"mote://search",
		"mote://search?q=   ",
		"mote://home/extra",
		"mote://graph/extra",
		"mote://unknown/123",
		"mote://note/123?split=maybe",
		"mote://relay",
		"mote://relay/extra?url=https%3A%2F%2Frelay.example.com&code=12345678",
		"mote://relay?url=&code=12345678",
		"mote://relay?url=http%3A%2F%2Frelay.example.com&code=12345678",
		"mote://relay?url=ftp%3A%2F%2Frelay.example.com&code=12345678",
		"mote://relay?url=https%3A%2F%2Fuser%3Apass%40relay.example.com&code=12345678",
		"mote://relay?url=https%3A%2F%2Frelay.example.com%3Ffoo%3D1&code=12345678",
		"mote://relay?url=https%3A%2F%2Frelay.example.com%23frag&code=12345678",
		"mote://relay?url=https%3A%2F%2Frelay.example.com&code=short",
		"mote://relay?url=https%3A%2F%2Frelay.example.com&code=bad%20space123",
		"mote://relay?url=https%3A%2F%2Frelay.example.com&code=bad!char1234",
	}
	for _, raw := range invalid {
		if got, err := ParseDeepLink(raw); err == nil {
			t.Errorf("ParseDeepLink(%q) succeeded with %+v, want error", raw, got)
		}
	}
}
