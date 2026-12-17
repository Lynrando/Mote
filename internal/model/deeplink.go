package model

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// DeepLinkScheme is the custom URI scheme registered by Mote.
const DeepLinkScheme = "mote"

// DeepLinkKind identifies the canonical destination surface of a mote:// deep link.
type DeepLinkKind string

const (
	DeepLinkNote       DeepLinkKind = "note"
	DeepLinkCollection DeepLinkKind = "collection"
	DeepLinkBoard      DeepLinkKind = "board"
	DeepLinkGraph      DeepLinkKind = "graph"
	DeepLinkSearch     DeepLinkKind = "search"
	DeepLinkHome       DeepLinkKind = "home"
	DeepLinkRelay      DeepLinkKind = "relay"
)

// DeepLinkTarget represents a parsed, validated mote:// deep link destination.
type DeepLinkTarget struct {
	Kind     DeepLinkKind `json:"kind"`
	Ref      string       `json:"ref,omitempty"`
	Block    string       `json:"block,omitempty"`
	Heading  string       `json:"heading,omitempty"`
	View     string       `json:"view,omitempty"`
	Row      string       `json:"row,omitempty"`
	Note     string       `json:"note,omitempty"`
	Query    string       `json:"query,omitempty"`
	Endpoint string       `json:"endpoint,omitempty"`
	Code     string       `json:"code,omitempty"`
	Split    bool         `json:"split,omitempty"`
}

// String formats t into its canonical mote:// URL representation.
func (t DeepLinkTarget) String() string {
	return FormatDeepLink(t)
}

// ParseDeepLink parses and validates a mote:// deep link URL.
//
// Supported URL forms:
//   - mote://note/<ref>[?block=<id>&heading=<h>&split=1]
//   - mote://collection/<ref>[?view=<v>&row=<r>&split=1] (alias mote://db/<ref>...)
//   - mote://board/<ref>[?split=1] (alias mote://canvas/<ref>...)
//   - mote://graph[?note=<ref>]
//   - mote://search?q=<query>
//   - mote://home
//   - mote://relay?url=<endpoint>&code=<code>
func ParseDeepLink(raw string) (DeepLinkTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DeepLinkTarget{}, fmt.Errorf("deep link URL is empty")
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return DeepLinkTarget{}, fmt.Errorf("invalid deep link URL %q: %w", raw, err)
	}
	if !strings.EqualFold(u.Scheme, DeepLinkScheme) {
		return DeepLinkTarget{}, fmt.Errorf("unsupported deep link scheme %q (expected %q)", u.Scheme, DeepLinkScheme)
	}
	if u.Opaque != "" && u.Host == "" {
		return DeepLinkTarget{}, fmt.Errorf("invalid deep link %q (expected mote://<target>)", raw)
	}

	host := strings.ToLower(strings.TrimSpace(u.Host))
	if host == "" {
		return DeepLinkTarget{}, fmt.Errorf("missing deep link target in %q", raw)
	}

	pathRef, err := decodeDeepLinkPathRef(u)
	if err != nil {
		return DeepLinkTarget{}, fmt.Errorf("invalid deep link path in %q: %w", raw, err)
	}

	q := u.Query()
	split, err := parseDeepLinkSplit(q.Get("split"))
	if err != nil {
		return DeepLinkTarget{}, err
	}

	switch host {
	case "note", "notes":
		if pathRef == "" {
			return DeepLinkTarget{}, fmt.Errorf("note deep link requires a note reference (mote://note/<ref>)")
		}
		heading := strings.TrimSpace(q.Get("heading"))
		if heading == "" && u.Fragment != "" {
			heading = strings.TrimSpace(u.Fragment)
		}
		return DeepLinkTarget{
			Kind:    DeepLinkNote,
			Ref:     pathRef,
			Block:   strings.TrimSpace(q.Get("block")),
			Heading: heading,
			Split:   split,
		}, nil

	case "collection", "collections", "db":
		if pathRef == "" {
			return DeepLinkTarget{}, fmt.Errorf("collection deep link requires a collection reference (mote://collection/<ref>)")
		}
		return DeepLinkTarget{
			Kind:  DeepLinkCollection,
			Ref:   pathRef,
			View:  strings.TrimSpace(q.Get("view")),
			Row:   strings.TrimSpace(q.Get("row")),
			Split: split,
		}, nil

	case "board", "boards", "canvas", "whiteboard", "whiteboards":
		if pathRef == "" {
			return DeepLinkTarget{}, fmt.Errorf("board deep link requires a board reference (mote://board/<ref>)")
		}
		return DeepLinkTarget{
			Kind:  DeepLinkBoard,
			Ref:   pathRef,
			Split: split,
		}, nil

	case "graph":
		if pathRef != "" {
			return DeepLinkTarget{}, fmt.Errorf("unexpected path %q in mote://graph deep link (use ?note=<ref>)", pathRef)
		}
		noteRef := strings.TrimSpace(q.Get("note"))
		return DeepLinkTarget{
			Kind:  DeepLinkGraph,
			Ref:   noteRef,
			Note:  noteRef,
			Split: split,
		}, nil

	case "search":
		if pathRef != "" {
			return DeepLinkTarget{}, fmt.Errorf("unexpected path %q in mote://search deep link (use ?q=<query>)", pathRef)
		}
		searchQuery := strings.TrimSpace(q.Get("q"))
		if searchQuery == "" {
			return DeepLinkTarget{}, fmt.Errorf("search deep link requires a non-empty ?q=<query> parameter")
		}
		return DeepLinkTarget{
			Kind:  DeepLinkSearch,
			Query: searchQuery,
			Split: split,
		}, nil

	case "home":
		if pathRef != "" {
			return DeepLinkTarget{}, fmt.Errorf("unexpected path %q in mote://home deep link", pathRef)
		}
		return DeepLinkTarget{
			Kind:  DeepLinkHome,
			Split: split,
		}, nil

	case "relay":
		if pathRef != "" {
			return DeepLinkTarget{}, fmt.Errorf("unexpected path %q in mote://relay deep link", pathRef)
		}
		endpoint, err := validateDeepLinkRelayEndpoint(q.Get("url"))
		if err != nil {
			return DeepLinkTarget{}, err
		}
		code, err := validateDeepLinkRelayCode(q.Get("code"))
		if err != nil {
			return DeepLinkTarget{}, err
		}
		return DeepLinkTarget{
			Kind:     DeepLinkRelay,
			Endpoint: endpoint,
			Code:     code,
		}, nil

	default:
		return DeepLinkTarget{}, fmt.Errorf("unknown deep link target %q", host)
	}
}

// FormatDeepLink formats a DeepLinkTarget into a canonical mote:// URL string.
// Returns "" if target.Kind is unrecognized or missing its required reference/query.
func FormatDeepLink(target DeepLinkTarget) string {
	kind := DeepLinkKind(strings.ToLower(strings.TrimSpace(string(target.Kind))))
	switch kind {
	case "notes":
		kind = DeepLinkNote
	case "db", "collections":
		kind = DeepLinkCollection
	case "canvas", "boards", "whiteboard", "whiteboards":
		kind = DeepLinkBoard
	}

	var (
		base   string
		params [][2]string
	)
	addParam := func(k, v string) {
		v = strings.TrimSpace(v)
		if v != "" {
			params = append(params, [2]string{k, v})
		}
	}

	switch kind {
	case DeepLinkNote:
		ref := strings.TrimSpace(target.Ref)
		if ref == "" {
			return ""
		}
		base = "mote://note/" + url.PathEscape(ref)
		addParam("block", target.Block)
		addParam("heading", target.Heading)
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkCollection:
		ref := strings.TrimSpace(target.Ref)
		if ref == "" {
			return ""
		}
		base = "mote://collection/" + url.PathEscape(ref)
		addParam("view", target.View)
		addParam("row", target.Row)
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkBoard:
		ref := strings.TrimSpace(target.Ref)
		if ref == "" {
			return ""
		}
		base = "mote://board/" + url.PathEscape(ref)
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkGraph:
		base = "mote://graph"
		noteRef := strings.TrimSpace(target.Note)
		if noteRef == "" {
			noteRef = strings.TrimSpace(target.Ref)
		}
		addParam("note", noteRef)
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkSearch:
		q := strings.TrimSpace(target.Query)
		if q == "" {
			return ""
		}
		base = "mote://search"
		addParam("q", q)
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkHome:
		base = "mote://home"
		if target.Split {
			addParam("split", "1")
		}

	case DeepLinkRelay:
		endpoint, err := validateDeepLinkRelayEndpoint(target.Endpoint)
		if err != nil {
			return ""
		}
		code, err := validateDeepLinkRelayCode(target.Code)
		if err != nil {
			return ""
		}
		base = "mote://relay"
		addParam("url", endpoint)
		addParam("code", code)

	default:
		return ""
	}

	if len(params) == 0 {
		return base
	}
	var sb strings.Builder
	sb.WriteString(base)
	sb.WriteByte('?')
	for i, kv := range params {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(url.QueryEscape(kv[0]))
		sb.WriteByte('=')
		sb.WriteString(url.QueryEscape(kv[1]))
	}
	return sb.String()
}

func decodeDeepLinkPathRef(u *url.URL) (string, error) {
	rawPath := u.EscapedPath()
	if rawPath == "" {
		rawPath = u.Path
	}
	rawPath = strings.TrimPrefix(rawPath, "/")
	rawPath = strings.TrimSuffix(rawPath, "/")
	if rawPath == "" {
		return "", nil
	}
	parts := strings.Split(rawPath, "/")
	decoded := make([]string, 0, len(parts))
	for _, p := range parts {
		unesc, err := url.PathUnescape(p)
		if err != nil {
			return "", err
		}
		decoded = append(decoded, unesc)
	}
	return strings.TrimSpace(strings.Join(decoded, "/")), nil
}

func parseDeepLinkSplit(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	default:
		return false, fmt.Errorf("invalid split parameter %q (expected 1 or 0)", raw)
	}
}

func validateDeepLinkRelayEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("relay deep link requires a non-empty ?url=<endpoint> parameter")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid relay endpoint URL %q: %w", raw, err)
	}
	if u.User != nil {
		return "", fmt.Errorf("relay endpoint URL must not include credentials")
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", fmt.Errorf("relay endpoint URL must not include a query string")
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return "", fmt.Errorf("relay endpoint URL must not include a fragment")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return "", fmt.Errorf("relay endpoint URL must include a host")
	}
	switch scheme {
	case "https":
		// Allowed for any non-empty host.
	case "http":
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return "", fmt.Errorf("relay endpoint URL must use https (http is allowed only for loopback hosts)")
		}
	default:
		return "", fmt.Errorf("unsupported relay endpoint scheme %q (expected https)", u.Scheme)
	}
	u.Scheme = scheme
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func validateDeepLinkRelayCode(raw string) (string, error) {
	code := strings.TrimSpace(raw)
	if len(code) < 8 || len(code) > 128 {
		return "", fmt.Errorf("relay pairing code must be between 8 and 128 characters")
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return "", fmt.Errorf("relay pairing code contains invalid character %q", c)
		}
	}
	return code, nil
}
