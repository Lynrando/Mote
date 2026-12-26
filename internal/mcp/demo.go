package mcp

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/Lynrando/Mote/internal/service/noteops"
)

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
