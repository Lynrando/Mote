package mcp_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Lynrando/Mote/internal/mcp"
)

func callCollectionMCPTool(t *testing.T, h http.Handler, sid string, id int, name string, args map[string]any) map[string]any {
	t.Helper()
	rec, resp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if rec.Code != http.StatusOK || resp.Error != nil {
		t.Fatalf("MCP tool %s failed: code=%d err=%+v body=%s", name, rec.Code, resp.Error, rec.Body.String())
	}
	raw, _ := json.Marshal(resp.Result)
	var toolRes struct {
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &toolRes); err != nil {
		t.Fatalf("decode MCP tool %s result: %v raw=%s", name, err, string(raw))
	}
	if toolRes.IsError {
		t.Fatalf("MCP tool %s returned isError=true: %v", name, toolRes.Content)
	}
	return toolRes.StructuredContent
}

func TestMCPCollectionsPropertiesViewsRecordsAndResourcesEndToEnd(t *testing.T) {
	h, _ := setupMCPHandler(t)

	rec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": mcp.ProtocolVersionLatest},
	})
	if rec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	sid := rec.Header().Get(mcp.HeaderSessionID)

	// 1. Verify resources/list includes mote://collections and resources/templates/list includes mote://collections/{id}.
	_, rListResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "resources/list"})
	rawRList, _ := json.Marshal(rListResp.Result)
	if !strings.Contains(string(rawRList), `"mote://collections"`) {
		t.Fatalf("expected mote://collections in resources/list: %s", string(rawRList))
	}

	_, rtListResp := postMCP(t, h, sid, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "resources/templates/list"})
	rawRTList, _ := json.Marshal(rtListResp.Result)
	if !strings.Contains(string(rawRTList), `"mote://collections/{id}"`) {
		t.Fatalf("expected mote://collections/{id} in resources/templates/list: %s", string(rawRTList))
	}

	// 2. Create folder & Collection via MCP, then update layout to top_inline.
	callCollectionMCPTool(t, h, sid, 10, "create_folder", map[string]any{"name": "Workspace/Data"})
	createdCol := callCollectionMCPTool(t, h, sid, 11, "create_collection", map[string]any{
		"name":          "Customer CRM",
		"folder":        "Workspace/Data",
		"icon":          "🏢",
		"record_layout": "right_details",
	})
	colID, _ := createdCol["id"].(string)
	if colID == "" || createdCol["record_layout"] != "right_details" {
		t.Fatalf("unexpected created_collection: %+v", createdCol)
	}

	updatedCol := callCollectionMCPTool(t, h, sid, 12, "update_collection", map[string]any{
		"collection":    "Customer CRM",
		"record_layout": "top_inline",
	})
	if updatedCol["record_layout"] != "top_inline" {
		t.Fatalf("expected top_inline after update_collection, got %+v", updatedCol)
	}

	// 3. Add all 12 property types with 3-state visibility & options!
	propDefs := []map[string]any{
		{"collection": "Customer CRM", "name": "Company", "type": "text"},
		{"collection": "Customer CRM", "name": "ARR", "type": "number", "visibility": "hide_when_empty"},
		{"collection": "Customer CRM", "name": "Tier", "type": "select", "options": []any{"Startup", "Enterprise"}},
		{"collection": "Customer CRM", "name": "Products", "type": "multi_select", "options": []any{map[string]any{"label": "Cloud", "color": "blue"}, map[string]any{"label": "OnPrem", "color": "purple"}}},
		{"collection": "Customer CRM", "name": "Stage", "type": "status"},
		{"collection": "Customer CRM", "name": "Renewal", "type": "date"},
		{"collection": "Customer CRM", "name": "Active", "type": "checkbox"},
		{"collection": "Customer CRM", "name": "Website", "type": "url", "visibility": "always_hide"},
		{"collection": "Customer CRM", "name": "Champion Email", "type": "email"},
		{"collection": "Customer CRM", "name": "Support Phone", "type": "phone"},
		{"collection": "Customer CRM", "name": "Created", "type": "created_time"},
		{"collection": "Customer CRM", "name": "Last Touch", "type": "last_edited_time"},
	}
	for i, pd := range propDefs {
		callCollectionMCPTool(t, h, sid, 20+i, "create_collection_property", pd)
	}

	callCollectionMCPTool(t, h, sid, 40, "update_collection_property", map[string]any{
		"collection":  "Customer CRM",
		"property":    "Tier",
		"add_options": []any{"Growth"},
		"visibility":  "always_show",
	})

	// 4. Create Board, Gallery, and List views + duplicate + reorder.
	callCollectionMCPTool(t, h, sid, 50, "create_collection_view", map[string]any{
		"collection": "Customer CRM",
		"name":       "Enterprise Pipeline",
		"view_type":  "board",
		"group_by":   "Stage",
		"filters": []any{
			map[string]any{"prop": "Tier", "op": "is", "value": "Enterprise"},
			map[string]any{"prop": "Active", "op": "checked"},
		},
		"sorts": []any{
			map[string]any{"prop": "ARR", "dir": "desc"},
		},
		"visible_props": []string{"Stage", "ARR", "Products"},
	})
	callCollectionMCPTool(t, h, sid, 51, "create_collection_view", map[string]any{
		"collection": "Customer CRM",
		"name":       "Logo Wall",
		"view_type":  "gallery",
	})
	callCollectionMCPTool(t, h, sid, 52, "create_collection_view", map[string]any{
		"collection": "Customer CRM",
		"name":       "Quick Directory",
		"view_type":  "list",
	})
	dup := callCollectionMCPTool(t, h, sid, 53, "duplicate_collection_view", map[string]any{
		"collection": "Customer CRM",
		"view":       "Enterprise Pipeline",
		"name":       "Pipeline Backup",
	})
	if dup["name"] != "Pipeline Backup" {
		t.Fatalf("unexpected duplicate view: %+v", dup)
	}
	callCollectionMCPTool(t, h, sid, 54, "reorder_collection_views", map[string]any{
		"collection": "Customer CRM",
		"views":      []string{"Enterprise Pipeline", "Quick Directory", "Logo Wall", "Table", "Pipeline Backup"},
	})
	callCollectionMCPTool(t, h, sid, 55, "delete_collection_view", map[string]any{
		"collection": "Customer CRM",
		"view":       "Pipeline Backup",
	})

	// 5. Create & update records, then query via list_collection_records with view filter/sort!
	recA := callCollectionMCPTool(t, h, sid, 60, "create_collection_record", map[string]any{
		"collection": "Customer CRM",
		"title":      "Acme Corp",
		"content":    "Strategic global customer",
		"properties": map[string]any{
			"Company":        "Acme Corp",
			"ARR":            120000,
			"Tier":           "Enterprise",
			"Products":       []string{"Cloud", "OnPrem"},
			"Stage":          "In progress",
			"Renewal":        "2026-11-01",
			"Active":         true,
			"Website":        "https://acme.example",
			"Champion Email": "cto@acme.example",
			"Support Phone":  "+1-800-555-0199",
		},
	})
	recB := callCollectionMCPTool(t, h, sid, 61, "create_collection_record", map[string]any{
		"collection": "Customer CRM",
		"title":      "Globex",
		"properties": map[string]any{
			"ARR":    250000,
			"Tier":   "Enterprise",
			"Stage":  "Done",
			"Active": true,
		},
	})
	callCollectionMCPTool(t, h, sid, 62, "create_collection_record", map[string]any{
		"collection": "Customer CRM",
		"title":      "SeedCo",
		"properties": map[string]any{
			"ARR":    15000,
			"Tier":   "Startup",
			"Active": true,
		},
	})

	// Evaluate "Enterprise Pipeline" -> Globex (250000) then Acme Corp (120000); SeedCo filtered out!
	pipeRes := callCollectionMCPTool(t, h, sid, 63, "list_collection_records", map[string]any{
		"collection": "Customer CRM",
		"view":       "Enterprise Pipeline",
	})
	recs, _ := pipeRes["records"].([]any)
	if len(recs) != 2 {
		t.Fatalf("expected 2 Enterprise records, got %d (%+v)", len(recs), pipeRes)
	}
	firstTitle := recs[0].(map[string]any)["title"]
	secondTitle := recs[1].(map[string]any)["title"]
	if firstTitle != "Globex" || secondTitle != "Acme Corp" {
		t.Fatalf("expected [Globex, Acme Corp] sorted by ARR desc, got [%v, %v]", firstTitle, secondTitle)
	}

	// Update record + unset property
	updRec := callCollectionMCPTool(t, h, sid, 64, "update_collection_record", map[string]any{
		"collection":       "Customer CRM",
		"record":           recA["id"],
		"properties":       map[string]any{"ARR": 300000},
		"unset_properties": []string{"Support Phone"},
	})
	updProps := updRec["properties"].(map[string]any)
	if updProps["ARR"] != float64(300000) {
		t.Fatalf("expected ARR=300000, got %v", updProps["ARR"])
	}
	if _, exists := updProps["Support Phone"]; exists {
		t.Fatalf("expected Support Phone cleared, got %+v", updProps)
	}

	// 6. Read mote://collections & mote://collections/{id} resources!
	_, colsResResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      70,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://collections"},
	})
	rawColsRes, _ := json.Marshal(colsResResp.Result)
	if !strings.Contains(string(rawColsRes), "Customer CRM") {
		t.Fatalf("expected Customer CRM in mote://collections resource, got %s", string(rawColsRes))
	}

	_, singleColResResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      71,
		"method":  "resources/read",
		"params":  map[string]any{"uri": "mote://collections/" + url.PathEscape("Customer CRM")},
	})
	rawSingleColRes, _ := json.Marshal(singleColResResp.Result)
	if !strings.Contains(string(rawSingleColRes), "Enterprise Pipeline") || !strings.Contains(string(rawSingleColRes), "Acme Corp") {
		t.Fatalf("expected views and records in mote://collections/{id} resource, got %s", string(rawSingleColRes))
	}

	// 7. Delete record, property, soft-delete collection, and restore collection.
	callCollectionMCPTool(t, h, sid, 80, "delete_collection_record", map[string]any{
		"collection": "Customer CRM",
		"record":     recB["id"],
	})
	callCollectionMCPTool(t, h, sid, 81, "delete_collection_property", map[string]any{
		"collection": "Customer CRM",
		"property":   "Website",
	})
	delCol := callCollectionMCPTool(t, h, sid, 82, "delete_collection", map[string]any{
		"collection": "Customer CRM",
	})
	if delCol["deleted_at"] == nil {
		t.Fatalf("expected deleted_at on soft-deleted collection, got %+v", delCol)
	}
	restCol := callCollectionMCPTool(t, h, sid, 83, "restore_collection", map[string]any{
		"collection": colID[:8],
	})
	if restCol["deleted_at"] != nil {
		t.Fatalf("expected deleted_at nil after restore_collection, got %+v", restCol)
	}
}

func TestMCPInlineCollectionSchemaBatchUpsertWikilinksAndRichMarkdown(t *testing.T) {
	h, _ := setupMCPHandler(t)

	rec, initResp := postMCP(t, h, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": mcp.ProtocolVersionLatest,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test-client", "version": "1.0"},
		},
	})
	if rec.Code != http.StatusOK || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	sid := rec.Header().Get("Mcp-Session-Id")

	// 1. Atomic one-shot create_collection with 4 inline properties (including canonical updated_time) + 2 inline views.
	col := callCollectionMCPTool(t, h, sid, 2, "create_collection", map[string]any{
		"name": "A股策略复盘库",
		"icon": "📈",
		"properties": []map[string]any{
			{"name": "Source URL", "type": "url"},
			{"name": "阶段", "type": "select", "options": []any{
				map[string]any{"label": "主升", "color": "green"},
				map[string]any{"label": "轮动", "color": "amber"},
			}},
			{"name": "评分", "type": "number"},
			{"name": "最后更新", "type": "updated_time", "visibility": "hide_when_empty"},
		},
		"views": []map[string]any{
			{
				"name":      "全部策略",
				"view_type": "table",
				"sorts":     []map[string]any{{"prop": "评分", "dir": "desc"}},
			},
			{
				"name":      "按阶段看板",
				"view_type": "board",
				"group_by":  "阶段",
			},
		},
	})

	props, _ := col["properties"].([]any)
	views, _ := col["views"].([]any)
	if len(props) != 4 {
		t.Fatalf("expected 4 inline properties created atomically, got %d (%+v)", len(props), props)
	}
	if len(views) != 2 {
		t.Fatalf("expected 2 inline views created atomically (replacing default Table), got %d (%+v)", len(views), views)
	}

	// Verify rollback on invalid inline view (group_by nonexistent property leaves zero leaked collection).
	_, badResp := postMCP(t, h, sid, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "create_collection",
			"arguments": map[string]any{
				"name": "Broken Collection",
				"views": []map[string]any{
					{"name": "Bad Board", "view_type": "board", "group_by": "DoesNotExist"},
				},
			},
		},
	})
	rawBad, _ := json.Marshal(badResp.Result)
	if !strings.Contains(string(rawBad), `"isError":true`) {
		t.Fatalf("expected create_collection with invalid inline view group_by to error, got %s", string(rawBad))
	}
	listedCols := callCollectionMCPTool(t, h, sid, 4, "list_collections", map[string]any{})
	rawListedCols, _ := json.Marshal(listedCols)
	if strings.Contains(string(rawListedCols), "Broken Collection") {
		t.Fatalf("expected failed create_collection not to leak partial collection, got %s", string(rawListedCols))
	}

	// 2. Batch upsert_collection_records by Source URL with:
	//    - Mutual [[wikilinks]] between records in the same batch
	//    - Chinese bold adjacent to full-width punctuation (UTF-8 regression check)
	//    - Native emoji callout (> 💡 ...) and multi-line <details><summary>...</summary>...</details> toggle
	firstBody := strings.Join([]string{
		"> 💡 **单票最大回撤应压在 15% 以内**。",
		"",
		"关注 **独立行情**（中小盘单一主力），主线体系详见 [[A股波段交易体系 - Analysis]]。",
		"",
		"<details>",
		"<summary>展开仓位风控细则</summary>",
		"",
		"- 单票仓位不超过 30%",
		"- 跌破 10 日线减仓",
		"</details>",
	}, "\n")

	up1 := callCollectionMCPTool(t, h, sid, 5, "upsert_collection_records", map[string]any{
		"collection":     "A股策略复盘库",
		"match_property": "Source URL",
		"records": []map[string]any{
			{
				"title":   "交易规则速查手册",
				"content": firstBody,
				"tags":    []string{"风控", "规则"},
				"properties": map[string]any{
					"Source URL": "https://example.com/trade-rules-001",
					"阶段":         "主升",
					"评分":         95,
				},
			},
			{
				"title":   "A股波段交易体系 - Analysis",
				"content": "执行细节参见 [[交易规则速查手册]]。",
				"tags":    []string{"体系"},
				"properties": map[string]any{
					"Source URL": "https://example.com/swing-system-002",
					"阶段":         "轮动",
					"评分":         90,
				},
			},
		},
	})
	if up1["created"] != float64(2) || up1["updated"] != float64(0) {
		t.Fatalf("expected created=2 updated=0 on first upsert, got %+v", up1)
	}

	recs1, _ := up1["records"].([]any)
	if len(recs1) != 2 {
		t.Fatalf("expected 2 upserted outcomes, got %d", len(recs1))
	}
	rec1 := recs1[0].(map[string]any)["record"].(map[string]any)
	rec2 := recs1[1].(map[string]any)["record"].(map[string]any)
	rec1ID, _ := rec1["id"].(string)
	rec2ID, _ := rec2["id"].(string)
	rec1MD, _ := rec1["markdown"].(string)
	rec2MD, _ := rec2["markdown"].(string)

	// Verify UTF-8 Chinese bold integrity through full MCP pipeline!
	if !strings.Contains(rec1MD, "**单票最大回撤应压在 15% 以内**。") || !strings.Contains(rec1MD, "**独立行情**（中小盘单一主力）") {
		t.Fatalf("expected intact Chinese bold in MCP markdown output, got:\n%s", rec1MD)
	}
	if strings.ContainsRune(rec1MD, '\uFFFD') {
		t.Fatalf("unexpected U+FFFD replacement char in MCP markdown output:\n%s", rec1MD)
	}
	// Verify BOTH directions of mutual [[wikilinks]] resolved targetId immediately!
	if !strings.Contains(rec1MD, rec2ID) {
		t.Fatalf("expected rec1 forward wikilink resolved to rec2ID=%s in markdown:\n%s", rec2ID, rec1MD)
	}
	if !strings.Contains(rec2MD, rec1ID) {
		t.Fatalf("expected rec2 wikilink resolved to rec1ID=%s in markdown:\n%s", rec1ID, rec2MD)
	}

	// Verify native Callout & Toggle AST blocks via get_note(view="full")!
	note1 := callCollectionMCPTool(t, h, sid, 6, "get_note", map[string]any{"id": rec1ID, "view": "full"})
	rawNote1, _ := json.Marshal(note1)
	if !strings.Contains(string(rawNote1), `"type":"callout"`) || !strings.Contains(string(rawNote1), `"emoji":"💡"`) {
		t.Fatalf("expected native callout block with 💡 in note1, got %s", string(rawNote1))
	}
	if !strings.Contains(string(rawNote1), `"type":"toggleBlock"`) {
		t.Fatalf("expected native toggleBlock from multi-line <details> in note1, got %s", string(rawNote1))
	}

	// 3. Re-run upsert_collection_records idempotently by Source URL:
	//    updates rec1 (even with renamed title!), keeps rec2 idempotent, and creates 1 new record.
	up2 := callCollectionMCPTool(t, h, sid, 7, "upsert_collection_records", map[string]any{
		"collection":     "A股策略复盘库",
		"match_property": "Source URL",
		"records": []map[string]any{
			{
				"title": "交易规则速查手册 v2",
				"tags":  []string{"风控", "已复核"},
				"properties": map[string]any{
					"Source URL": "https://example.com/trade-rules-001",
					"评分":         99,
				},
			},
			{
				"title": "板块轮动观察笔记",
				"properties": map[string]any{
					"Source URL": "https://example.com/sector-rotation-003",
					"阶段":         "轮动",
					"评分":         85,
				},
			},
		},
	})
	if up2["created"] != float64(1) || up2["updated"] != float64(1) {
		t.Fatalf("expected created=1 updated=1 on idempotent re-upsert, got %+v", up2)
	}

	listedRecs := callCollectionMCPTool(t, h, sid, 8, "list_collection_records", map[string]any{
		"collection": "A股策略复盘库",
		"view":       "全部策略",
	})
	if listedRecs["total"] != float64(3) {
		t.Fatalf("expected exactly 3 deduplicated records total, got %+v", listedRecs["total"])
	}
	rows, _ := listedRecs["records"].([]any)
	firstRow := rows[0].(map[string]any)
	if firstRow["id"] != rec1ID || firstRow["title"] != "交易规则速查手册 v2" {
		t.Fatalf("expected highest-scored updated rec1 at top of sorted view, got %+v", firstRow)
	}

	// 4. Verify title-based idempotent upsert (default match_by="title").
	up3 := callCollectionMCPTool(t, h, sid, 9, "upsert_collection_records", map[string]any{
		"collection": "A股策略复盘库",
		"records": []map[string]any{
			{
				"title": "板块轮动观察笔记",
				"properties": map[string]any{
					"评分": 88,
				},
			},
		},
	})
	if up3["created"] != float64(0) || up3["updated"] != float64(1) {
		t.Fatalf("expected created=0 updated=1 on title-based upsert, got %+v", up3)
	}
}
