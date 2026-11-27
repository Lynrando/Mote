package yjsutil

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func findYjsModulePath(t *testing.T) string {
	t.Helper()
	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		// Walk upwards looking for web/node_modules/yjs
		dir := wd
		for i := 0; i < 6; i++ {
			candidates = append(candidates, filepath.Join(dir, "web", "node_modules", "yjs"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// Also check git common dir (worktrees share parent repo where web/node_modules may live)
	if out, err := exec.Command("git", "rev-parse", "--git-common-dir").Output(); err == nil {
		commonDir := strings.TrimSpace(string(out))
		if !filepath.IsAbs(commonDir) {
			if wd, err := os.Getwd(); err == nil {
				commonDir = filepath.Join(wd, commonDir)
			}
		}
		repoRoot := filepath.Dir(commonDir)
		candidates = append(candidates, filepath.Join(repoRoot, "web", "node_modules", "yjs"))
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	return ""
}

func runNodeScript(t *testing.T, script string, stdinJSON any) []byte {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node binary not available in PATH")
	}
	cmd := exec.Command("node", "-e", script)
	if stdinJSON != nil {
		raw, err := json.Marshal(stdinJSON)
		if err != nil {
			t.Fatalf("marshal stdin: %v", err)
		}
		cmd.Stdin = bytes.NewReader(raw)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node script failed: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
	}
	return stdout.Bytes()
}

func TestLib0VarIntAndAnyRoundTrip(t *testing.T) {
	enc := NewEncoder()
	ints := []int64{0, 1, -1, 63, -63, 64, -64, 12345, -12345, 2147483647, -2147483647}
	for _, v := range ints {
		enc.WriteVarInt(v)
	}
	enc.WriteAny(map[string]any{
		"s":    "hello 世界 🚀",
		"n":    42,
		"neg":  -7,
		"b1":   true,
		"b0":   false,
		"null": nil,
		"arr":  []any{"a", 2, true},
		"bin":  []byte{1, 2, 3},
	})

	dec := NewDecoder(enc.Bytes())
	for _, want := range ints {
		got, err := dec.ReadVarInt()
		if err != nil {
			t.Fatalf("ReadVarInt(%d): %v", want, err)
		}
		if got != want {
			t.Fatalf("ReadVarInt mismatch: got %d, want %d", got, want)
		}
	}
	anyVal, err := dec.ReadAny()
	if err != nil {
		t.Fatalf("ReadAny: %v", err)
	}
	m, ok := anyVal.(map[string]any)
	if !ok {
		t.Fatalf("expected map, got %T", anyVal)
	}
	if m["s"] != "hello 世界 🚀" || m["n"] != int64(42) || m["neg"] != int64(-7) || m["b1"] != true || m["b0"] != false || m["null"] != nil {
		t.Fatalf("unexpected decoded any map: %#v", m)
	}
}

func TestGoRoundTripCreateAndAppend(t *testing.T) {
	input := strings.Join([]string{
		"# 第一章 标题",
		"",
		"普通段落内容 🚀 带有 emoji 与中文。",
		"",
		"## 子标题",
		"- 列表项一",
		"- 列表项二",
		"- [ ] 待办未完成",
		"- [x] 待办已完成",
		"",
		"```go",
		"fmt.Println(\"hi\")",
		"```",
		"",
		"> 引用文本",
	}, "\n")

	u1, err := CreateDocUpdate(input)
	if err != nil {
		t.Fatalf("CreateDocUpdate: %v", err)
	}
	if len(u1) == 0 {
		t.Fatal("expected non-empty update")
	}

	proj1, err := ExtractProjection(nil, [][]byte{u1})
	if err != nil {
		t.Fatalf("ExtractProjection(u1): %v", err)
	}
	for _, want := range []string{"第一章 标题", "普通段落内容 🚀", "列表项一", "待办已完成", `fmt.Println("hi")`, "引用文本"} {
		if !strings.Contains(proj1.PlainText, want) {
			t.Fatalf("plain_text missing %q:\n%s", want, proj1.PlainText)
		}
	}

	u2, err := AppendParagraphsUpdate(nil, [][]byte{u1}, "追加段落一\n追加段落二 ✨")
	if err != nil {
		t.Fatalf("AppendParagraphsUpdate: %v", err)
	}

	proj2, err := ExtractProjection(nil, [][]byte{u1, u2})
	if err != nil {
		t.Fatalf("ExtractProjection(u1+u2): %v", err)
	}
	if !strings.Contains(proj2.PlainText, "追加段落一") || !strings.Contains(proj2.PlainText, "追加段落二 ✨") {
		t.Fatalf("appended text missing from projection:\n%s", proj2.PlainText)
	}
	if strings.Index(proj2.PlainText, "引用文本") >= strings.Index(proj2.PlainText, "追加段落一") {
		t.Fatalf("expected appended paragraph after existing content:\n%s", proj2.PlainText)
	}

	md, _, err := ExtractMarkdown(nil, [][]byte{u1, u2}, nil)
	if err != nil {
		t.Fatalf("ExtractMarkdown: %v", err)
	}
	for _, want := range []string{"# 第一章 标题", "## 子标题", "- 列表项一", "- [x] 待办已完成", "```go", "> 引用文本", "追加段落一"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestAppendFallsBackToCreateWhenEmpty(t *testing.T) {
	u, err := AppendParagraphsUpdate(nil, nil, "First line")
	if err != nil {
		t.Fatalf("AppendParagraphsUpdate empty fallback: %v", err)
	}
	proj, err := ExtractProjection(nil, [][]byte{u})
	if err != nil {
		t.Fatalf("ExtractProjection: %v", err)
	}
	if proj.PlainText != "First line" {
		t.Fatalf("got %q, want %q", proj.PlainText, "First line")
	}
}

// TestCrossLanguageYjsJSInterop verifies byte-level interoperability between pure-Go yjsutil
// and the real JavaScript `yjs` package used by Mote's Tiptap v3 frontend.
func TestCrossLanguageYjsJSInterop(t *testing.T) {
	yjsPath := findYjsModulePath(t)
	if yjsPath == "" {
		t.Skip("web/node_modules/yjs not found; skipping live JS interop test")
	}

	// 1. Go CreateDocUpdate -> JS Y.applyUpdate -> inspect XmlFragment('content').toString()
	goDocText := "# Mote 笔记\nHello 世界 🚀\n## 小节\n- 项目 A\n- 项目 B\n- [ ] 待办 1\n- [x] 已完成\n```ts\nconst x: number = 1\n```\n> 引用"
	u1, err := CreateDocUpdate(goDocText)
	if err != nil {
		t.Fatalf("CreateDocUpdate: %v", err)
	}
	u2, err := AppendParagraphsUpdate(nil, [][]byte{u1}, "Go 追加段落一\nGo 追加段落二 🎉")
	if err != nil {
		t.Fatalf("AppendParagraphsUpdate: %v", err)
	}

	verifyGoInJS := `
const Y = require(process.argv[1] || ` + jsonQuote(yjsPath) + `);
const input = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const doc = new Y.Doc();
for (const b64 of input.updates) {
  Y.applyUpdate(doc, Buffer.from(b64, 'base64'));
}
const frag = doc.getXmlFragment('content');
console.log(JSON.stringify({
  xml: frag.toString(),
  length: frag.length,
  children: frag.toArray().map(n => n.nodeName)
}));
`
	outBytes := runNodeScript(t, verifyGoInJS, map[string]any{
		"updates": []string{
			base64.StdEncoding.EncodeToString(u1),
			base64.StdEncoding.EncodeToString(u2),
		},
	})
	var jsRes struct {
		XML      string   `json:"xml"`
		Length   int      `json:"length"`
		Children []string `json:"children"`
	}
	if err := json.Unmarshal(outBytes, &jsRes); err != nil {
		t.Fatalf("unmarshal JS result: %v (raw=%s)", err, string(outBytes))
	}

	wantSubstrings := []string{
		`<heading level="1">Mote 笔记</heading>`,
		`<paragraph>Hello 世界 🚀</paragraph>`,
		`<heading level="2">小节</heading>`,
		`<bulletlist><listitem><paragraph>项目 A</paragraph></listitem><listitem><paragraph>项目 B</paragraph></listitem></bulletlist>`,
		`<tasklist><taskitem checked="false"><paragraph>待办 1</paragraph></taskitem><taskitem checked="true"><paragraph>已完成</paragraph></taskitem></tasklist>`,
		`<codeblock language="typescript">const x: number = 1</codeblock>`,
		`<blockquote><paragraph>引用</paragraph></blockquote>`,
		`<paragraph>Go 追加段落一</paragraph>`,
		`<paragraph>Go 追加段落二 🎉</paragraph>`,
	}
	for _, want := range wantSubstrings {
		if !strings.Contains(jsRes.XML, want) {
			t.Fatalf("real JS Y.applyUpdate XML missing %q\nactual XML: %s", want, jsRes.XML)
		}
	}
	if !strings.HasSuffix(jsRes.XML, `<paragraph>Go 追加段落一</paragraph><paragraph>Go 追加段落二 🎉</paragraph>`) {
		t.Fatalf("expected appended paragraphs at very end of XML, got: %s", jsRes.XML)
	}

	// 2. Real JS multi-client edits (with splits, deletes, moteImage attr, emoji) -> Go AppendParagraphsUpdate -> back to JS!
	sha := strings.Repeat("a1", 32)
	buildComplexJSDoc := `
const Y = require(` + jsonQuote(yjsPath) + `);
const doc1 = new Y.Doc();
doc1.clientID = 1001;
const frag1 = doc1.getXmlFragment('content');
const p1 = new Y.XmlElement('paragraph');
const t1 = new Y.XmlText('HelloWorld');
p1.insert(0, [t1]);
const pDel = new Y.XmlElement('paragraph');
pDel.insert(0, [new Y.XmlText('To be deleted')]);
const img = new Y.XmlElement('moteImage');
img.setAttribute('sha256', ` + jsonQuote(sha) + `);
img.setAttribute('caption', '测试图');
frag1.insert(0, [p1, pDel, img]);
const snap = Y.encodeStateAsUpdate(doc1);

// Second client syncs, splits string in middle, deletes pDel, and appends an emoji paragraph
const doc2 = new Y.Doc();
doc2.clientID = 2002;
Y.applyUpdate(doc2, snap);
const svBefore = Y.encodeStateVector(doc2);
const frag2 = doc2.getXmlFragment('content');
frag2.get(0).get(0).insert(5, ' 🌈 ');
frag2.delete(1, 1); // delete pDel
const pTail = new Y.XmlElement('paragraph');
pTail.insert(0, [new Y.XmlText('JS 尾部段落')]);
frag2.insert(frag2.length, [pTail]);
const incUpdate = Y.encodeStateAsUpdate(doc2, svBefore);

console.log(JSON.stringify({
  snapshot_b64: Buffer.from(snap).toString('base64'),
  update_b64: Buffer.from(incUpdate).toString('base64'),
  js_xml: frag2.toString()
}));
`
	complexOut := runNodeScript(t, buildComplexJSDoc, nil)
	var jsComplex struct {
		SnapshotB64 string `json:"snapshot_b64"`
		UpdateB64   string `json:"update_b64"`
		JSXML       string `json:"js_xml"`
	}
	if err := json.Unmarshal(complexOut, &jsComplex); err != nil {
		t.Fatalf("unmarshal complex JS doc: %v", err)
	}
	jsSnap, _ := base64.StdEncoding.DecodeString(jsComplex.SnapshotB64)
	jsInc, _ := base64.StdEncoding.DecodeString(jsComplex.UpdateB64)

	// Go decodes JS complex state and extracts projection + markdown
	projBefore, err := ExtractProjection(jsSnap, [][]byte{jsInc})
	if err != nil {
		t.Fatalf("Go ExtractProjection on JS complex doc failed: %v", err)
	}
	if !strings.Contains(projBefore.PlainText, "Hello 🌈 World") || strings.Contains(projBefore.PlainText, "To be deleted") {
		t.Fatalf("Go decoded JS state inaccurately: %q", projBefore.PlainText)
	}
	if projBefore.CoverBlobHash != sha || len(projBefore.BlobHashes) != 1 || projBefore.BlobHashes[0] != sha {
		t.Fatalf("Go failed to extract moteImage sha256: %+v", projBefore)
	}

	// Go appends a new paragraph onto JS's complex snapshot+update
	goAppend, err := AppendParagraphsUpdate(jsSnap, [][]byte{jsInc}, "由 Go CLI 追加的内容 ✅")
	if err != nil {
		t.Fatalf("Go AppendParagraphsUpdate onto JS doc failed: %v", err)
	}

	// Apply snap + jsInc + goAppend into a fresh real JS Y.Doc and verify exact result!
	verifyCombined := runNodeScript(t, verifyGoInJS, map[string]any{
		"updates": []string{
			jsComplex.SnapshotB64,
			jsComplex.UpdateB64,
			base64.StdEncoding.EncodeToString(goAppend),
		},
	})
	var combinedRes struct {
		XML      string   `json:"xml"`
		Length   int      `json:"length"`
		Children []string `json:"children"`
	}
	if err := json.Unmarshal(verifyCombined, &combinedRes); err != nil {
		t.Fatalf("unmarshal combined JS res: %v", err)
	}
	expectedSuffix := `<paragraph>JS 尾部段落</paragraph><paragraph>由 Go CLI 追加的内容 ✅</paragraph>`
	if !strings.HasSuffix(combinedRes.XML, expectedSuffix) {
		t.Fatalf("expected JS doc to end with %q\ngot: %s", expectedSuffix, combinedRes.XML)
	}
	if !strings.Contains(combinedRes.XML, `<paragraph>Hello 🌈 World</paragraph>`) || strings.Contains(combinedRes.XML, "To be deleted") {
		t.Fatalf("unexpected combined XML: %s", combinedRes.XML)
	}
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
