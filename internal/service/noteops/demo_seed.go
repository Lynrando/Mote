package noteops

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/store/db"
)

// Deterministic valid lowercase UUIDv7 identifiers for Mote's Demo Workspace entities.
// Using distinct bits in segment 3 (7xxx) ensures every ShortID prefix is unambiguous.
const (
	DemoFolderShowcaseID = "01950000-0000-7101-8000-000000000101"
	DemoFolderSpecsID    = "01950000-0000-7102-8000-000000000102"

	DemoCollectionRoadmapID = "01950000-0000-7201-8000-000000000201"

	demoPropStatusID      = "01950000-0000-7211-8000-000000000211"
	demoPropPriorityID    = "01950000-0000-7212-8000-000000000212"
	demoPropAreaID        = "01950000-0000-7213-8000-000000000213"
	demoPropTargetDateID  = "01950000-0000-7214-8000-000000000214"
	demoPropShippedID     = "01950000-0000-7215-8000-000000000215"
	demoPropLeadID        = "01950000-0000-7216-8000-000000000216"
	demoPropSpecURLID     = "01950000-0000-7217-8000-000000000217"
	demoPropEffortID      = "01950000-0000-7218-8000-000000000218"
	demoPropLastUpdatedID = "01950000-0000-7219-8000-000000000219"

	demoViewAllSpecsID     = "01950000-0000-7221-8000-000000000221"
	demoViewByStatusID     = "01950000-0000-7222-8000-000000000222"
	demoViewFeatureCardsID = "01950000-0000-7223-8000-000000000223"
	demoViewActiveSprintID = "01950000-0000-7224-8000-000000000224"

	demoRecordBlockEditorID = "01950000-0000-7231-8000-000000000231"
	demoRecordCollectionsID = "01950000-0000-7232-8000-000000000232"
	demoRecordCanvasID      = "01950000-0000-7233-8000-000000000233"
	demoRecordCommentsID    = "01950000-0000-7234-8000-000000000234"
	demoRecordAutomationID  = "01950000-0000-7235-8000-000000000235"
	demoRecordSnapshotID    = "01950000-0000-7236-8000-000000000236"

	DemoTemplateFeatureSpecID = "01950000-0000-7241-8000-000000000241"
	DemoTemplateBugReportID   = "01950000-0000-7242-8000-000000000242"

	DemoWhiteboardArchID  = "01950000-0000-7301-8000-000000000301"
	DemoWhiteboardEmbedID = "01950000-0000-7302-8000-000000000302"

	DemoNoteWelcomeID       = "01950000-0000-7401-8000-000000000401"
	DemoNoteRenderingSpecID = "01950000-0000-7402-8000-000000000402"
	DemoNoteAutomationID    = "01950000-0000-7403-8000-000000000403"
	DemoNoteCanvasDesignID  = "01950000-0000-7404-8000-000000000404"

	DemoCommentPageID     = "01950000-0000-7501-8000-000000000501"
	DemoCommentInlineID   = "01950000-0000-7502-8000-000000000502"
	DemoCommentResolvedID = "01950000-0000-7503-8000-000000000503"
)

// SeedDemoInput configures SeedDemoWorkspace.
// Reset=false (the default) is strictly non-destructive and idempotent: existing active demo entities
// are preserved as-is, and only missing or trashed demo entities are populated.
// Reset=true refreshes only the deterministic demo entities to their pristine showcase state without touching user data.
type SeedDemoInput struct {
	Reset bool `json:"reset,omitempty"`
}

// SeedDemoResult summarizes the outcome of SeedDemoWorkspace.
type SeedDemoResult struct {
	AlreadySeeded    bool   `json:"already_seeded"`
	FolderID         string `json:"folder_id"`
	CollectionID     string `json:"collection_id"`
	WhiteboardID     string `json:"whiteboard_id"`
	PrimaryNoteID    string `json:"primary_note_id"`
	NotesCreated     int    `json:"notes_created"`
	RecordsCreated   int    `json:"records_created"`
	CommentsCreated  int    `json:"comments_created"`
	ViewsCreated     int    `json:"views_created"`
	TemplatesCreated int    `json:"templates_created,omitempty"`
	ElementsCreated  int    `json:"elements_created"`
}

func demoFloatPtr(v float64) *float64 { return &v }
func demoStrPtr(v string) *string     { return &v }
func demoBoolPtr(v bool) *bool        { return &v }

// SeedDemoWorkspace idempotently populates the workspace with Mote's interconnected showcase dataset:
//   - Folders: "Mote Showcase" (✨) and "Mote Showcase/Engineering Specs" (📐)
//   - Collection: "Product Roadmap" (9 rich properties, 4 custom views, 6 interconnected records)
//   - Canvas: "System Architecture" (pinned standalone canvas with shapes, curved connectors, sticky note, live NoteCard, and SVG preview) + embedded layout canvas
//   - Notes: "Welcome to Mote" (pinned primary showcase note with multi-columns, toggle heading, Mermaid, inline & block LaTeX math, GFM table, embedded Collection, and 3 comment threads) + 3 interconnected engineering/design notes.
func (s *Service) SeedDemoWorkspace(ctx context.Context, in SeedDemoInput) (*SeedDemoResult, error) {
	if in.Reset {
		if err := s.purgeDemoEntitiesForReset(ctx); err != nil {
			return nil, err
		}
	}

	res := &SeedDemoResult{
		FolderID:      DemoFolderShowcaseID,
		CollectionID:  DemoCollectionRoadmapID,
		WhiteboardID:  DemoWhiteboardArchID,
		PrimaryNoteID: DemoNoteWelcomeID,
	}
	mutated := false

	// 1. Ensure Demo Folders ("Mote Showcase" and "Mote Showcase/Engineering Specs")
	createdFolder1, err := s.ensureDemoFolder(ctx, DemoFolderShowcaseID, "Mote Showcase", "✨", nil)
	if err != nil {
		return nil, err
	}
	if createdFolder1 {
		mutated = true
	}
	showcaseParent := DemoFolderShowcaseID
	createdFolder2, err := s.ensureDemoFolder(ctx, DemoFolderSpecsID, "Engineering Specs", "📐", &showcaseParent)
	if err != nil {
		return nil, err
	}
	if createdFolder2 {
		mutated = true
	}

	// 2. Ensure "Product Roadmap" Collection, 9 Properties, and 4 Custom Views
	colMutated, viewsCreated, err := s.ensureDemoCollectionAndViews(ctx)
	if err != nil {
		return nil, err
	}
	if colMutated || viewsCreated > 0 {
		mutated = true
	}
	res.ViewsCreated += viewsCreated

	// 2b. Ensure Notion-style Collection Templates on "Product Roadmap" ("Feature Spec" [default] & "Bug Report")
	tplsCreated, err := s.ensureDemoRoadmapTemplates(ctx)
	if err != nil {
		return nil, err
	}
	if tplsCreated > 0 {
		res.TemplatesCreated += tplsCreated
		mutated = true
	}

	// 3. Ensure Embedded Canvas ("Shell & Surface Layout") used inside "Spatial Canvas & Design System"
	embedCreated, err := s.ensureDemoEmbeddedWhiteboard(ctx)
	if err != nil {
		return nil, err
	}
	if embedCreated > 0 {
		mutated = true
	}

	// 4. Ensure 3 Supporting Showcase Notes (created before "Welcome to Mote" & Canvas so NoteLinks and NoteCard resolve immediately)
	if created, err := s.ensureDemoRenderingSpecNote(ctx); err != nil {
		return nil, err
	} else if created {
		res.NotesCreated++
		mutated = true
	}

	if created, err := s.ensureDemoAutomationGuideNote(ctx); err != nil {
		return nil, err
	} else if created {
		res.NotesCreated++
		mutated = true
	}

	if created, err := s.ensureDemoCanvasDesignNote(ctx); err != nil {
		return nil, err
	} else if created {
		res.NotesCreated++
		mutated = true
	}

	// 5. Ensure Standalone Pinned "System Architecture" Canvas (attaches live NoteCard to "Rendering & Math Spec")
	archElems, err := s.ensureDemoArchitectureWhiteboard(ctx)
	if err != nil {
		return nil, err
	}
	if archElems > 0 {
		res.ElementsCreated += archElems
		mutated = true
	}

	// 6. Ensure Primary Pinned Note ("Welcome to Mote") with Multi-Columns, Toggle Heading, Mermaid, Math, Table & Embedded Collection
	if created, err := s.ensureDemoWelcomeNote(ctx); err != nil {
		return nil, err
	} else if created {
		res.NotesCreated++
		mutated = true
	}

	// 7. Ensure 6 Interconnected Collection Records in "Product Roadmap"
	recsCreated, err := s.ensureDemoRoadmapRecords(ctx)
	if err != nil {
		return nil, err
	}
	if recsCreated > 0 {
		res.RecordsCreated += recsCreated
		mutated = true
	}

	// Sync any pending wikilinks across all demo notes & records so Backlinks / Outlinks are 100% populated.
	if mutated {
		for _, targetID := range []string{
			DemoNoteWelcomeID,
			DemoNoteRenderingSpecID,
			DemoNoteAutomationID,
			DemoNoteCanvasDesignID,
		} {
			_, _ = s.ResolvePendingLinksForNote(ctx, targetID)
		}
	}

	// 8. Ensure 3 Notion Comment Threads on "Welcome to Mote" (1 page open, 1 inline open + reply, 1 resolved)
	commentsCreated, err := s.ensureDemoWelcomeComments(ctx)
	if err != nil {
		return nil, err
	}
	if commentsCreated > 0 {
		res.CommentsCreated += commentsCreated
		mutated = true
	}

	res.AlreadySeeded = !mutated
	return res, nil
}

func (s *Service) purgeDemoEntitiesForReset(ctx context.Context) error {
	demoNoteAndRecordIDs := []string{
		DemoNoteWelcomeID,
		DemoNoteRenderingSpecID,
		DemoNoteAutomationID,
		DemoNoteCanvasDesignID,
		demoRecordBlockEditorID,
		demoRecordCollectionsID,
		demoRecordCanvasID,
		demoRecordCommentsID,
		demoRecordAutomationID,
		demoRecordSnapshotID,
	}

	// Remove demo comment threads (and any comment threads attached to demo notes) cleanly.
	if err := s.store.WithTx(ctx, func(tx db.Tx) error {
		for _, cid := range []string{DemoCommentPageID, DemoCommentInlineID, DemoCommentResolvedID} {
			_ = tx.DeleteCommentThreadRow(ctx, cid)
		}
		for _, nid := range demoNoteAndRecordIDs {
			threads, err := tx.ListCommentThreadsByNote(ctx, nid, true)
			if err != nil {
				continue
			}
			for _, th := range threads {
				_ = tx.DeleteCommentThreadRow(ctx, th.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}

	for _, nid := range demoNoteAndRecordIDs {
		if existing, err := s.store.GetNote(ctx, nid); err == nil && existing != nil {
			_, _ = s.DeleteNote(ctx, nid, true)
		}
	}

	if existingCol, err := s.store.GetDatabase(ctx, DemoCollectionRoadmapID); err == nil && existingCol != nil {
		_, _ = s.DeleteCollection(ctx, DemoCollectionRoadmapID, true)
	}
	_ = s.store.WithTx(ctx, func(tx db.Tx) error {
		_ = tx.DeleteTemplateRow(ctx, DemoTemplateFeatureSpecID)
		_ = tx.DeleteTemplateRow(ctx, DemoTemplateBugReportID)
		return nil
	})

	for _, wid := range []string{DemoWhiteboardArchID, DemoWhiteboardEmbedID} {
		if existingWB, err := s.store.GetWhiteboard(ctx, wid); err == nil && existingWB != nil {
			_, _ = s.DeleteWhiteboard(ctx, wid, true)
		}
	}
	return nil
}

func (s *Service) ensureDemoFolder(ctx context.Context, id, name, icon string, parentID *string) (bool, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return false, err
	}
	if existing, ok := ws.folderByID[id]; ok {
		if existing.DeletedAt == nil {
			return false, nil
		}
		if _, err := s.RestoreFolder(ctx, id); err != nil {
			return false, err
		}
		_, err := s.UpdateFolder(ctx, id, UpdateFolderInput{
			Name:        demoStrPtr(name),
			Icon:        demoStrPtr(icon),
			ParentID:    parentID,
			MoveToRoot:  parentID == nil,
			SetParent:   parentID != nil,
			HasParentID: true,
		})
		return true, err
	}

	_, err = s.CreateFolder(ctx, CreateFolderInput{
		ID:       id,
		Name:     name,
		Icon:     icon,
		ParentID: parentID,
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) ensureDemoCollectionAndViews(ctx context.Context) (bool, int, error) {
	ws, err := s.loadWorkspace(ctx)
	if err != nil {
		return false, 0, err
	}

	mutated := false
	viewsCreated := 0

	existingCol, hasCol := ws.dbByID[DemoCollectionRoadmapID]
	if !hasCol {
		contentEnabled := true
		createdCol, err := s.CreateCollection(ctx, CreateCollectionInput{
			ID:             DemoCollectionRoadmapID,
			Name:           "Product Roadmap",
			Icon:           "🗺️",
			Description:    "Engineering milestones across the native GPU editor, multi-view collections, vector canvas, and CLI/MCP automation.",
			RecordLayout:   model.RecordLayoutRightDetails,
			ContentEnabled: &contentEnabled,
			Template:       "blank",
		})
		if err != nil {
			return false, 0, err
		}
		// Disable duplicate system "Edited" column by default since we define a dedicated "Last Updated" property.
		sysProps := model.CollectionSystemProps{
			Content:      true,
			Edited:       false,
			Created:      false,
			RecordLayout: model.RecordLayoutRightDetails,
		}
		sysJSON := model.EncodeCollectionSystemProps(sysProps)
		if _, err := s.UpdateCollection(ctx, DemoCollectionRoadmapID, UpdateDatabaseInput{
			SystemPropsJSON: &sysJSON,
		}); err != nil {
			return false, 0, err
		}
		// Remove the auto-created blank starter view so we cleanly install our 4 deterministic custom views.
		for _, v := range createdCol.Views {
			if v.ID != demoViewAllSpecsID {
				_ = s.DeleteView(ctx, v.ID, true)
			}
		}
		mutated = true
	} else if existingCol.DeletedAt != nil {
		if _, err := s.RestoreCollection(ctx, DemoCollectionRoadmapID); err != nil {
			return false, 0, err
		}
		mutated = true
	}

	// Reload workspace snapshot to check existing properties and views on the collection.
	ws, err = s.loadWorkspace(ctx)
	if err != nil {
		return false, 0, err
	}
	propByID := make(map[string]model.PropertyDefinition, len(ws.propDefs))
	for _, p := range ws.propDefs {
		propByID[p.ID] = p
	}

	propSpecs := []CreateCollectionPropertyInput{
		{
			ID:         demoPropStatusID,
			Name:       "Status",
			Type:       model.PropTypeStatus,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a0",
			Options: []CollectionPropertyOption{
				{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
				{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
				{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
			},
		},
		{
			ID:         demoPropPriorityID,
			Name:       "Priority",
			Type:       model.PropTypeSelect,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a1",
			Options: []CollectionPropertyOption{
				{ID: "opt_p0", Label: "P0", Color: "red"},
				{ID: "opt_p1", Label: "P1", Color: "orange"},
				{ID: "opt_p2", Label: "P2", Color: "blue"},
			},
		},
		{
			ID:         demoPropAreaID,
			Name:       "Area",
			Type:       model.PropTypeMultiSelect,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a2",
			Options: []CollectionPropertyOption{
				{ID: "opt_area_editor", Label: "Editor", Color: "blue"},
				{ID: "opt_area_collections", Label: "Collections", Color: "purple"},
				{ID: "opt_area_canvas", Label: "Canvas", Color: "green"},
				{ID: "opt_area_climcp", Label: "CLI & MCP", Color: "amber"},
				{ID: "opt_area_design", Label: "Design", Color: "rose"},
			},
		},
		{
			ID:         demoPropTargetDateID,
			Name:       "Target Date",
			Type:       model.PropTypeDate,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a3",
		},
		{
			ID:         demoPropShippedID,
			Name:       "Shipped",
			Type:       model.PropTypeCheckbox,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a4",
		},
		{
			ID:         demoPropLeadID,
			Name:       "Lead",
			Type:       model.PropTypeEmail,
			Visibility: model.PropVisibilityHideWhenEmpty,
			SortOrder:  "a5",
		},
		{
			ID:         demoPropSpecURLID,
			Name:       "Spec URL",
			Type:       model.PropTypeURL,
			Visibility: model.PropVisibilityHideWhenEmpty,
			SortOrder:  "a6",
		},
		{
			ID:         demoPropEffortID,
			Name:       "Effort (pts)",
			Type:       model.PropTypeNumber,
			Visibility: model.PropVisibilityAlwaysShow,
			SortOrder:  "a7",
		},
		{
			ID:         demoPropLastUpdatedID,
			Name:       "Last Updated",
			Type:       model.PropTypeUpdatedTime,
			Visibility: model.PropVisibilityAlwaysHide,
			SortOrder:  "a8",
		},
	}

	for _, ps := range propSpecs {
		if existingProp, ok := propByID[ps.ID]; ok {
			if existingProp.DeletedAt == nil {
				continue
			}
			_ = s.DeleteProperty(ctx, ps.ID, true)
		}
		if _, err := s.CreateCollectionProperty(ctx, DemoCollectionRoadmapID, ps); err != nil {
			return false, 0, err
		}
		mutated = true
	}

	// Ensure 4 Custom Views on Product Roadmap
	ws, err = s.loadWorkspace(ctx)
	if err != nil {
		return false, 0, err
	}
	viewByID := make(map[string]model.View, len(ws.views))
	for _, v := range ws.views {
		viewByID[v.ID] = v
	}

	tableVis := []string{"Status", "Priority", "Area", "Target Date", "Effort (pts)", "Shipped"}
	boardVis := []string{"Priority", "Area", "Target Date", "Effort (pts)"}
	galleryVis := []string{"Status", "Priority", "Area", "Target Date"}
	listVis := []string{"Status", "Priority", "Area", "Target Date", "Effort (pts)"}

	viewSpecs := []CreateCollectionViewInput{
		{
			ID:           demoViewAllSpecsID,
			Name:         "All Specs",
			ViewType:     "table",
			VisibleProps: &tableVis,
			Sorts: []CollectionViewSortRule{
				{PropID: "Priority", Dir: "asc"},
			},
			SortOrder: "a0",
		},
		{
			ID:           demoViewByStatusID,
			Name:         "By Status",
			ViewType:     "board",
			GroupBy:      "Status",
			VisibleProps: &boardVis,
			SortOrder:    "a1",
		},
		{
			ID:           demoViewFeatureCardsID,
			Name:         "Feature Cards",
			ViewType:     "gallery",
			VisibleProps: &galleryVis,
			SortOrder:    "a2",
		},
		{
			ID:          demoViewActiveSprintID,
			Name:        "Active Sprint",
			ViewType:    "list",
			FilterMatch: "and",
			Filters: []CollectionViewFilterRule{
				{ID: "fr_demo_unshipped", PropID: "Shipped", Op: "unchecked"},
			},
			Sorts: []CollectionViewSortRule{
				{PropID: "Target Date", Dir: "asc"},
			},
			VisibleProps: &listVis,
			SortOrder:    "a3",
		},
	}

	for _, vs := range viewSpecs {
		if existingView, ok := viewByID[vs.ID]; ok {
			if existingView.DeletedAt == nil {
				continue
			}
			_ = s.DeleteView(ctx, vs.ID, true)
		}
		if _, err := s.CreateCollectionView(ctx, DemoCollectionRoadmapID, vs); err != nil {
			return false, 0, err
		}
		viewsCreated++
		mutated = true
	}

	return mutated, viewsCreated, nil
}

func (s *Service) prepareDemoNoteSlot(ctx context.Context, noteID string) (alreadyActive bool, err error) {
	existing, err := s.store.GetNote(ctx, noteID)
	if err != nil {
		return false, err
	}
	if existing != nil {
		if existing.DeletedAt == nil {
			return true, nil
		}
		if _, err := s.DeleteNote(ctx, noteID, true); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (s *Service) ensureDemoRenderingSpecNote(ctx context.Context) (bool, error) {
	active, err := s.prepareDemoNoteSlot(ctx, DemoNoteRenderingSpecID)
	if err != nil || active {
		return false, err
	}

	specsFolder := DemoFolderSpecsID
	if _, err := s.CreateNote(ctx, CreateNoteInput{
		ID:       DemoNoteRenderingSpecID,
		Title:    "Rendering & Math Spec",
		FolderID: &specsFolder,
		Tags:     []string{"architecture", "rendering", "math"},
	}); err != nil {
		return false, err
	}

	goSnippet := `package render

import "time"

const TargetFrameBudget = 8333 * time.Microsecond // 120Hz Metal / OpenGL

func WithinFrameBudget(layout, paint time.Duration) bool {
	return (layout + paint) <= TargetFrameBudget
}`

	_, err = s.InsertNoteBlocks(ctx, DemoNoteRenderingSpecID, InsertBlocksInput{
		Position: "start",
		Blocks: []BlockSpecInput{
			{
				Type:     "paragraph",
				Markdown: "Companion specification to [[Welcome to Mote]] and [[Spatial Canvas & Design System]], detailing how Mote renders crisp 2x Retina typography, vector equations, and syntax-highlighted code without a browser engine.",
			},
			{
				Type:     "callout",
				Variant:  "info",
				Emoji:    "⚡",
				Markdown: "**Zero background box on math:** Both inline `$...$` and display `$$...$$` equations rasterize directly against the live document surface at native HiDPI scale.",
			},
			{
				Type:  "heading",
				Level: 2,
				Text:  "Continuous & Normalized Transforms",
			},
			{
				Type:     "paragraph",
				Markdown: "Signal projection and attention normalization execute deterministically with bounded numerical error $\\epsilon \\le 10^{-7}$ across glyph runs:",
			},
			{
				Type:  "blockMath",
				Latex: `\hat{f}(\xi) = \int_{-\infty}^{\infty} f(x)\, e^{-2\pi i x \xi}\, dx`,
			},
			{
				Type:  "blockMath",
				Latex: `\sigma(z)_i = \frac{e^{z_i}}{\sum_{j=1}^{K} e^{z_j}}`,
			},
			{
				Type:  "toggleHeading",
				Level: 2,
				Open:  demoBoolPtr(true),
				Title: "120fps Frame Budget & Layout Pipeline",
				Children: []BlockSpecInput{
					{
						Type:     "paragraph",
						Markdown: "Every keystroke mutates the in-memory `DocumentAST` and schedules a single GPU frame. Headless agents inspect and mutate the exact same block tree via [[MCP & CLI Automation Guide]].",
					},
					{
						Type:     "codeBlock",
						Language: "go",
						Code:     goSnippet,
					},
				},
			},
		},
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) ensureDemoAutomationGuideNote(ctx context.Context) (bool, error) {
	active, err := s.prepareDemoNoteSlot(ctx, DemoNoteAutomationID)
	if err != nil || active {
		return false, err
	}

	specsFolder := DemoFolderSpecsID
	if _, err := s.CreateNote(ctx, CreateNoteInput{
		ID:       DemoNoteAutomationID,
		Title:    "MCP & CLI Automation Guide",
		FolderID: &specsFolder,
		Tags:     []string{"cli", "mcp", "automation"},
	}); err != nil {
		return false, err
	}

	cliRecipes := `# Inspect the Product Roadmap collection and filter active sprint items
mote collection show "Product Roadmap"
mote collection row ls "Product Roadmap" --view "Active Sprint"

# Append structured blocks or inline comments to any note
mote block ls "Welcome to Mote"
mote comment ls "Welcome to Mote" --status open

# Inspect or export the System Architecture canvas as standalone SVG
mote board element ls "System Architecture"
mote board svg "System Architecture" --out architecture.svg`

	mcpConfig := `{
  "mcpServers": {
    "mote": {
      "command": "mote",
      "args": ["mcp"]
    }
  }
}`

	_, err = s.InsertNoteBlocks(ctx, DemoNoteAutomationID, InsertBlocksInput{
		Position: "start",
		Blocks: []BlockSpecInput{
			{
				Type:     "paragraph",
				Markdown: "Reference guide linked from [[Welcome to Mote]] and [[Rendering & Math Spec]]. Every desktop action in Mote has 1:1 parity across the `mote` CLI and Model Context Protocol (`mote mcp`).",
			},
			{
				Type:     "callout",
				Variant:  "tip",
				Emoji:    "🤖",
				Markdown: "**Auto-direct transport:** When Mote desktop is open, CLI & MCP commands sync over local HTTP + SSE for instant live UI updates; when closed, they fall back seamlessly to direct SQLite WAL access.",
			},
			{
				Type:  "heading",
				Level: 2,
				Text:  "Copy-Paste CLI Recipes",
			},
			{
				Type:     "codeBlock",
				Language: "bash",
				Code:     cliRecipes,
			},
			{
				Type:  "toggleHeading",
				Level: 2,
				Open:  demoBoolPtr(true),
				Title: "Connect Claude Desktop, Cursor, or Custom MCP Agents",
				Children: []BlockSpecInput{
					{
						Type:     "paragraph",
						Markdown: "Add `mote mcp` to your agent configuration to unlock 70 structured tools covering notes, blocks, collections, whiteboards, comments, and `seed_demo_workspace`:",
					},
					{
						Type:     "codeBlock",
						Language: "json",
						Code:     mcpConfig,
					},
				},
			},
		},
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) ensureDemoEmbeddedWhiteboard(ctx context.Context) (int, error) {
	existing, err := s.store.GetWhiteboard(ctx, DemoWhiteboardEmbedID)
	if err != nil {
		return 0, err
	}
	if existing != nil {
		if existing.DeletedAt == nil && existing.ElementCount > 0 {
			return 0, nil
		}
		_, _ = s.DeleteWhiteboard(ctx, DemoWhiteboardEmbedID, true)
	}

	if _, err := s.CreateWhiteboard(ctx, CreateWhiteboardInput{
		ID:         DemoWhiteboardEmbedID,
		Title:      "Two-Island Shell Layout",
		IsEmbedded: true,
	}); err != nil {
		return 0, err
	}

	elemsCreated := 0
	shapes := []AddWhiteboardElementInput{
		{
			ID:          "el_embed_sidebar",
			Type:        "rect",
			X:           demoFloatPtr(40),
			Y:           demoFloatPtr(60),
			Width:       demoFloatPtr(170),
			Height:      demoFloatPtr(76),
			Text:        demoStrPtr("Translucent Sidebar"),
			StrokeColor: "blue",
			FillColor:   "tint-blue",
		},
		{
			ID:          "el_embed_stage",
			Type:        "rect",
			X:           demoFloatPtr(270),
			Y:           demoFloatPtr(60),
			Width:       demoFloatPtr(200),
			Height:      demoFloatPtr(76),
			Text:        demoStrPtr("Raised Paper Stage"),
			StrokeColor: "green",
			FillColor:   "tint-green",
		},
		{
			ID:          "el_embed_drawer",
			Type:        "rect",
			X:           demoFloatPtr(530),
			Y:           demoFloatPtr(60),
			Width:       demoFloatPtr(180),
			Height:      demoFloatPtr(76),
			Text:        demoStrPtr("Peek & Comments"),
			StrokeColor: "purple",
			FillColor:   "tint-violet",
		},
	}
	for _, sh := range shapes {
		if _, err := s.AddWhiteboardElement(ctx, DemoWhiteboardEmbedID, sh); err != nil {
			return 0, err
		}
		elemsCreated++
	}
	for _, conn := range []ConnectWhiteboardElementsInput{
		{ID: "el_embed_c1", FromElementID: "el_embed_sidebar", ToElementID: "el_embed_stage", Routing: "curved", StrokeColor: "blue"},
		{ID: "el_embed_c2", FromElementID: "el_embed_stage", ToElementID: "el_embed_drawer", Routing: "curved", StrokeColor: "purple"},
	} {
		if _, err := s.ConnectWhiteboardElements(ctx, DemoWhiteboardEmbedID, conn); err != nil {
			return 0, err
		}
		elemsCreated++
	}
	return elemsCreated, nil
}

func (s *Service) ensureDemoCanvasDesignNote(ctx context.Context) (bool, error) {
	active, err := s.prepareDemoNoteSlot(ctx, DemoNoteCanvasDesignID)
	if err != nil || active {
		return false, err
	}

	showcaseFolder := DemoFolderShowcaseID
	if _, err := s.CreateNote(ctx, CreateNoteInput{
		ID:       DemoNoteCanvasDesignID,
		Title:    "Spatial Canvas & Design System",
		FolderID: &showcaseFolder,
		Tags:     []string{"design", "canvas"},
	}); err != nil {
		return false, err
	}

	_, err = s.InsertNoteBlocks(ctx, DemoNoteCanvasDesignID, InsertBlocksInput{
		Position: "start",
		Blocks: []BlockSpecInput{
			{
				Type:     "paragraph",
				Markdown: "Design notes for Mote's spatial surfaces and visual hierarchy — referenced from [[Welcome to Mote]] and paired with [[Rendering & Math Spec]].",
			},
			{
				Type:     "callout",
				Variant:  "note",
				Emoji:    "🎨",
				Markdown: "Switch between **Apple Glass** and **Crafted Minimal** anytime in **Settings → Appearance** to compare translucent vibrancy with crisp editorial borders.",
			},
			{
				Type:  "heading",
				Level: 2,
				Text:  "Embedded Interactive Canvas",
			},
			{
				Type:         "moteWhiteboard",
				WhiteboardID: DemoWhiteboardEmbedID,
				Title:        "Two-Island Shell Layout",
				Height:       240,
			},
			{
				Type:  "heading",
				Level: 2,
				Text:  "Spatial Principles",
			},
			{
				Type: "orderedList",
				Items: []string{
					"**Calm chrome:** Controls stay quiet until hovered so writing and thinking take center stage.",
					"**Magnetic connectors:** Arrows bind to shape anchors and reflow smoothly as nodes move.",
					"**Live Note Cards:** Drag any note onto a Canvas (like `System Architecture`) for spatial synthesis.",
				},
			},
		},
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) ensureDemoArchitectureWhiteboard(ctx context.Context) (int, error) {
	existing, err := s.store.GetWhiteboard(ctx, DemoWhiteboardArchID)
	if err != nil {
		return 0, err
	}
	if existing != nil {
		if existing.DeletedAt == nil && existing.ElementCount > 0 && strings.TrimSpace(existing.ThumbnailSVG) != "" {
			return 0, nil
		}
		_, _ = s.DeleteWhiteboard(ctx, DemoWhiteboardArchID, true)
	}

	if _, err := s.CreateWhiteboard(ctx, CreateWhiteboardInput{
		ID:     DemoWhiteboardArchID,
		Title:  "System Architecture",
		Pinned: true,
	}); err != nil {
		return 0, err
	}

	elemsCreated := 0
	nodes := []AddWhiteboardElementInput{
		{
			ID:          "el_demo_ui",
			Type:        "rect",
			X:           demoFloatPtr(32),
			Y:           demoFloatPtr(110),
			Width:       demoFloatPtr(182),
			Height:      demoFloatPtr(80),
			Text:        demoStrPtr("Desktop GPU UI (MyGo)"),
			StrokeColor: "blue",
			FillColor:   "tint-blue",
		},
		{
			ID:          "el_demo_cli",
			Type:        "rect",
			X:           demoFloatPtr(32),
			Y:           demoFloatPtr(246),
			Width:       demoFloatPtr(182),
			Height:      demoFloatPtr(80),
			Text:        demoStrPtr("CLI & MCP Clients"),
			StrokeColor: "purple",
			FillColor:   "tint-violet",
		},
		{
			ID:          "el_demo_ops",
			Type:        "diamond",
			X:           demoFloatPtr(262),
			Y:           demoFloatPtr(168),
			Width:       demoFloatPtr(190),
			Height:      demoFloatPtr(96),
			Text:        demoStrPtr("NoteOps Service"),
			StrokeColor: "green",
			FillColor:   "tint-green",
		},
		{
			ID:          "el_demo_db",
			Type:        "ellipse",
			X:           demoFloatPtr(498),
			Y:           demoFloatPtr(110),
			Width:       demoFloatPtr(178),
			Height:      demoFloatPtr(80),
			Text:        demoStrPtr("SQLite WAL + FTS5"),
			StrokeColor: "orange",
			FillColor:   "tint-amber",
		},
		{
			ID:          "el_demo_cas",
			Type:        "rect",
			X:           demoFloatPtr(498),
			Y:           demoFloatPtr(246),
			Width:       demoFloatPtr(178),
			Height:      demoFloatPtr(80),
			Text:        demoStrPtr("CAS Blob Store"),
			StrokeColor: "slate",
			FillColor:   "tint-gray",
		},
		{
			ID:         "el_demo_sticky",
			Type:       "sticky",
			X:          demoFloatPtr(256),
			Y:          demoFloatPtr(318),
			Width:      demoFloatPtr(202),
			Height:     demoFloatPtr(112),
			StickyTone: "sun",
			Text:       demoStrPtr("Zero WebView overhead — 120fps native Metal/OpenGL vector rendering."),
		},
		{
			ID:          "el_demo_notecard",
			Type:        "noteCard",
			NoteID:      DemoNoteRenderingSpecID,
			DisplayMode: "compact",
			X:           demoFloatPtr(706),
			Y:           demoFloatPtr(138),
		},
	}

	for _, n := range nodes {
		if _, err := s.AddWhiteboardElement(ctx, DemoWhiteboardArchID, n); err != nil {
			return 0, err
		}
		elemsCreated++
	}

	connectors := []ConnectWhiteboardElementsInput{
		{
			ID:            "el_demo_conn_ui_ops",
			FromElementID: "el_demo_ui",
			ToElementID:   "el_demo_ops",
			Routing:       "curved",
			StrokeColor:   "blue",
		},
		{
			ID:            "el_demo_conn_cli_ops",
			FromElementID: "el_demo_cli",
			ToElementID:   "el_demo_ops",
			Routing:       "curved",
			StrokeColor:   "purple",
		},
		{
			ID:            "el_demo_conn_ops_db",
			FromElementID: "el_demo_ops",
			ToElementID:   "el_demo_db",
			Routing:       "curved",
			StrokeColor:   "orange",
		},
		{
			ID:            "el_demo_conn_ops_cas",
			FromElementID: "el_demo_ops",
			ToElementID:   "el_demo_cas",
			Routing:       "curved",
			StrokeColor:   "slate",
		},
	}

	for _, c := range connectors {
		if _, err := s.ConnectWhiteboardElements(ctx, DemoWhiteboardArchID, c); err != nil {
			return 0, err
		}
		elemsCreated++
	}

	return elemsCreated, nil
}

func (s *Service) ensureDemoWelcomeNote(ctx context.Context) (bool, error) {
	active, err := s.prepareDemoNoteSlot(ctx, DemoNoteWelcomeID)
	if err != nil || active {
		return false, err
	}

	if _, err := s.CreateNote(ctx, CreateNoteInput{
		ID:     DemoNoteWelcomeID,
		Title:  "Welcome to Mote",
		Pinned: true,
		Tags:   []string{"welcome", "showcase"},
	}); err != nil {
		return false, err
	}

	mermaidDiagram := "flowchart LR\n  UI[\"Native GPU Shell\"] --> Ops[\"NoteOps Core\"]\n  CLI[\"mote CLI / MCP\"] --> Ops\n  Ops --> DB[(\"SQLite WAL\")]"

	_, err = s.InsertNoteBlocks(ctx, DemoNoteWelcomeID, InsertBlocksInput{
		Position: "start",
		Blocks: []BlockSpecInput{
			{
				Type:     "callout",
				Variant:  "tip",
				Emoji:    "✨",
				Markdown: "**Local-first, instant, and agent-ready.** Mote pairs a native 120fps GPU block editor with multi-view Collections, an infinite vector Canvas, inline & page comments, and full CLI + MCP parity.",
			},
			{
				Type:    "columnList",
				Columns: 2,
				Ratios:  []float64{0.5, 0.5},
				ColumnBlocks: [][]BlockSpecInput{
					{
						{
							Type:  "heading",
							Level: 3,
							Text:  "Core Capabilities",
						},
						{
							Type: "bulletList",
							Items: []string{
								"Fluid block editing & slash commands",
								"Multi-view Collections & filters",
								"Infinite vector Canvas",
								"Inline & page comments (⌘⇧M)",
							},
						},
					},
					{
						{
							Type:  "heading",
							Level: 3,
							Text:  "Quick Shortcuts",
						},
						{
							Type: "taskList",
							Items: []string{
								"[x] Press ⌘K to search anything",
								"[x] Type / for blocks or [[ to link any note",
								"[ ] Type $E = mc^2$ or /math for equations",
								"[ ] Select text and press ⌘⇧M to comment",
							},
						},
					},
				},
			},
			{
				Type:  "toggleHeading",
				Level: 2,
				Open:  demoBoolPtr(true),
				Title: "Architecture & Live Diagram",
				Children: []BlockSpecInput{
					{
						Type:     "paragraph",
						Markdown: "Explore the deep-dive engineering specs in [[Rendering & Math Spec]], automate workflows with [[MCP & CLI Automation Guide]], or inspect surface tokens in [[Spatial Canvas & Design System]].",
					},
					{
						Type:     "codeBlock",
						Language: "mermaid",
						Code:     mermaidDiagram,
					},
				},
			},
			{
				Type:  "heading",
				Level: 2,
				Text:  "Equations & Formal Metrics",
			},
			{
				Type:     "paragraph",
				Markdown: "From inline expressions like $E = mc^2$ and $\\mathcal{O}(\\log N)$ B-tree lookups to multi-line piecewise equations, inline comments sync across surfaces with zero layout jitter:",
			},
			{
				Type:  "blockMath",
				Latex: "|x| = \\begin{cases}\n  x, &\\quad x \\geq 0 \\\\\n  -x, &\\quad x < 0\n\\end{cases}",
			},
			{
				Type: "table",
				Cells: [][]string{
					{"Surface", "Latency", "Transport"},
					{"Desktop GPU", "< 1 ms", "In-process NoteOps"},
					{"HTTP + SSE", "~ 2 ms", "Loopback REST + Events"},
					{"Direct WAL", "< 2 ms", "SQLite WAL (--direct)"},
				},
			},
			{
				Type:         "moteCollection",
				CollectionID: DemoCollectionRoadmapID,
				Title:        "Product Roadmap",
			},
		},
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) ensureDemoRoadmapRecords(ctx context.Context) (int, error) {
	records := []CreateCollectionRecordInput{
		{
			ID:      demoRecordBlockEditorID,
			Title:   "Unified GPU Block Editor",
			Content: "Multi-column drag-and-drop, toggle headings, callouts, GFM tables, and vector LaTeX math. Tracked in [[Welcome to Mote]] and [[Rendering & Math Spec]].",
			Properties: map[string]any{
				"Status":       "In progress",
				"Priority":     "P0",
				"Area":         []string{"Editor", "Design"},
				"Target Date":  "2026-12-05",
				"Shipped":      false,
				"Lead":         "alex@mote.dev",
				"Spec URL":     "https://mote.dev/specs/block-editor",
				"Effort (pts)": 8,
			},
		},
		{
			ID:      demoRecordCollectionsID,
			Title:   "Multi-View Collections Engine",
			Content: "Table, Board, Gallery, and List views backed by typed SQLite properties and live document embeds in [[Welcome to Mote]].",
			Properties: map[string]any{
				"Status":       "Done",
				"Priority":     "P0",
				"Area":         []string{"Collections"},
				"Target Date":  "2026-11-28",
				"Shipped":      true,
				"Lead":         "sam@mote.dev",
				"Spec URL":     "https://mote.dev/specs/collections",
				"Effort (pts)": 13,
			},
		},
		{
			ID:      demoRecordCanvasID,
			Title:   "Infinite Vector Canvas",
			Content: "Spatial diagrams with magnetic curved connectors, sticky notes, SVG export, and live Note Cards. See [[Spatial Canvas & Design System]] and [[Rendering & Math Spec]].",
			Properties: map[string]any{
				"Status":       "Done",
				"Priority":     "P1",
				"Area":         []string{"Canvas", "Design"},
				"Target Date":  "2026-11-25",
				"Shipped":      true,
				"Lead":         "maya@mote.dev",
				"Spec URL":     "https://mote.dev/specs/canvas",
				"Effort (pts)": 8,
			},
		},
		{
			ID:      demoRecordCommentsID,
			Title:   "Inline & Page Comments",
			Content: "Anchored ProseMirror comment marks, threaded replies, and resolved state across UI, CLI, and MCP. Demonstrated live on [[Welcome to Mote]] and [[MCP & CLI Automation Guide]].",
			Properties: map[string]any{
				"Status":       "In progress",
				"Priority":     "P0",
				"Area":         []string{"Editor", "CLI & MCP"},
				"Target Date":  "2026-12-02",
				"Shipped":      false,
				"Lead":         "alex@mote.dev",
				"Spec URL":     "https://mote.dev/specs/comments",
				"Effort (pts)": 5,
			},
		},
		{
			ID:      demoRecordAutomationID,
			Title:   "MCP & CLI Automation Suite",
			Content: "70 structured MCP tools and full CLI subcommand coverage with automatic HTTP + SQLite WAL fallback. Documented in [[MCP & CLI Automation Guide]] and [[Welcome to Mote]].",
			Properties: map[string]any{
				"Status":       "In progress",
				"Priority":     "P1",
				"Area":         []string{"CLI & MCP"},
				"Target Date":  "2026-12-10",
				"Shipped":      false,
				"Lead":         "chen@mote.dev",
				"Spec URL":     "https://mote.dev/specs/mcp-cli",
				"Effort (pts)": 8,
			},
		},
		{
			ID:      demoRecordSnapshotID,
			Title:   "Offline ZIP Snapshot Sync",
			Content: "Deterministic Markdown + frontmatter + CAS asset + `.mote-board.json` archive round-tripping. See [[MCP & CLI Automation Guide]].",
			Properties: map[string]any{
				"Status":       "Not started",
				"Priority":     "P2",
				"Area":         []string{"Collections", "CLI & MCP"},
				"Target Date":  "2026-12-18",
				"Shipped":      false,
				"Effort (pts)": 3,
			},
		},
	}

	createdCount := 0
	for _, rec := range records {
		active, err := s.prepareDemoNoteSlot(ctx, rec.ID)
		if err != nil {
			return createdCount, err
		}
		if active {
			continue
		}
		if _, err := s.CreateCollectionRecord(ctx, DemoCollectionRoadmapID, rec); err != nil {
			return createdCount, err
		}
		createdCount++
	}
	return createdCount, nil
}

func (s *Service) prepareDemoCommentSlot(ctx context.Context, threadID string) (alreadyActive bool, err error) {
	existing, err := s.store.GetCommentThread(ctx, threadID)
	if err != nil {
		return false, err
	}
	if existing != nil {
		if existing.DeletedAt == nil {
			return true, nil
		}
		if err := s.store.WithTx(ctx, func(tx db.Tx) error {
			return tx.DeleteCommentThreadRow(ctx, threadID)
		}); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (s *Service) ensureDemoWelcomeComments(ctx context.Context) (int, error) {
	created := 0

	// 1. Page-level open comment
	if active, err := s.prepareDemoCommentSlot(ctx, DemoCommentPageID); err != nil {
		return created, err
	} else if !active {
		if _, err := s.CreateCommentThread(ctx, CreateCommentInput{
			ID:     DemoCommentPageID,
			NoteID: DemoNoteWelcomeID,
			Scope:  model.CommentScopePage,
			Author: "Maya",
			Body:   "Welcome! Try clicking any highlighted text or opening the Comments drawer in the top bar.",
		}); err != nil {
			return created, err
		}
		created++
	}

	// 2. Inline open comment thread anchored in the Equations & Formal Metrics paragraph + 1 MCP reply
	if active, err := s.prepareDemoCommentSlot(ctx, DemoCommentInlineID); err != nil {
		return created, err
	} else if !active {
		if _, err := s.CreateCommentThread(ctx, CreateCommentInput{
			ID:     DemoCommentInlineID,
			NoteID: DemoNoteWelcomeID,
			Scope:  model.CommentScopeInline,
			Quote:  "inline comments sync across surfaces",
			Author: "Alex",
			Body:   "Inline comments sync seamlessly across the desktop editor, CLI, and MCP agents.",
		}); err != nil {
			return created, err
		}
		if _, err := s.ReplyCommentThread(ctx, DemoCommentInlineID, "Claude (MCP)", "Verified via create_comment & reply_comment tools!"); err != nil {
			return created, err
		}
		created++
	}

	// 3. Resolved comment thread so the Resolved (1) tab in the Comments drawer also has demo data
	if active, err := s.prepareDemoCommentSlot(ctx, DemoCommentResolvedID); err != nil {
		return created, err
	} else if !active {
		if _, err := s.CreateCommentThread(ctx, CreateCommentInput{
			ID:     DemoCommentResolvedID,
			NoteID: DemoNoteWelcomeID,
			Scope:  model.CommentScopeInline,
			Quote:  "Select text and press",
			Author: "Sam",
			Body:   "Confirm 2x Retina vector math rendering has zero background box.",
		}); err != nil {
			return created, err
		}
		if _, err := s.ResolveCommentThread(ctx, DemoCommentResolvedID, true, "Sam"); err != nil {
			return created, err
		}
		created++
	}

	return created, nil
}

func demoTemplateDocJSON(nodes []any) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"type":    "doc",
		"content": nodes,
	})
	if err != nil {
		return json.RawMessage(`{"type":"doc","content":[{"type":"paragraph"}]}`)
	}
	return json.RawMessage(raw)
}

func demoTplParagraph(s string) map[string]any {
	if s == "" {
		return map[string]any{"type": "paragraph"}
	}
	return map[string]any{
		"type":    "paragraph",
		"content": []any{map[string]any{"type": "text", "text": s}},
	}
}

func demoTplHeading(level int, s string) map[string]any {
	return map[string]any{
		"type":    "heading",
		"attrs":   map[string]any{"level": level},
		"content": []any{map[string]any{"type": "text", "text": s}},
	}
}

func demoTplBulletList(items ...string) map[string]any {
	listItems := make([]any, 0, len(items))
	for _, it := range items {
		listItems = append(listItems, map[string]any{
			"type":    "listItem",
			"content": []any{demoTplParagraph(it)},
		})
	}
	return map[string]any{"type": "bulletList", "content": listItems}
}

func demoTplOrderedList(items ...string) map[string]any {
	listItems := make([]any, 0, len(items))
	for _, it := range items {
		listItems = append(listItems, map[string]any{
			"type":    "listItem",
			"content": []any{demoTplParagraph(it)},
		})
	}
	return map[string]any{"type": "orderedList", "content": listItems}
}

func demoTplTaskList(items ...string) map[string]any {
	taskItems := make([]any, 0, len(items))
	for _, it := range items {
		taskItems = append(taskItems, map[string]any{
			"type":    "taskItem",
			"attrs":   map[string]any{"checked": false},
			"content": []any{demoTplParagraph(it)},
		})
	}
	return map[string]any{"type": "taskList", "content": taskItems}
}

func (s *Service) ensureDemoRoadmapTemplates(ctx context.Context) (int, error) {
	created := 0

	featureSpecBody := demoTemplateDocJSON([]any{
		map[string]any{
			"type":  "callout",
			"attrs": map[string]any{"variant": "info", "emoji": "📐"},
			"content": []any{
				demoTplParagraph("Spec drafted on {{date}} ({{weekday}}) — summarize the user problem, proposed architecture, and rollout milestones."),
			},
		},
		demoTplHeading(2, "Problem & Goals"),
		demoTplBulletList(
			"User pain point and current workaround",
			"Primary goal and measurable success criteria",
			"Explicit non-goals for this iteration",
		),
		demoTplHeading(2, "Proposed Design"),
		demoTplParagraph("Outline schema updates, UX interactions, and edge cases."),
		demoTplHeading(2, "Rollout Checklist"),
		demoTplTaskList(
			"Architecture & UI review signed off",
			"Unit, CLI, MCP, and UI tests passing",
			"Documentation & release notes updated",
		),
	})

	bugReportBody := demoTemplateDocJSON([]any{
		map[string]any{
			"type":  "callout",
			"attrs": map[string]any{"variant": "warning", "emoji": "🐛"},
			"content": []any{
				demoTplParagraph("Reported on {{datetime}} — capture minimal reproduction steps and expected vs. actual behavior."),
			},
		},
		demoTplHeading(2, "Steps to Reproduce"),
		demoTplOrderedList(
			"Open Mote and navigate to the affected surface",
			"Trigger the interaction or CLI/MCP command",
			"Observe the unexpected result",
		),
		demoTplHeading(2, "Expected vs. Actual"),
		demoTplBulletList(
			"Expected: ",
			"Actual: ",
		),
		demoTplHeading(2, "Root Cause & Fix"),
		demoTplTaskList(
			"Add failing regression test reproducing the bug",
			"Implement fix and verify full test suite",
		),
	})

	specs := []CreateCollectionTemplateInput{
		{
			ID:           DemoTemplateFeatureSpecID,
			Name:         "Feature Spec",
			Icon:         "📐",
			Description:  "Structured product & engineering specification with problem statement, design, and rollout checklist",
			TitlePattern: "Feature Spec — {{date}}",
			ContentJSON:  featureSpecBody,
			PropertyValues: map[string]any{
				"Status":   "Not started",
				"Priority": "P1",
				"Area":     []string{"Editor"},
				"Shipped":  false,
			},
			IsDefault: true,
			SortOrder: "a0",
		},
		{
			ID:           DemoTemplateBugReportID,
			Name:         "Bug Report",
			Icon:         "🐛",
			Description:  "Reproducible defect report with steps, expected vs. actual behavior, and regression checklist",
			TitlePattern: "Bug: [Component] — {{date}}",
			ContentJSON:  bugReportBody,
			PropertyValues: map[string]any{
				"Status":   "In progress",
				"Priority": "P0",
				"Area":     []string{"Editor"},
				"Shipped":  false,
			},
			IsDefault: false,
			SortOrder: "a1",
		},
	}

	for _, spec := range specs {
		existing, err := s.store.GetTemplate(ctx, spec.ID)
		if err != nil {
			return created, err
		}
		if existing != nil {
			if existing.DeletedAt == nil {
				continue
			}
			_ = s.store.WithTx(ctx, func(tx db.Tx) error {
				return tx.DeleteTemplateRow(ctx, spec.ID)
			})
		}
		if _, err := s.CreateCollectionTemplate(ctx, DemoCollectionRoadmapID, spec); err != nil {
			return created, err
		}
		created++
	}
	return created, nil
}
