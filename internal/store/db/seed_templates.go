package db

import "context"

// EnsureBuiltinTemplates is a backward-compatible no-op.
// Templates now live exclusively inside Collections (see Notion-style Collection Templates, #40);
// showcase Collection templates are seeded via noteops.Service.SeedDemoWorkspace instead of cluttering
// fresh workspaces with legacy global system templates.
func (s *SQLStore) EnsureBuiltinTemplates(_ context.Context, _ int64) error {
	return nil
}
