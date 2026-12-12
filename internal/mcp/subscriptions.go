package mcp

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
)

// DefaultStdioSessionID is the session key used for direct stdio MCP sessions.
const DefaultStdioSessionID = "stdio"

type mcpSessionContextKey struct{}

// WithSessionID attaches an MCP session identifier to ctx so session-scoped methods
// such as resources/subscribe isolate subscriptions per session.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	if strings.TrimSpace(sessionID) == "" {
		return ctx
	}
	return context.WithValue(ctx, mcpSessionContextKey{}, strings.TrimSpace(sessionID))
}

func sessionIDFromContext(ctx context.Context) string {
	if ctx != nil {
		if sid, ok := ctx.Value(mcpSessionContextKey{}).(string); ok && strings.TrimSpace(sid) != "" {
			return sid
		}
	}
	return DefaultStdioSessionID
}

// SubscribeResource subscribes sessionID to change notifications for uri.
func (e *Engine) SubscribeResource(sessionID, uri string) {
	e.SubscribeResourceWithCanonical(context.Background(), sessionID, uri, "")
}

// SubscribeResourceWithCanonical subscribes sessionID to change notifications for uri,
// optionally binding a pre-resolved canonical entity UUID (or resolving via e.ops when available).
func (e *Engine) SubscribeResourceWithCanonical(ctx context.Context, sessionID, uri, canonicalID string) {
	if e == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = DefaultStdioSessionID
	}
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return
	}
	canonicalID = strings.TrimSpace(canonicalID)
	if canonicalID == "" {
		canonicalID = resolveCanonicalIDForURI(ctx, e.ops, uri)
	}

	e.subMu.Lock()
	if e.subs == nil {
		e.subs = make(map[string]map[string]string)
	}
	set := e.subs[sessionID]
	if set == nil {
		set = make(map[string]string)
		e.subs[sessionID] = set
	}
	set[uri] = canonicalID
	e.subMu.Unlock()
}

// UnsubscribeResource removes uri from sessionID's resource subscriptions.
func (e *Engine) UnsubscribeResource(sessionID, uri string) {
	if e == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = DefaultStdioSessionID
	}
	uri = strings.TrimSpace(uri)
	e.subMu.Lock()
	if set, ok := e.subs[sessionID]; ok {
		delete(set, uri)
		if len(set) == 0 {
			delete(e.subs, sessionID)
		}
	}
	e.subMu.Unlock()
}

// UnsubscribeSession removes all resource subscriptions associated with sessionID.
func (e *Engine) UnsubscribeSession(sessionID string) {
	if e == nil {
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	e.subMu.Lock()
	delete(e.subs, sessionID)
	e.subMu.Unlock()
}

// SubscribedURIs returns a sorted snapshot of URIs currently subscribed by sessionID.
func (e *Engine) SubscribedURIs(sessionID string) []string {
	if e == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = DefaultStdioSessionID
	}
	e.subMu.RLock()
	set := e.subs[sessionID]
	if len(set) == 0 {
		e.subMu.RUnlock()
		return nil
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	e.subMu.RUnlock()
	sort.Strings(out)
	return out
}

// ActiveSubscriptionSessions returns the number of MCP sessions currently holding at least one subscription.
func (e *Engine) ActiveSubscriptionSessions() int {
	if e == nil {
		return 0
	}
	e.subMu.RLock()
	n := len(e.subs)
	e.subMu.RUnlock()
	return n
}

func (e *Engine) handleResourcesSubscribe(ctx context.Context, req RPCRequest) *RPCResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return errorResp(req.ID, ErrCodeInvalidParams, "uri is required")
	}
	uri := strings.TrimSpace(params.URI)
	if !strings.HasPrefix(strings.ToLower(uri), "mote://") {
		return errorResp(req.ID, ErrCodeInvalidParams, "unsupported resource URI scheme (expected mote://)")
	}
	e.SubscribeResourceWithCanonical(ctx, sessionIDFromContext(ctx), uri, "")
	return okResp(req.ID, map[string]any{})
}

func (e *Engine) handleResourcesUnsubscribe(ctx context.Context, req RPCRequest) *RPCResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
		return errorResp(req.ID, ErrCodeInvalidParams, "uri is required")
	}
	e.UnsubscribeResource(sessionIDFromContext(ctx), strings.TrimSpace(params.URI))
	return okResp(req.ID, map[string]any{})
}

// MatchingSubscribedURIs returns all URIs subscribed by sessionID that are affected by ev.
func (e *Engine) MatchingSubscribedURIs(ctx context.Context, sessionID string, ev model.ChangeEvent) []string {
	if e == nil {
		return nil
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		sessionID = DefaultStdioSessionID
	}
	e.subMu.RLock()
	set := e.subs[sessionID]
	if len(set) == 0 {
		e.subMu.RUnlock()
		return nil
	}
	snap := make(map[string]string, len(set))
	for u, cid := range set {
		snap[u] = cid
	}
	e.subMu.RUnlock()

	matched, newlyResolved := matchEventToResolvedURIsInternal(ctx, e.ops, snap, ev)
	if len(newlyResolved) > 0 {
		e.subMu.Lock()
		if curSet, ok := e.subs[sessionID]; ok {
			for u, cid := range newlyResolved {
				if existing, still := curSet[u]; still && existing == "" {
					curSet[u] = cid
				}
			}
		}
		e.subMu.Unlock()
	}
	return matched
}

// MatchEventToURIs returns the subset of subscribed uris affected by ev.
// Works both in-process (with optional ops for short-prefix/title resolution) and over HTTP SSE (ops == nil).
func MatchEventToURIs(ctx context.Context, ops *noteops.Service, uris []string, ev model.ChangeEvent) []string {
	if len(uris) == 0 {
		return nil
	}
	ent := strings.ToLower(strings.TrimSpace(ev.Entity))
	act := strings.ToLower(strings.TrimSpace(ev.Action))

	var matched []string
	for _, uri := range uris {
		ok, _ := resourceURIAffectedByEventWithCanonical(ctx, ops, uri, "", ent, act, ev.ID)
		if ok {
			matched = append(matched, uri)
		}
	}
	return matched
}

// MatchEventToResolvedURIs matches ev against a map of subscribedURI -> optional resolved canonical entity UUID.
func MatchEventToResolvedURIs(ctx context.Context, ops *noteops.Service, resolved map[string]string, ev model.ChangeEvent) []string {
	matched, _ := matchEventToResolvedURIsInternal(ctx, ops, resolved, ev)
	return matched
}

func matchEventToResolvedURIsInternal(
	ctx context.Context,
	ops *noteops.Service,
	resolved map[string]string,
	ev model.ChangeEvent,
) (matched []string, newlyResolved map[string]string) {
	if len(resolved) == 0 {
		return nil, nil
	}
	uris := make([]string, 0, len(resolved))
	for u := range resolved {
		uris = append(uris, u)
	}
	sort.Strings(uris)

	ent := strings.ToLower(strings.TrimSpace(ev.Entity))
	act := strings.ToLower(strings.TrimSpace(ev.Action))

	for _, uri := range uris {
		cid := resolved[uri]
		ok, learnedID := resourceURIAffectedByEventWithCanonical(ctx, ops, uri, cid, ent, act, ev.ID)
		if cid == "" && learnedID != "" {
			if newlyResolved == nil {
				newlyResolved = make(map[string]string)
			}
			newlyResolved[uri] = learnedID
		}
		if ok {
			matched = append(matched, uri)
		}
	}
	return matched, newlyResolved
}

func resolveCanonicalIDForURI(ctx context.Context, ops *noteops.Service, uri string) string {
	if rawRef, ok := extractNoteRefFromURI(uri); ok {
		if isCanonicalUUID(rawRef) {
			return strings.ToLower(rawRef)
		}
		if ops != nil {
			if n, err := ops.GetNoteByRefOrTitle(ctx, rawRef); err == nil && n != nil {
				return n.ID
			}
		}
		return ""
	}
	if rawRef, ok := extractCollectionRefFromURI(uri); ok {
		if isCanonicalUUID(rawRef) {
			return strings.ToLower(rawRef)
		}
		if ops != nil {
			if col, err := ops.GetCollection(ctx, rawRef); err == nil && col != nil {
				return col.ID
			}
		}
		return ""
	}
	if rawRef, ok := extractWhiteboardRefFromURI(uri); ok {
		if isCanonicalUUID(rawRef) {
			return strings.ToLower(rawRef)
		}
		if ops != nil {
			if wb, err := ops.GetWhiteboard(ctx, rawRef); err == nil && wb != nil {
				return wb.ID
			}
		}
		return ""
	}
	return ""
}

func extractNoteRefFromURI(uri string) (string, bool) {
	trimmed := strings.TrimSpace(uri)
	if trimmed == "mote://notes/recent" {
		return "", false
	}
	var rawRef string
	switch {
	case strings.HasPrefix(trimmed, "mote://notes/"):
		rawRef = strings.TrimPrefix(trimmed, "mote://notes/")
	case strings.HasPrefix(trimmed, "mote://note/"):
		rawRef = strings.TrimPrefix(trimmed, "mote://note/")
	default:
		return "", false
	}
	if dec, err := url.PathUnescape(rawRef); err == nil {
		rawRef = dec
	}
	rawRef = strings.TrimSpace(rawRef)
	if rawRef == "" {
		return "", false
	}
	return rawRef, true
}

func extractCollectionRefFromURI(uri string) (string, bool) {
	trimmed := strings.TrimSpace(uri)
	for _, pfx := range []string{"mote://collections/", "mote://collection/", "mote://db/"} {
		if strings.HasPrefix(trimmed, pfx) {
			rawRef := strings.TrimPrefix(trimmed, pfx)
			if dec, err := url.PathUnescape(rawRef); err == nil {
				rawRef = dec
			}
			rawRef = strings.TrimSpace(rawRef)
			if rawRef == "" {
				return "", false
			}
			return rawRef, true
		}
	}
	return "", false
}

func extractWhiteboardRefFromURI(uri string) (string, bool) {
	trimmed := strings.TrimSpace(uri)
	for _, pfx := range []string{"mote://whiteboards/", "mote://board/", "mote://canvas/"} {
		if strings.HasPrefix(trimmed, pfx) {
			rawRef := strings.TrimPrefix(trimmed, pfx)
			if dec, err := url.PathUnescape(rawRef); err == nil {
				rawRef = dec
			}
			rawRef = strings.TrimSpace(rawRef)
			if rawRef == "" {
				return "", false
			}
			return rawRef, true
		}
	}
	return "", false
}

func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
			if !isHex {
				return false
			}
		}
	}
	return true
}

func resourceURIAffectedByEventWithCanonical(
	ctx context.Context,
	ops *noteops.Service,
	uri, canonicalID, ent, act, evID string,
) (matched bool, learnedCanonicalID string) {
	if ent == "workspace" && (act == "resync" || act == "sync" || strings.HasPrefix(evID, "sync")) {
		return true, ""
	}

	trimmed := strings.TrimSpace(uri)
	switch {
	case trimmed == "mote://notes/recent":
		return ent == "note" || ent == "property_value", ""

	case trimmed == "mote://folders":
		return ent == "folder" || ent == "note", ""

	case trimmed == "mote://tags":
		return (ent == "property" && evID == model.SysPropTagsID) || ent == "property_value" || ent == "note", ""

	case trimmed == "mote://collections":
		return ent == "database" || ent == "property" || ent == "view" || ent == "note", ""

	case trimmed == "mote://whiteboards":
		return ent == "whiteboard", ""
	}

	if rawRef, ok := extractNoteRefFromURI(trimmed); ok {
		var evNoteID string
		switch ent {
		case "note", "comment":
			evNoteID = evID
		case "property_value":
			evNoteID = strings.SplitN(evID, ":", 2)[0]
		default:
			return false, ""
		}
		if evNoteID == "" {
			return false, ""
		}
		if canonicalID != "" {
			return strings.EqualFold(evNoteID, canonicalID), ""
		}
		if ops != nil {
			if n, err := ops.GetNoteByRefOrTitle(ctx, rawRef); err == nil && n != nil {
				return strings.EqualFold(n.ID, evNoteID), n.ID
			}
		}
		if strings.EqualFold(evNoteID, rawRef) || strings.HasPrefix(strings.ToLower(evNoteID), strings.ToLower(rawRef)) {
			return true, evNoteID
		}
		return false, ""
	}

	if rawRef, ok := extractCollectionRefFromURI(trimmed); ok {
		switch ent {
		case "database":
			if canonicalID != "" {
				return strings.EqualFold(evID, canonicalID), ""
			}
			if ops != nil {
				if col, err := ops.GetCollection(ctx, rawRef); err == nil && col != nil {
					return strings.EqualFold(col.ID, evID), col.ID
				}
			}
			if strings.EqualFold(evID, rawRef) || strings.HasPrefix(strings.ToLower(evID), strings.ToLower(rawRef)) {
				return true, evID
			}
			return false, ""
		case "property", "property_value", "view", "note":
			return true, ""
		default:
			return false, ""
		}
	}

	if rawRef, ok := extractWhiteboardRefFromURI(trimmed); ok {
		if ent != "whiteboard" {
			return false, ""
		}
		if canonicalID != "" {
			return strings.EqualFold(evID, canonicalID), ""
		}
		if ops != nil {
			if wb, err := ops.GetWhiteboard(ctx, rawRef); err == nil && wb != nil {
				return strings.EqualFold(wb.ID, evID), wb.ID
			}
		}
		if strings.EqualFold(evID, rawRef) || strings.HasPrefix(strings.ToLower(evID), strings.ToLower(rawRef)) {
			return true, evID
		}
		return false, ""
	}

	return false, ""
}

type resourceUpdatedParams struct {
	URI string `json:"uri"`
}

type resourceUpdatedNotification struct {
	JSONRPC string                `json:"jsonrpc"`
	Method  string                `json:"method"`
	Params  resourceUpdatedParams `json:"params"`
}

func buildResourceUpdatedNotification(uri string) ([]byte, error) {
	return json.Marshal(resourceUpdatedNotification{
		JSONRPC: "2.0",
		Method:  "notifications/resources/updated",
		Params:  resourceUpdatedParams{URI: uri},
	})
}
