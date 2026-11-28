package mcp

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

func (e *Engine) demoToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "seed_demo_workspace",
			Description: "Idempotently populate the workspace with Mote's rich showcase dataset (folders, multi-column/math/Mermaid notes, comments, 4-view Product Roadmap collection, and System Architecture canvas) without deleting user data.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"reset": map[string]any{
						"type":        "boolean",
						"description": "Optional: refresh deterministic demo items back to their pristine showcase state without deleting user data (default false)",
						"default":     false,
					},
				},
			},
		},
	}
}

func (e *Engine) handleDemoToolCall(ctx context.Context, reqID json.RawMessage, name string, rawArgs json.RawMessage) (*RPCResponse, bool) {
	if name != "seed_demo_workspace" {
		return nil, false
	}
	var args noteops.SeedDemoInput
	if len(bytes.TrimSpace(rawArgs)) > 0 && string(bytes.TrimSpace(rawArgs)) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return errorResp(reqID, ErrCodeInvalidParams, err.Error()), true
		}
	}
	res, err := e.ops.SeedDemoWorkspace(ctx, args)
	return toolResp(reqID, res, err), true
}
