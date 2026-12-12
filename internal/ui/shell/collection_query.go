package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/Lynrando/Mote/internal/model"
	"github.com/Lynrando/Mote/internal/service/noteops"
	"github.com/Lynrando/Mote/internal/ui/state"
)

type viewSortedRowsKey struct {
	dbID           string
	notesVer       uint64
	propsVer       uint64
	propsVerGlobal uint64
	databasesVer   uint64
	propsSig       uint64
	includesHidden bool
	viewID         string
	filterRulesKey string
	sortRaw        string
}

type viewQueryRowsKey struct {
	dbID           string
	viewID         string
	sortedRowsVer  uint64
	filterRulesKey string
	sortRaw        string
	quickQuery     string
}

type cachedSortedRowsEntry struct {
	rows []noteops.NoteSummary
	ver  uint64
}

type boardBucketsCacheKey struct {
	effectiveRowsVer uint64
	groupByPropID    string
	propsSig         uint64
	hasGroupProp     bool
}

type cachedBoardBuckets struct {
	key        boardBucketsCacheKey
	buckets    map[string][]noteops.NoteSummary
	optIDByVal map[string]string
	ungrouped  []noteops.NoteSummary
}

type calendarBucketsCacheKey struct {
	effectiveRowsVer uint64
	year             int
	month            time.Month
	datePropID       string
}

type cachedCalendarBuckets struct {
	key          calendarBucketsCacheKey
	byDay        map[string][]noteops.NoteSummary
	undatedCount int
}

const maxVirtHeightCacheEntries = 2048

func recordVirtHeight(cache *map[string]float32, key string, h float32) {
	if *cache == nil {
		*cache = make(map[string]float32)
	} else if len(*cache) >= maxVirtHeightCacheEntries {
		if _, exists := (*cache)[key]; !exists {
			clear(*cache)
		}
	}
	(*cache)[key] = h
}

// computePrefixSumWindow computes the [first, last) window and exact top/bottom spacer
// heights for a vertical virtualized list of variable-height items separated by gap,
// where items[first:last] are rendered inside a Column with Gap(gap).
func computePrefixSumWindow(count int, scrollY, viewH, gap float32, overscan int, heightAt func(int) float32) (first, last int, topH, botH float32) {
	if count <= 0 {
		return 0, 0, 0, 0
	}
	if scrollY < 0 {
		scrollY = 0
	}
	viewBot := scrollY + viewH
	visFirst, visLast := 0, count
	foundStart := false
	var y float32
	for i := 0; i < count; i++ {
		stride := heightAt(i)
		if i < count-1 {
			stride += gap
		}
		if !foundStart && y+stride >= scrollY {
			visFirst = i
			foundStart = true
		}
		if foundStart && y > viewBot {
			visLast = i
			break
		}
		y += stride
	}
	if !foundStart {
		visFirst = count - 1
		visLast = count
	}
	first = max(0, visFirst-overscan)
	last = min(count, visLast+overscan)
	if first > last {
		first = last
	}
	for i := 0; i < first; i++ {
		topH += heightAt(i) + gap
	}
	for i := last; i < count; i++ {
		botH += heightAt(i) + gap
	}
	return first, last, topH, botH
}

// heightBIT maintains variable-height item strides (height + gap) in a 1-indexed
// Fenwick tree using float64 accumulation for O(log N) height point updates and
// O(log N) binary-lifting visible window lookups.
type heightBIT struct {
	n        int
	gap      float64
	vals     []float64
	tree     []float64
	total    float64
	gen      uint64
	defH     float32
	extraInt int
}

func (b *heightBIT) reset(n int, gap float32, heightAt func(int) float32) {
	b.n = max(0, n)
	b.gap = max(0, float64(gap))
	if b.n == 0 {
		b.vals = b.vals[:0]
		b.tree = b.tree[:0]
		b.total = 0
		return
	}
	if cap(b.vals) < b.n {
		b.vals = make([]float64, b.n)
	} else {
		b.vals = b.vals[:b.n]
	}
	need := b.n + 1
	if cap(b.tree) < need {
		b.tree = make([]float64, need)
	} else {
		b.tree = b.tree[:need]
		b.tree[0] = 0
	}
	for i := 0; i < b.n; i++ {
		h := float64(heightAt(i))
		if h < 0 {
			h = 0
		}
		b.vals[i] = h
		b.tree[i+1] = h + b.gap
	}
	for i := 1; i <= b.n; i++ {
		if p := i + (i & -i); p <= b.n {
			b.tree[p] += b.tree[i]
		}
	}
	b.total = max(0, b.prefix(b.n)-b.gap)
}

func (b *heightBIT) resetUniform(n int, itemH, gap float32) {
	b.reset(n, gap, func(int) float32 { return itemH })
}

func (b *heightBIT) update(idx int, newH float32) bool {
	if idx < 0 || idx >= b.n {
		return false
	}
	nh := float64(newH)
	if nh < 0 {
		nh = 0
	}
	delta := nh - b.vals[idx]
	if delta == 0 {
		return false
	}
	b.vals[idx] = nh
	for i := idx + 1; i <= b.n; i += i & -i {
		b.tree[i] += delta
	}
	b.total = max(0, b.prefix(b.n)-b.gap)
	return true
}

// prefix returns sum_{i=0}^{k-1} (vals[i] + gap).
func (b *heightBIT) prefix(k int) float64 {
	if k <= 0 {
		return 0
	}
	if k > b.n {
		k = b.n
	}
	var sum float64
	for i := k; i > 0; i -= i & -i {
		sum += b.tree[i]
	}
	return sum
}

// findFirstPrefixGE returns the smallest 0-based index i in [0, b.n-1] such that
// prefix(i+1) >= target, or b.n if none.
func (b *heightBIT) findFirstPrefixGE(target float64) int {
	if target <= 0 {
		return 0
	}
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= b.n {
		bit <<= 1
	}
	for bit > 0 {
		next := pos + bit
		if next <= b.n && acc+b.tree[next] < target {
			acc += b.tree[next]
			pos = next
		}
		bit >>= 1
	}
	return pos
}

// findFirstStartGT returns the smallest 0-based index i in [0, b.n] such that
// prefix(i) > target.
func (b *heightBIT) findFirstStartGT(target float64) int {
	if target < 0 {
		return 0
	}
	pos := 0
	var acc float64
	bit := 1
	for bit<<1 <= b.n {
		bit <<= 1
	}
	for bit > 0 {
		next := pos + bit
		if next <= b.n && acc+b.tree[next] <= target {
			acc += b.tree[next]
			pos = next
		}
		bit >>= 1
	}
	return min(b.n, pos+1)
}

func (b *heightBIT) window(scrollY, viewH float32, overscan int) (first, last int, topH, botH float32) {
	if b == nil || b.n <= 0 {
		return 0, 0, 0, 0
	}
	if scrollY < 0 {
		scrollY = 0
	}
	if overscan < 0 {
		overscan = 0
	}
	sy := float64(scrollY)
	viewBot := sy + float64(viewH)
	var visFirst, visLast int
	if sy > b.total {
		visFirst = b.n - 1
		visLast = b.n
	} else {
		visFirst = b.findFirstPrefixGE(sy)
		if visFirst >= b.n {
			visFirst = b.n - 1
			visLast = b.n
		} else {
			visLast = b.findFirstStartGT(viewBot)
			if visLast < visFirst {
				visLast = visFirst
			}
		}
	}
	first = max(0, visFirst-overscan)
	last = min(b.n, visLast+overscan)
	if first > last {
		first = last
	}
	topF := max(0, b.prefix(first))
	botF := max(0, b.prefix(b.n)-b.prefix(last))
	return first, last, float32(topF), float32(botF)
}

// computeHorizontalVisibleWindow computes the visible item range [first, last)
// and exact leading/trailing spacer widths for a horizontal strip starting after
// a pinned left region of width prefixW. When viewportW <= 0 (unmeasured initial
// headless layout pass), all items [0, len(widths)) are returned with zero spacers.
func computeHorizontalVisibleWindow(widths []float32, gap, prefixW, scrollX, viewportW float32, overscan int) (first, last int, leftW, rightW float32) {
	n := len(widths)
	if n == 0 {
		return 0, 0, 0, 0
	}
	if viewportW <= 0 {
		return 0, n, 0, 0
	}
	if scrollX < 0 {
		scrollX = 0
	}
	if overscan < 0 {
		overscan = 0
	}
	visLeft := scrollX - prefixW
	visRight := scrollX + viewportW - prefixW
	visFirst, visLast := 0, n
	foundStart := false
	var x float32
	for i := 0; i < n; i++ {
		w := widths[i]
		if !foundStart && x+w >= visLeft {
			visFirst = i
			foundStart = true
		}
		if foundStart && x > visRight {
			visLast = i
			break
		}
		x += w
		if i < n-1 {
			x += gap
		}
	}
	if !foundStart {
		visFirst = n - 1
		visLast = n
	}
	first = max(0, visFirst-overscan)
	last = min(n, visLast+overscan)
	if first > last {
		first = last
	}
	if first == last {
		for i := 0; i < n; i++ {
			rightW += widths[i]
			if i < n-1 {
				rightW += gap
			}
		}
		return first, last, 0, rightW
	}
	for i := 0; i < first; i++ {
		leftW += widths[i] + gap
	}
	for i := last; i < n; i++ {
		rightW += widths[i] + gap
	}
	return first, last, leftW, rightW
}

// virtHeightLRU is a fixed-capacity O(1) LRU cache storing measured vertical
// heights for a single virtualized Collection view without whole-map clears.
type virtHeightLRUNode struct {
	key        string
	val        float32
	prev, next *virtHeightLRUNode
}

type virtHeightLRU struct {
	cap   int
	items map[string]*virtHeightLRUNode
	head  *virtHeightLRUNode
	tail  *virtHeightLRUNode
}

func newVirtHeightLRU(capacity int) *virtHeightLRU {
	if capacity <= 0 {
		capacity = maxVirtHeightLRUEntries
	}
	return &virtHeightLRU{
		cap:   capacity,
		items: make(map[string]*virtHeightLRUNode, min(capacity, 64)),
	}
}

func (l *virtHeightLRU) Len() int {
	if l == nil {
		return 0
	}
	return len(l.items)
}

func (l *virtHeightLRU) moveToFront(n *virtHeightLRUNode) {
	if l.head == n {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	}
	if l.tail == n {
		l.tail = n.prev
	}
	n.prev = nil
	n.next = l.head
	if l.head != nil {
		l.head.prev = n
	}
	l.head = n
	if l.tail == nil {
		l.tail = n
	}
}

func (l *virtHeightLRU) Get(key string) (float32, bool) {
	if l == nil || l.items == nil {
		return 0, false
	}
	n, ok := l.items[key]
	if !ok {
		return 0, false
	}
	l.moveToFront(n)
	return n.val, true
}

func (l *virtHeightLRU) Set(key string, val float32) (prev float32, existed bool) {
	if l == nil {
		return 0, false
	}
	if l.items == nil {
		if l.cap <= 0 {
			l.cap = maxVirtHeightLRUEntries
		}
		l.items = make(map[string]*virtHeightLRUNode, min(l.cap, 64))
	}
	if n, ok := l.items[key]; ok {
		prev = n.val
		n.val = val
		l.moveToFront(n)
		return prev, true
	}
	var n *virtHeightLRUNode
	if len(l.items) >= l.cap && l.tail != nil {
		n = l.tail
		delete(l.items, n.key)
		n.key = key
		n.val = val
		l.moveToFront(n)
	} else {
		n = &virtHeightLRUNode{key: key, val: val, next: l.head}
		if l.head != nil {
			l.head.prev = n
		}
		l.head = n
		if l.tail == nil {
			l.tail = n
		}
	}
	l.items[key] = n
	return 0, false
}

type miniInlineMathKey struct {
	raw      string
	maxRunes int
}

type miniInlineMathLRUNode struct {
	key        miniInlineMathKey
	plain      string
	segs       []miniInlineSeg
	prev, next *miniInlineMathLRUNode
}

type miniInlineMathLRU struct {
	cap   int
	items map[miniInlineMathKey]*miniInlineMathLRUNode
	head  *miniInlineMathLRUNode
	tail  *miniInlineMathLRUNode
}

func newMiniInlineMathLRU(capacity int) *miniInlineMathLRU {
	if capacity <= 0 {
		capacity = maxMiniInlineMathLRU
	}
	return &miniInlineMathLRU{
		cap:   capacity,
		items: make(map[miniInlineMathKey]*miniInlineMathLRUNode, min(capacity, 64)),
	}
}

func (l *miniInlineMathLRU) moveToFront(n *miniInlineMathLRUNode) {
	if l.head == n {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	}
	if l.tail == n {
		l.tail = n.prev
	}
	n.prev = nil
	n.next = l.head
	if l.head != nil {
		l.head.prev = n
	}
	l.head = n
	if l.tail == nil {
		l.tail = n
	}
}

func (l *miniInlineMathLRU) getOrParse(raw string, maxRunes int) (string, []miniInlineSeg) {
	k := miniInlineMathKey{raw: raw, maxRunes: maxRunes}
	if n, ok := l.items[k]; ok {
		l.moveToFront(n)
		return n.plain, n.segs
	}
	plain, segs := parseMiniPlainWithInlineMath(raw, maxRunes)
	var n *miniInlineMathLRUNode
	if len(l.items) >= l.cap && l.tail != nil {
		n = l.tail
		delete(l.items, n.key)
		n.key = k
		n.plain = plain
		n.segs = segs
		l.moveToFront(n)
	} else {
		n = &miniInlineMathLRUNode{key: k, plain: plain, segs: segs, next: l.head}
		if l.head != nil {
			l.head.prev = n
		}
		l.head = n
		if l.tail == nil {
			l.tail = n
		}
	}
	l.items[k] = n
	return plain, segs
}

func (cs *collectionViewState) parseMiniPlainCached(raw string, maxRunes int) (string, []miniInlineSeg) {
	if cs.excerptMathLRU == nil {
		cs.excerptMathLRU = newMiniInlineMathLRU(maxMiniInlineMathLRU)
	}
	return cs.excerptMathLRU.getOrParse(raw, maxRunes)
}

func (cs *collectionViewState) getHeightLRU(m *map[string]*virtHeightLRU, key string) *virtHeightLRU {
	if *m == nil {
		*m = make(map[string]*virtHeightLRU, 4)
	}
	if lru := (*m)[key]; lru != nil {
		return lru
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	lru := newVirtHeightLRU(maxVirtHeightLRUEntries)
	(*m)[key] = lru
	return lru
}

func (cs *collectionViewState) getHeightBIT(m *map[string]*heightBIT, key string) *heightBIT {
	if *m == nil {
		*m = make(map[string]*heightBIT, 4)
	}
	if bit := (*m)[key]; bit != nil {
		return bit
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	bit := &heightBIT{}
	(*m)[key] = bit
	return bit
}

func (cs *collectionViewState) uniformWindowBIT(m *map[string]*heightBIT, key string, count int, itemH, gap, scrollY, viewH float32, overscan int) (first, last int, topH, botH float32) {
	bit := cs.getHeightBIT(m, key)
	if bit.n != count || bit.defH != itemH || bit.gap != float64(gap) {
		bit.defH = itemH
		bit.resetUniform(count, itemH, gap)
	}
	return bit.window(scrollY, viewH, overscan)
}

func (cs *collectionViewState) getScrollState(m *map[string]*ui.ScrollState, key string) *ui.ScrollState {
	if *m == nil {
		*m = make(map[string]*ui.ScrollState, 4)
	}
	if sc := (*m)[key]; sc != nil {
		return sc
	}
	if len(*m) >= maxVirtMapEntries {
		clear(*m)
	}
	sc := &ui.ScrollState{}
	(*m)[key] = sc
	return sc
}

func (cs *collectionViewState) setViewportDim(m *map[string]float32, key string, val float32) {
	if *m == nil {
		*m = make(map[string]float32, 4)
	} else if len(*m) >= maxVirtMapEntries {
		if _, exists := (*m)[key]; !exists {
			clear(*m)
		}
	}
	(*m)[key] = val
}

// --- Collection Semantic Tag Colors & Property Type Metadata ---

var collectionSemanticPalette = []string{"blue", "green", "amber", "purple", "rose", "slate"}

func nextSemanticColor(cur string) string {
	for i, name := range collectionSemanticPalette {
		if name == cur {
			return collectionSemanticPalette[(i+1)%len(collectionSemanticPalette)]
		}
	}
	return collectionSemanticPalette[0]
}

func newOptionID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 16 {
		return "opt_" + raw[len(raw)-12:]
	}
	return "opt_" + raw
}

type propTypeMeta struct {
	Key   string
	Label string
	Icon  string
}

var collectionPropTypes = []propTypeMeta{
	{Key: "text", Label: "Text", Icon: "type"},
	{Key: "number", Label: "Number", Icon: "sigma"},
	{Key: "select", Label: "Select", Icon: "tag"},
	{Key: "multi_select", Label: "Multi-select", Icon: "tags"},
	{Key: "status", Label: "Status", Icon: "circle-dashed"},
	{Key: "date", Label: "Date", Icon: "calendar"},
	{Key: "checkbox", Label: "Checkbox", Icon: "square-check"},
	{Key: "url", Label: "URL", Icon: "link"},
	{Key: "email", Label: "Email", Icon: "mail"},
	{Key: "phone", Label: "Phone", Icon: "phone"},
	{Key: "created_time", Label: "Created time", Icon: "clock"},
	{Key: "updated_time", Label: "Last edited time", Icon: "history"},
}

func isOptionBasedPropType(t string) bool {
	return t == "select" || t == "multi_select" || t == "status"
}

func defaultStatusDraftOptions() []collectionPropDraftOption {
	return []collectionPropDraftOption{
		{ID: "opt_not_started", Label: "Not started", Color: "slate", Group: model.StatusGroupTodo},
		{ID: "opt_in_progress", Label: "In progress", Color: "blue", Group: model.StatusGroupInProgress},
		{ID: "opt_done", Label: "Done", Color: "green", Group: model.StatusGroupComplete},
	}
}

func inferStatusGroup(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(l, "done") || strings.Contains(l, "complete") || strings.Contains(l, "finish") || strings.Contains(l, "closed"):
		return model.StatusGroupComplete
	case strings.Contains(l, "not started") || strings.Contains(l, "todo") || strings.Contains(l, "to-do") || strings.Contains(l, "to do") || strings.Contains(l, "backlog"):
		return model.StatusGroupTodo
	default:
		return model.StatusGroupInProgress
	}
}

func effectiveStatusGroup(opt collectionPropDraftOption) string {
	switch strings.TrimSpace(opt.Group) {
	case model.StatusGroupTodo, model.StatusGroupInProgress, model.StatusGroupComplete:
		return strings.TrimSpace(opt.Group)
	default:
		return inferStatusGroup(opt.Label)
	}
}

func propTypeIcon(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Icon
		}
	}
	return "type"
}

func propTypeLabel(t string) string {
	for _, m := range collectionPropTypes {
		if m.Key == t {
			return m.Label
		}
	}
	return "Text"
}

func parsePropertyOptionsOrdered(cfgJSON string) []collectionPropDraftOption {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return nil
	}
	// First try array format: {"options": [{"id":...,"label":...,"color":...}]}
	var arrForm struct {
		Options []collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &arrForm); err == nil && len(arrForm.Options) > 0 {
		for i := range arrForm.Options {
			if arrForm.Options[i].Color == "" {
				arrForm.Options[i].Color = collectionSemanticPalette[i%len(collectionSemanticPalette)]
			}
			if arrForm.Options[i].ID == "" {
				arrForm.Options[i].ID = "opt_" + strconv.Itoa(i+1)
			}
		}
		return arrForm.Options
	}
	// Fallback map format: {"options": {"id": {"id":...,"label":...,"color":...}}}
	var mapForm struct {
		Options map[string]collectionPropDraftOption `json:"options"`
	}
	if err := json.Unmarshal([]byte(raw), &mapForm); err == nil && len(mapForm.Options) > 0 {
		out := make([]collectionPropDraftOption, 0, len(mapForm.Options))
		for k, opt := range mapForm.Options {
			if opt.ID == "" {
				opt.ID = k
			}
			if opt.Label == "" {
				opt.Label = k
			}
			if opt.Color == "" {
				opt.Color = "slate"
			}
			out = append(out, opt)
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
		return out
	}
	return nil
}

func parsePropertyRecordVisibility(cfgJSON string) string {
	raw := strings.TrimSpace(cfgJSON)
	if raw == "" || raw == "{}" {
		return model.PropVisibilityAlwaysShow
	}
	var obj struct {
		Visibility string `json:"visibility"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		switch strings.TrimSpace(obj.Visibility) {
		case model.PropVisibilityHideWhenEmpty:
			return model.PropVisibilityHideWhenEmpty
		case model.PropVisibilityAlwaysHide:
			return model.PropVisibilityAlwaysHide
		case model.PropVisibilityAlwaysShow:
			return model.PropVisibilityAlwaysShow
		}
	}
	return model.PropVisibilityAlwaysShow
}

func normalizeRecordVisibility(v string) string {
	switch strings.TrimSpace(v) {
	case model.PropVisibilityHideWhenEmpty:
		return model.PropVisibilityHideWhenEmpty
	case model.PropVisibilityAlwaysHide:
		return model.PropVisibilityAlwaysHide
	default:
		return model.PropVisibilityAlwaysShow
	}
}

func encodePropertyConfig(opts []collectionPropDraftOption, visibility string, includeOptions bool) json.RawMessage {
	payload := make(map[string]any, 2)
	if includeOptions {
		if opts == nil {
			opts = []collectionPropDraftOption{}
		}
		payload["options"] = opts
	}
	vis := normalizeRecordVisibility(visibility)
	if vis != model.PropVisibilityAlwaysShow {
		payload["visibility"] = vis
	}
	if len(payload) == 0 {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func encodePropertyOptionsConfig(opts []collectionPropDraftOption) json.RawMessage {
	return encodePropertyConfig(opts, model.PropVisibilityAlwaysShow, true)
}

func decodeMultiSelectIDs(valueJSON string) []string {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) == nil {
			out := make([]string, 0, len(ids))
			seen := make(map[string]struct{}, len(ids))
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" {
					continue
				}
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
				out = append(out, id)
			}
			return out
		}
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]struct {
			Present bool `json:"present"`
		}
		if json.Unmarshal([]byte(raw), &m) == nil {
			var ids []string
			for id, entry := range m {
				if entry.Present && strings.TrimSpace(id) != "" {
					ids = append(ids, strings.TrimSpace(id))
				}
			}
			sort.Strings(ids)
			return ids
		}
	}
	var single string
	if json.Unmarshal([]byte(raw), &single) == nil {
		if s := strings.TrimSpace(single); s != "" {
			return []string{s}
		}
	}
	return nil
}

func encodeMultiSelectJSON(ids []string) string {
	clean := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		clean = append(clean, trimmed)
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func formatPropertyTimestamp(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return formatDateTime(ms)
}

// formatDisplayDate renders stored ISO dates ("2026-12-08") in a calm human format ("Dec 8, 2026")
// while leaving empty values, dynamic tokens ("@Today"), or non-ISO strings untouched.
func formatDisplayDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || isDynamicTodayTemplateVal(s) {
		return s
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
			return t.Format("Jan 2, 2006")
		}
	}
	return s
}

func newRecordTooltip(snap state.WorkspaceSnapshot, dbID string) string {
	if tpl, ok := defaultCollectionTemplateForDB(snap, dbID); ok {
		name := strings.TrimSpace(tpl.Name)
		if name == "" {
			name = "Untitled"
		}
		return fmt.Sprintf("New from %q", truncateRunes(name, 28))
	}
	return "New record"
}

func newRecordTooltipIndexed(dbIdx *dbCollectionIndex) string {
	if dbIdx != nil && dbIdx.hasDefaultTpl {
		name := strings.TrimSpace(dbIdx.defaultTpl.Name)
		if name == "" {
			name = "Untitled"
		}
		return fmt.Sprintf("New from %q", truncateRunes(name, 28))
	}
	return "New record"
}

func formatSortRulesTooltip(sortRules []viewSortRule, props []model.PropertyDefinition) string {
	if len(sortRules) == 0 {
		return "Sort"
	}
	fields := buildCollectionFilterFields(props)
	parts := make([]string, 0, len(sortRules))
	for _, r := range sortRules {
		fm := findFilterFieldMeta(fields, r.PropID)
		dir := "asc"
		if r.Dir == "desc" {
			dir = "desc"
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", fm.Name, dir))
	}
	return "Sorted by " + strings.Join(parts, ", ")
}

func placeholderForPropType(propType string) string {
	switch propType {
	case "number":
		return ""
	case "date":
		return "Pick a date…"
	case "url":
		return "https://…"
	case "email":
		return "name@example.com"
	case "phone":
		return "+1 (555) 000-0000"
	default:
		return "Enter text…"
	}
}

func normalizeOpenableURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "mailto:") {
		if strings.TrimSpace(trimmed[len("mailto:"):]) == "" {
			return ""
		}
		return trimmed
	}
	if strings.HasPrefix(lower, "tel:") {
		if strings.TrimSpace(trimmed[len("tel:"):]) == "" {
			return ""
		}
		return trimmed
	}
	if strings.Contains(lower, "://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return ""
		}
		scheme := strings.ToLower(u.Scheme)
		if (scheme != "http" && scheme != "https") || u.Host == "" {
			return ""
		}
		return u.String()
	}
	// Reject explicit non-http(s) URI schemes without "//" (e.g. javascript:, data:, file:),
	// while still permitting bare host:port shortcuts like localhost:3000.
	if colon := strings.IndexByte(trimmed, ':'); colon > 0 {
		sep := strings.IndexAny(trimmed, "/?#")
		if sep < 0 || colon < sep {
			rest := trimmed[colon+1:]
			isPort := len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9'
			if !isPort {
				return ""
			}
		}
	}
	candidate := "https://" + trimmed
	u, err := url.Parse(candidate)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return candidate
}

func editableBatchProps(props []model.PropertyDefinition) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range props {
		if model.IsComputedTimestampPropType(p.Type) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func isPropertyVisibleOnRecord(prop model.PropertyDefinition, rowVals map[string]model.NotePropertyValue) bool {
	vis := parsePropertyRecordVisibility(prop.ConfigJSON)
	switch vis {
	case model.PropVisibilityAlwaysHide:
		return false
	case model.PropVisibilityHideWhenEmpty:
		switch prop.Type {
		case "created_time", "updated_time":
			return true
		case "multi_select":
			return len(decodeMultiSelectIDs(rowVals[prop.ID].ValueJSON)) > 0
		case "checkbox":
			_, b := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return b
		default:
			txt, _ := decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
			return strings.TrimSpace(txt) != ""
		}
	default:
		return true
	}
}

func isPropertyVisibleOnRecordLookup(prop model.PropertyDefinition, rowID string, dbIdx *dbCollectionIndex, lookup cellLookup) bool {
	vis := ""
	if dbIdx != nil {
		if meta, ok := dbIdx.propMeta[prop.ID]; ok {
			vis = meta.RecordVis
		}
	}
	if vis == "" {
		vis = parsePropertyRecordVisibility(prop.ConfigJSON)
	}
	switch vis {
	case model.PropVisibilityAlwaysHide:
		return false
	case model.PropVisibilityHideWhenEmpty:
		switch prop.Type {
		case "created_time", "updated_time":
			return true
		case "multi_select":
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return len(dv.MultiIDs) > 0
		case "checkbox":
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return dv.Bool
		default:
			dv, _ := lookup.get(rowID, prop.ID, prop.Type)
			return strings.TrimSpace(dv.Text) != ""
		}
	default:
		return true
	}
}

func decodeCellRawValue(propType, valueJSON string) (textVal string, boolVal bool) {
	raw := strings.TrimSpace(valueJSON)
	if raw == "" || raw == "null" {
		return "", false
	}
	switch propType {
	case "checkbox":
		var b bool
		if json.Unmarshal([]byte(raw), &b) == nil {
			return "", b
		}
		return "", raw == "true" || raw == "1"
	case "number":
		var f float64
		if json.Unmarshal([]byte(raw), &f) == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), false
		}
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	default:
		var s string
		if json.Unmarshal([]byte(raw), &s) == nil {
			return s, false
		}
		return raw, false
	}
}

func validateAndEncodeCellValueJSON(propType, rawInput string, boolVal bool) (string, error) {
	switch propType {
	case "checkbox":
		if boolVal {
			return "true", nil
		}
		return "false", nil
	case "number":
		trimmed := strings.TrimSpace(rawInput)
		if trimmed == "" {
			return "null", nil
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("%q is not a valid number", trimmed)
		}
		if f == 0 {
			f = 0
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	default:
		b, _ := json.Marshal(strings.TrimSpace(rawInput))
		return string(b), nil
	}
}

func encodeCellValueJSON(propType, rawInput string, boolVal bool) string {
	if encoded, err := validateAndEncodeCellValueJSON(propType, rawInput, boolVal); err == nil {
		return encoded
	}
	return "null"
}

// --- Per-View Property Visibility & Column Width Config (Persisted on model.View.VisiblePropsJSON) ---

const (
	viewSysPropTitle   = "__title__"
	viewSysPropTags    = "__tags__"
	viewSysPropEdited  = "__edited__"
	viewSysPropCreated = "__created__"
)

type viewVisiblePropsConfig struct {
	Hidden       []string           `json:"hidden,omitempty"`
	Shown        []string           `json:"shown,omitempty"`
	ColumnWidths map[string]float32 `json:"columnWidths,omitempty"`
	ColumnOrder  []string           `json:"columnOrder,omitempty"`
}

func orderCollectionPropsForView(view model.View, allProps []model.PropertyDefinition) []model.PropertyDefinition {
	cfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	if len(cfg.ColumnOrder) == 0 || len(allProps) <= 1 {
		return allProps
	}
	byID := make(map[string]model.PropertyDefinition, len(allProps))
	for _, p := range allProps {
		byID[p.ID] = p
	}
	ordered := make([]model.PropertyDefinition, 0, len(allProps))
	seen := make(map[string]bool, len(allProps))
	for _, id := range cfg.ColumnOrder {
		if p, ok := byID[id]; ok && !seen[id] {
			ordered = append(ordered, p)
			seen[id] = true
		}
	}
	for _, p := range allProps {
		if !seen[p.ID] {
			ordered = append(ordered, p)
		}
	}
	return ordered
}

func defaultCollectionColumnWidth(colKey, propType string) float32 {
	switch colKey {
	case viewSysPropTitle:
		return 276
	case viewSysPropTags:
		return 164
	case viewSysPropEdited, viewSysPropCreated:
		return 114
	default:
		switch propType {
		case "checkbox":
			return 108
		case "multi_select":
			return 164
		case "created_time", "updated_time":
			return 132
		default:
			return 144
		}
	}
}

func defaultEmbeddedCollectionColumnWidth(colKey, propType string) float32 {
	switch colKey {
	case viewSysPropTitle:
		return 212
	case viewSysPropTags:
		return 156
	case viewSysPropEdited, viewSysPropCreated:
		return 108
	default:
		switch propType {
		case "checkbox":
			return 96
		case "multi_select":
			return 156
		case "created_time", "updated_time":
			return 126
		default:
			return 128
		}
	}
}

func clampCollectionColumnWidth(colKey, propType string, w float32) float32 {
	if w <= 0 {
		return defaultCollectionColumnWidth(colKey, propType)
	}
	switch colKey {
	case viewSysPropTitle:
		return min(max(w, 180), 680)
	case viewSysPropEdited, viewSysPropCreated:
		return min(max(w, 100), 320)
	default:
		return min(max(w, 100), 520)
	}
}

func parseViewVisiblePropsConfig(rawJSON string) viewVisiblePropsConfig {
	raw := strings.TrimSpace(rawJSON)
	if !strings.HasPrefix(raw, "{") {
		return viewVisiblePropsConfig{}
	}
	var cfg viewVisiblePropsConfig
	if json.Unmarshal([]byte(raw), &cfg) != nil {
		return viewVisiblePropsConfig{}
	}
	return cfg
}

func resolveCollectionColumnWidth(
	cs *collectionViewState,
	view model.View,
	colWidths map[string]float32,
	colKey string,
	propType string,
) float32 {
	if cs != nil && view.ID != "" && cs.resizingViewID == view.ID && cs.resizingColKey == colKey {
		return clampCollectionColumnWidth(colKey, propType, cs.resizingLiveW)
	}
	if w, ok := colWidths[colKey]; ok && w > 0 {
		return clampCollectionColumnWidth(colKey, propType, w)
	}
	return defaultCollectionColumnWidth(colKey, propType)
}

func isSelectLikePropType(t string) bool {
	return t == "select" || t == "status"
}

func parseViewVisibleState(
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
) (visibleProps []model.PropertyDefinition, hiddenSet map[string]bool, showTags bool, showEdited bool, showCreated bool) {
	hiddenSet = make(map[string]bool)
	showTags = false // Opt-in system column backed by workspace global #tags
	showEdited = sysProps.Edited
	showCreated = sysProps.Created

	raw := strings.TrimSpace(view.VisiblePropsJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		visibleProps = append(visibleProps, allProps...)
		return visibleProps, hiddenSet, showTags, showEdited, showCreated
	}

	if strings.HasPrefix(raw, "{") {
		var cfg viewVisiblePropsConfig
		if json.Unmarshal([]byte(raw), &cfg) == nil {
			orderedAll := orderCollectionPropsForView(view, allProps)
			for _, id := range cfg.Hidden {
				hiddenSet[id] = true
			}
			shownSet := make(map[string]bool, len(cfg.Shown))
			for _, id := range cfg.Shown {
				shownSet[id] = true
			}
			for _, p := range orderedAll {
				if !hiddenSet[p.ID] {
					visibleProps = append(visibleProps, p)
				}
			}
			if hiddenSet[viewSysPropTags] {
				showTags = false
			} else if shownSet[viewSysPropTags] {
				showTags = true
			}
			if hiddenSet[viewSysPropEdited] {
				showEdited = false
			} else if shownSet[viewSysPropEdited] {
				showEdited = true
			}
			if hiddenSet[viewSysPropCreated] {
				showCreated = false
			} else if shownSet[viewSysPropCreated] {
				showCreated = true
			}
			return visibleProps, hiddenSet, showTags, showEdited, showCreated
		}
	}

	if strings.HasPrefix(raw, "[") {
		var legacyIDs []string
		if json.Unmarshal([]byte(raw), &legacyIDs) == nil {
			if len(legacyIDs) == 0 {
				visibleProps = append(visibleProps, allProps...)
				return visibleProps, hiddenSet, showTags, showEdited, showCreated
			}
			allow := make(map[string]bool, len(legacyIDs))
			for _, id := range legacyIDs {
				allow[id] = true
			}
			for _, p := range allProps {
				if allow[p.ID] {
					visibleProps = append(visibleProps, p)
				} else {
					hiddenSet[p.ID] = true
				}
			}
			showTags = allow[viewSysPropTags]
			showEdited = allow[viewSysPropEdited]
			showCreated = allow[viewSysPropCreated]
			return visibleProps, hiddenSet, showTags, showEdited, showCreated
		}
	}

	visibleProps = append(visibleProps, allProps...)
	return visibleProps, hiddenSet, showTags, showEdited, showCreated
}

func buildViewVisiblePropsCfg(
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	hiddenSet map[string]bool,
	showTags bool,
	showEdited bool,
	showCreated bool,
	colWidths map[string]float32,
	colOrder []string,
) json.RawMessage {
	var cfg viewVisiblePropsConfig
	for _, p := range allProps {
		if hiddenSet[p.ID] {
			cfg.Hidden = append(cfg.Hidden, p.ID)
		}
	}
	if showTags {
		cfg.Shown = append(cfg.Shown, viewSysPropTags)
	}
	if !showEdited && sysProps.Edited {
		cfg.Hidden = append(cfg.Hidden, viewSysPropEdited)
	} else if showEdited && !sysProps.Edited {
		cfg.Shown = append(cfg.Shown, viewSysPropEdited)
	}
	if !showCreated && sysProps.Created {
		cfg.Hidden = append(cfg.Hidden, viewSysPropCreated)
	} else if showCreated && !sysProps.Created {
		cfg.Shown = append(cfg.Shown, viewSysPropCreated)
	}
	if len(colWidths) > 0 {
		cfg.ColumnWidths = make(map[string]float32, len(colWidths))
		for k, v := range colWidths {
			if v > 0 {
				cfg.ColumnWidths[k] = float32(math.Round(float64(v)))
			}
		}
	}
	if len(colOrder) > 0 {
		cfg.ColumnOrder = append([]string(nil), colOrder...)
	}
	if len(cfg.Hidden) == 0 && len(cfg.Shown) == 0 && len(cfg.ColumnWidths) == 0 && len(cfg.ColumnOrder) == 0 {
		return json.RawMessage(`[]`)
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(b)
}

func (a *App) ensureRealView(db model.Database, view model.View) (model.View, bool) {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return view, false
	}
	if view.ID != "" && view.ID != "default-table" && !strings.HasPrefix(view.ID, "embed-default-") {
		return view, true
	}
	dbCopy := db.ID
	vType := strings.TrimSpace(view.ViewType)
	if vType == "" {
		vType = "table"
	}
	vName := strings.TrimSpace(view.Name)
	if vName == "" {
		vName = defaultViewTypeName(vType)
	}
	in := noteops.CreateViewInput{
		DatabaseID: &dbCopy,
		Name:       vName,
		ViewType:   vType,
	}
	if raw := strings.TrimSpace(view.FilterJSON); raw != "" {
		in.FilterJSON = json.RawMessage(raw)
	}
	if raw := strings.TrimSpace(view.SortJSON); raw != "" {
		in.SortJSON = json.RawMessage(raw)
	}
	if raw := strings.TrimSpace(view.VisiblePropsJSON); raw != "" {
		in.VisiblePropsJSON = json.RawMessage(raw)
	}
	created, err := ops.CreateView(context.Background(), in)
	if err != nil || created == nil {
		if err != nil {
			a.ToastError("Failed to create view", err.Error())
		}
		return view, false
	}
	cs := a.colState()
	if blockID, ok := strings.CutPrefix(view.ID, "embed-default-"); ok && blockID != "" {
		cs.embedActiveViews[blockID] = created.ID
	} else {
		cs.activeViewID = created.ID
	}
	if cs.viewMenuTargetView == view.ID {
		cs.viewMenuTargetView = created.ID
	}
	if cs.filterOpen {
		for k, v := range cs.filterDrafts {
			if rest, ok := strings.CutPrefix(k, view.ID+":"); ok {
				cs.filterDrafts[created.ID+":"+rest] = v
				delete(cs.filterDrafts, k)
			}
		}
	}
	return *created, true
}

func (a *App) saveViewVisiblePropsJSON(db model.Database, view model.View, rawJSON json.RawMessage) {
	ops := a.st.NoteOps()
	if ops == nil || view.ID == "" {
		return
	}
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.VisiblePropsJSON = string(rawJSON)
		if _, ok := a.ensureRealView(db, view); !ok {
			return
		}
	} else {
		if _, err := ops.UpdateViewVisibleProps(context.Background(), view.ID, rawJSON); err != nil {
			a.ToastError("Failed to update view properties", err.Error())
			return
		}
	}
	_ = a.st.Refresh(context.Background())
}

func (a *App) toggleViewPropertyVisibility(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	propKey string,
) {
	if a.st.NoteOps() == nil || view.ID == "" {
		return
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	switch propKey {
	case viewSysPropTags:
		showTags = !showTags
	case viewSysPropEdited:
		showEdited = !showEdited
	case viewSysPropCreated:
		showCreated = !showCreated
	default:
		if hiddenSet[propKey] {
			delete(hiddenSet, propKey)
		} else {
			hiddenSet[propKey] = true
		}
	}
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, existingCfg.ColumnWidths, existingCfg.ColumnOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

func (a *App) moveViewPropertyOrder(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	propID string,
	delta int,
) {
	if a.st.NoteOps() == nil || view.ID == "" || propID == "" || delta == 0 {
		return
	}
	ordered := orderCollectionPropsForView(view, allProps)
	idx := -1
	for i, p := range ordered {
		if p.ID == propID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	nextIdx := idx + delta
	if nextIdx < 0 || nextIdx >= len(ordered) {
		return
	}
	ordered[idx], ordered[nextIdx] = ordered[nextIdx], ordered[idx]
	nextOrder := make([]string, len(ordered))
	for i, p := range ordered {
		nextOrder[i] = p.ID
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, existingCfg.ColumnWidths, nextOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

func (a *App) toggleCollectionRowSelection(rowID string, orderedRows []noteops.NoteSummary, shiftHeld bool) {
	cs := a.colState()
	if rowID == "" {
		return
	}
	if shiftHeld && cs.lastSelectedRowID != "" && cs.lastSelectedRowID != rowID {
		startIdx, endIdx := -1, -1
		for i, r := range orderedRows {
			if r.ID == cs.lastSelectedRowID {
				startIdx = i
			}
			if r.ID == rowID {
				endIdx = i
			}
		}
		if startIdx >= 0 && endIdx >= 0 {
			if startIdx > endIdx {
				startIdx, endIdx = endIdx, startIdx
			}
			for i := startIdx; i <= endIdx; i++ {
				cs.selectedRows[orderedRows[i].ID] = true
			}
			cs.lastSelectedRowID = rowID
			a.st.Invalidate()
			return
		}
	}
	if cs.selectedRows[rowID] {
		delete(cs.selectedRows, rowID)
	} else {
		cs.selectedRows[rowID] = true
	}
	cs.lastSelectedRowID = rowID
	a.st.Invalidate()
}

func (a *App) persistViewColumnWidth(
	db model.Database,
	view model.View,
	sysProps model.CollectionSystemProps,
	allProps []model.PropertyDefinition,
	colKey string,
	propType string,
	width float32,
) {
	if a.st.NoteOps() == nil || view.ID == "" || colKey == "" {
		return
	}
	_, hiddenSet, showTags, showEdited, showCreated := parseViewVisibleState(view, sysProps, allProps)
	existingCfg := parseViewVisiblePropsConfig(view.VisiblePropsJSON)
	widths := make(map[string]float32, len(existingCfg.ColumnWidths)+1)
	for k, v := range existingCfg.ColumnWidths {
		if v > 0 {
			widths[k] = v
		}
	}
	widths[colKey] = clampCollectionColumnWidth(colKey, propType, width)
	rawJSON := buildViewVisiblePropsCfg(sysProps, allProps, hiddenSet, showTags, showEdited, showCreated, widths, existingCfg.ColumnOrder)
	a.saveViewVisiblePropsJSON(db, view, rawJSON)
}

// --- Data Query Helpers for Active Collection ---

func collectionPropsForDB(snap state.WorkspaceSnapshot, dbID string) []model.PropertyDefinition {
	var out []model.PropertyDefinition
	for _, p := range snap.Properties {
		if p.DeletedAt != nil || p.ID == model.SysPropTagsID {
			continue
		}
		if p.DatabaseID != nil && *p.DatabaseID == dbID {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionViewsForDB(snap state.WorkspaceSnapshot, dbID string) []model.View {
	var out []model.View
	for _, v := range snap.Views {
		if v.DeletedAt != nil {
			continue
		}
		if v.DatabaseID != nil && *v.DatabaseID == dbID {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func collectionRowsForDB(snap state.WorkspaceSnapshot, dbID string) []noteops.NoteSummary {
	var out []noteops.NoteSummary
	for _, n := range snap.Notes {
		if n.DeletedAt != nil {
			continue
		}
		if n.DatabaseID != nil && *n.DatabaseID == dbID {
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func buildPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	res := make(map[string]map[string]model.NotePropertyValue)
	for _, pv := range snap.PropertyValues {
		if pv.DeletedAt != nil {
			continue
		}
		m, ok := res[pv.NoteID]
		if !ok {
			m = make(map[string]model.NotePropertyValue)
			res[pv.NoteID] = m
		}
		m[pv.PropertyID] = pv
	}
	return res
}

func (a *App) cachedPropValueMap(snap state.WorkspaceSnapshot) map[string]map[string]model.NotePropertyValue {
	return a.workspaceIdx(snap).getPropValueMap(snap)
}

// canonicalFilterRulesKey encodes only the row-filtering semantics of viewFilterConfig
// (MatchMode and effective Rules), deliberately stripping UI-only layout keys
// (collapsedCols, hideEmptyCols, groupBy, calendarDateProp) so layout toggles do not
// invalidate cached filtered/sorted row pipelines.
func canonicalFilterRulesKey(cfg viewFilterConfig) string {
	if len(cfg.Rules) == 0 {
		return ""
	}
	var b strings.Builder
	wrote := false
	for _, r := range cfg.Rules {
		if !isFilterRuleEffective(r) {
			continue
		}
		if !wrote {
			mode := strings.ToLower(strings.TrimSpace(cfg.MatchMode))
			if mode != "or" {
				mode = "and"
			}
			b.WriteString(mode)
			wrote = true
		}
		op := strings.TrimSpace(r.Op)
		val := strings.TrimSpace(r.Value)
		b.WriteByte('|')
		b.WriteString(strconv.Itoa(len(r.PropID)))
		b.WriteByte(':')
		b.WriteString(r.PropID)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(op)))
		b.WriteByte(':')
		b.WriteString(op)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(val)))
		b.WriteByte(':')
		b.WriteString(val)
	}
	return b.String()
}

func viewSortedRowsCacheKey(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	dbIdx *dbCollectionIndex,
	activeView model.View,
	filterCfg viewFilterConfig,
) viewSortedRowsKey {
	var propsVerGlobal, propsSig uint64
	if idx != nil {
		propsVerGlobal = idx.propsVerGlobal
	}
	dbID := ""
	if dbIdx != nil {
		dbID = dbIdx.dbID
		propsSig = dbIdx.propsSig
	}
	return viewSortedRowsKey{
		dbID:           dbID,
		notesVer:       snap.NotesVer,
		propsVer:       snap.PropsVerByDB[dbID],
		propsVerGlobal: propsVerGlobal,
		databasesVer:   snap.DatabasesVer,
		propsSig:       propsSig,
		includesHidden: snap.IncludesHidden,
		viewID:         activeView.ID,
		filterRulesKey: canonicalFilterRulesKey(filterCfg),
		sortRaw:        activeView.SortJSON,
	}
}

func (a *App) cachedViewSortedRowsWithVer(
	snap state.WorkspaceSnapshot,
	idx *workspaceIndex,
	dbIdx *dbCollectionIndex,
	activeView model.View,
	filterCfg viewFilterConfig,
	sortRules []viewSortRule,
) ([]noteops.NoteSummary, uint64) {
	cs := a.colState()
	cacheable := snap.Version > 0 && idx != nil && idx.canReuseDBIdx && dbIdx != nil
	var key viewSortedRowsKey
	if cacheable {
		key = viewSortedRowsCacheKey(snap, idx, dbIdx, activeView, filterCfg)
		if entry, ok := cs.cachedViewRows[key]; ok {
			return entry.rows, entry.ver
		}
	}
	filtered := filterCollectionRowsDB(dbIdx.rows, dbIdx.props, nil, filterCfg, dbIdx)
	var rows []noteops.NoteSummary
	if len(sortRules) == 0 {
		// dbIdx.rows is already canonically sorted strictly once by CreatedAt ASC, ID ASC.
		rows = filtered
	} else {
		rows = sortCollectionRowsDB(filtered, dbIdx.props, nil, sortRules, dbIdx)
	}
	if !cacheable {
		return rows, 0
	}
	cs.nextDerivedVer++
	ver := cs.nextDerivedVer
	if cs.cachedViewRows == nil {
		cs.cachedViewRows = make(map[viewSortedRowsKey]cachedSortedRowsEntry, 4)
	} else if len(cs.cachedViewRows) >= maxDerivedRowsCacheEntries {
		for k := range cs.cachedViewRows {
			if k.notesVer != snap.NotesVer || k.includesHidden != snap.IncludesHidden {
				delete(cs.cachedViewRows, k)
			}
		}
		if len(cs.cachedViewRows) >= maxDerivedRowsCacheEntries {
			clear(cs.cachedViewRows)
		}
	}
	cs.cachedViewRows[key] = cachedSortedRowsEntry{rows: rows, ver: ver}
	return rows, ver
}

func (a *App) cachedViewQueryRows(
	snap state.WorkspaceSnapshot,
	dbIdx *dbCollectionIndex,
	viewID string,
	filterCfg viewFilterConfig,
	sortRaw string,
	quickQuery string,
	sortedRows []noteops.NoteSummary,
	sortedVer uint64,
) ([]noteops.NoteSummary, uint64) {
	q := strings.TrimSpace(quickQuery)
	if q == "" || len(sortedRows) == 0 {
		return sortedRows, sortedVer
	}
	cs := a.colState()
	cacheable := snap.Version > 0 && sortedVer > 0 && dbIdx != nil
	var key viewQueryRowsKey
	if cacheable {
		key = viewQueryRowsKey{
			dbID:           dbIdx.dbID,
			viewID:         viewID,
			sortedRowsVer:  sortedVer,
			filterRulesKey: canonicalFilterRulesKey(filterCfg),
			sortRaw:        sortRaw,
			quickQuery:     q,
		}
		if entry, ok := cs.cachedQueryRows[key]; ok {
			return entry.rows, entry.ver
		}
	}
	var props []model.PropertyDefinition
	if dbIdx != nil {
		props = dbIdx.props
	}
	out := filterCollectionRowsByQueryDB(dbIdx, sortedRows, props, q)
	if !cacheable {
		return out, 0
	}
	cs.nextDerivedVer++
	ver := cs.nextDerivedVer
	if cs.cachedQueryRows == nil {
		cs.cachedQueryRows = make(map[viewQueryRowsKey]cachedSortedRowsEntry, 4)
	} else if len(cs.cachedQueryRows) >= maxDerivedRowsCacheEntries {
		clear(cs.cachedQueryRows)
	}
	cs.cachedQueryRows[key] = cachedSortedRowsEntry{rows: out, ver: ver}
	return out, ver
}

func (a *App) cachedViewSortedRows(
	snap state.WorkspaceSnapshot,
	dbID string,
	activeView model.View,
	_ []noteops.NoteSummary,
	_ []model.PropertyDefinition,
	_ map[string]map[string]model.NotePropertyValue,
	filterCfg viewFilterConfig,
	sortRules []viewSortRule,
) []noteops.NoteSummary {
	idx := a.workspaceIdx(snap)
	dbIdx := idx.ensureDBIndex(snap, dbID)
	rows, _ := a.cachedViewSortedRowsWithVer(snap, idx, dbIdx, activeView, filterCfg, sortRules)
	return rows
}

// --- Universal Per-View Multi-Condition Filter & Multi-Rule Sort (FilterJSON & SortJSON) ---

type viewFilterRule struct {
	ID     string `json:"id"`
	PropID string `json:"prop"`  // "__title__", "__created__", "__edited__", or PropertyDefinition.ID
	Op     string `json:"op"`    // "contains", "not_contains", "is", "is_not", "starts_with", "eq", "neq", "gt", "lt", "gte", "lte", "before", "after", "checked", "unchecked", "is_empty", "is_not_empty"
	Value  string `json:"value"` // scalar string, option ID/label, numeric string, or YYYY-MM-DD
}

type viewFilterConfig struct {
	GroupBy          string           `json:"groupBy,omitempty"`
	HideEmptyCols    bool             `json:"hideEmptyCols,omitempty"`
	CollapsedCols    []string         `json:"collapsedCols,omitempty"`
	CalendarDateProp string           `json:"calendarDateProp,omitempty"`
	MatchMode        string           `json:"match,omitempty"` // "and" (default) | "or"
	Rules            []viewFilterRule `json:"rules,omitempty"`
}

type viewSortRule struct {
	PropID string `json:"prop"` // "__title__" | "__edited__" | "__created__" | propID
	Dir    string `json:"dir"`  // "asc" | "desc"
}

type filterFieldMeta struct {
	ID         string
	Name       string
	Kind       string // text | url | email | phone | select | status | multi_select | number | date | created_time | updated_time | checkbox
	Icon       string
	ConfigJSON string
}

type filterOpMeta struct {
	Key   string
	Label string
}

func newFilterRuleID() string {
	raw := strings.ReplaceAll(model.NewUUIDv7(), "-", "")
	if len(raw) >= 12 {
		return "fr_" + raw[len(raw)-10:]
	}
	return "fr_" + raw
}

func parseViewFilterConfig(rawJSON string) viewFilterConfig {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "{}" || raw == "[]" || raw == "null" {
		return viewFilterConfig{MatchMode: "and"}
	}
	var cfg viewFilterConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return viewFilterConfig{MatchMode: "and"}
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		cfg.MatchMode = "or"
	} else {
		cfg.MatchMode = "and"
	}
	for i := range cfg.Rules {
		if strings.TrimSpace(cfg.Rules[i].ID) == "" {
			cfg.Rules[i].ID = fmt.Sprintf("fr_%d", i+1)
		}
	}
	return cfg
}

func encodeViewFilterConfig(cfg viewFilterConfig) json.RawMessage {
	out := viewFilterConfig{
		GroupBy:          strings.TrimSpace(cfg.GroupBy),
		HideEmptyCols:    cfg.HideEmptyCols,
		CollapsedCols:    cfg.CollapsedCols,
		CalendarDateProp: strings.TrimSpace(cfg.CalendarDateProp),
		Rules:            cfg.Rules,
	}
	if strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or" {
		out.MatchMode = "or"
	} else if len(out.Rules) > 0 {
		out.MatchMode = "and"
	}
	if out.GroupBy == "" && !out.HideEmptyCols && len(out.CollapsedCols) == 0 && out.CalendarDateProp == "" && len(out.Rules) == 0 {
		return json.RawMessage(`{}`)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

func parseViewSortRules(rawJSON string) []viewSortRule {
	raw := strings.TrimSpace(rawJSON)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "null" {
		return nil
	}
	var rules []viewSortRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil
	}
	out := make([]viewSortRule, 0, len(rules))
	for _, r := range rules {
		pid := strings.TrimSpace(r.PropID)
		if pid == "" {
			continue
		}
		dir := "asc"
		if strings.ToLower(strings.TrimSpace(r.Dir)) == "desc" {
			dir = "desc"
		}
		out = append(out, viewSortRule{PropID: pid, Dir: dir})
	}
	return out
}

func encodeViewSortRules(rules []viewSortRule) json.RawMessage {
	if len(rules) == 0 {
		return json.RawMessage(`[]`)
	}
	b, err := json.Marshal(rules)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return json.RawMessage(b)
}

func buildCollectionFilterFields(props []model.PropertyDefinition) []filterFieldMeta {
	out := make([]filterFieldMeta, 0, len(props)+4)
	out = append(out, filterFieldMeta{
		ID:   viewSysPropTitle,
		Name: "Name",
		Kind: "text",
		Icon: "file-text",
	})
	hasCustomTags := false
	hasCustomCreated := false
	hasCustomEdited := false
	for _, p := range props {
		if strings.EqualFold(strings.TrimSpace(p.Name), "Tags") {
			hasCustomTags = true
		}
		if p.Type == "created_time" && strings.EqualFold(strings.TrimSpace(p.Name), "Created time") {
			hasCustomCreated = true
		}
		if p.Type == "updated_time" && strings.EqualFold(strings.TrimSpace(p.Name), "Last edited time") {
			hasCustomEdited = true
		}
		out = append(out, filterFieldMeta{
			ID:         p.ID,
			Name:       p.Name,
			Kind:       p.Type,
			Icon:       propTypeIcon(p.Type),
			ConfigJSON: p.ConfigJSON,
		})
	}
	tagsLbl := "Tags"
	if hasCustomTags {
		tagsLbl = "Tags (global)"
	}
	createdLbl := "Created time"
	if hasCustomCreated {
		createdLbl = "Created (system)"
	}
	editedLbl := "Last edited time"
	if hasCustomEdited {
		editedLbl = "Last edited (system)"
	}
	out = append(out,
		filterFieldMeta{
			ID:   viewSysPropTags,
			Name: tagsLbl,
			Kind: "tags",
			Icon: "hash",
		},
		filterFieldMeta{
			ID:   viewSysPropCreated,
			Name: createdLbl,
			Kind: "created_time",
			Icon: "clock",
		},
		filterFieldMeta{
			ID:   viewSysPropEdited,
			Name: editedLbl,
			Kind: "updated_time",
			Icon: "history",
		},
	)
	return out
}

func findFilterFieldMeta(fields []filterFieldMeta, propID string) filterFieldMeta {
	for _, f := range fields {
		if f.ID == propID {
			return f
		}
	}
	if len(fields) > 0 {
		return fields[0]
	}
	return filterFieldMeta{ID: viewSysPropTitle, Name: "Name", Kind: "text", Icon: "file-text"}
}

func filterOpsForKind(kind string) []filterOpMeta {
	switch kind {
	case "select", "status":
		return []filterOpMeta{
			{Key: "is", Label: "is"},
			{Key: "is_not", Label: "is not"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "multi_select", "tags":
		return []filterOpMeta{
			{Key: "contains", Label: "contains"},
			{Key: "not_contains", Label: "does not contain"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "number":
		return []filterOpMeta{
			{Key: "eq", Label: "="},
			{Key: "neq", Label: "≠"},
			{Key: "gt", Label: ">"},
			{Key: "lt", Label: "<"},
			{Key: "gte", Label: "≥"},
			{Key: "lte", Label: "≤"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "date", "created_time", "updated_time":
		return []filterOpMeta{
			{Key: "is", Label: "is"},
			{Key: "before", Label: "is before"},
			{Key: "after", Label: "is after"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	case "checkbox":
		return []filterOpMeta{
			{Key: "checked", Label: "is checked"},
			{Key: "unchecked", Label: "is unchecked"},
		}
	default:
		// text, url, email, phone, __title__
		return []filterOpMeta{
			{Key: "contains", Label: "contains"},
			{Key: "not_contains", Label: "does not contain"},
			{Key: "is", Label: "is"},
			{Key: "is_not", Label: "is not"},
			{Key: "starts_with", Label: "starts with"},
			{Key: "is_empty", Label: "is empty"},
			{Key: "is_not_empty", Label: "is not empty"},
		}
	}
}

func defaultFilterOpForKind(kind string) string {
	ops := filterOpsForKind(kind)
	if len(ops) > 0 {
		return ops[0].Key
	}
	return "contains"
}

func filterOpLabel(kind, op string) string {
	for _, m := range filterOpsForKind(kind) {
		if m.Key == op {
			return m.Label
		}
	}
	return op
}

func isUnaryFilterOp(op string) bool {
	switch op {
	case "is_empty", "is_not_empty", "checked", "unchecked":
		return true
	default:
		return false
	}
}

func isFilterRuleEffective(r viewFilterRule) bool {
	if strings.TrimSpace(r.PropID) == "" || strings.TrimSpace(r.Op) == "" {
		return false
	}
	if isUnaryFilterOp(r.Op) {
		return true
	}
	return strings.TrimSpace(r.Value) != ""
}

func countEffectiveFilterRules(cfg viewFilterConfig) int {
	n := 0
	for _, r := range cfg.Rules {
		if isFilterRuleEffective(r) {
			n++
		}
	}
	return n
}

func hasEffectiveFilters(cfg viewFilterConfig) bool {
	return countEffectiveFilterRules(cfg) > 0
}

func normalizeFilterDateKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return s[:10]
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Format("2006-01-02")
		}
	}
	return s
}

func selectOptionMatchesFilter(opts []collectionPropDraftOption, cellRaw, wantRaw string) bool {
	c := strings.TrimSpace(cellRaw)
	w := strings.TrimSpace(wantRaw)
	if c == "" || w == "" {
		return false
	}
	if strings.EqualFold(c, w) {
		return true
	}
	var cellID, cellLbl, wantID, wantLbl string
	for _, o := range opts {
		if o.ID == c || strings.EqualFold(o.Label, c) {
			cellID = o.ID
			cellLbl = o.Label
		}
		if o.ID == w || strings.EqualFold(o.Label, w) {
			wantID = o.ID
			wantLbl = o.Label
		}
	}
	if cellID != "" && wantID != "" && cellID == wantID {
		return true
	}
	if cellLbl != "" && wantLbl != "" && strings.EqualFold(cellLbl, wantLbl) {
		return true
	}
	return false
}

type preparedFilterRule struct {
	propID      string
	op          string
	want        string
	wantLower   string
	wantDateKey string
	wantTag     string
	wantNum     float64
	wantNumOK   bool
	hasProp     bool
	dbPropIdx   int
	prop        model.PropertyDefinition
	opts        []collectionPropDraftOption
}

func evalPreparedFilterRule(
	row noteops.NoteSummary,
	rowVals map[string]model.NotePropertyValue,
	dbIdx *dbCollectionIndex,
	rowIdx int,
	pr *preparedFilterRule,
) bool {
	getDecoded := func(propID string) decodedCellVal {
		if rowIdx >= 0 && pr.dbPropIdx >= 0 {
			return dbIdx.decodedCellAt(rowIdx, pr.dbPropIdx)
		}
		dv, _ := dbIdx.decodedCell(row.ID, propID)
		return dv
	}
	useDecoded := dbIdx != nil
	op := pr.op
	want := pr.want

	evalText := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		vl := strings.ToLower(trimmed)
		wl := pr.wantLower
		switch op {
		case "contains":
			return strings.Contains(vl, wl)
		case "not_contains":
			return !strings.Contains(vl, wl)
		case "is", "eq":
			return vl == wl
		case "is_not", "neq":
			return vl != wl
		case "starts_with":
			return strings.HasPrefix(vl, wl)
		default:
			return true
		}
	}

	evalDate := func(dateKey string) bool {
		switch op {
		case "is_empty":
			return dateKey == ""
		case "is_not_empty":
			return dateKey != ""
		}
		if pr.wantDateKey == "" {
			return true
		}
		if dateKey == "" {
			return false
		}
		switch op {
		case "is", "eq":
			return dateKey == pr.wantDateKey
		case "before", "lt":
			return dateKey < pr.wantDateKey
		case "after", "gt":
			return dateKey > pr.wantDateKey
		default:
			return true
		}
	}

	switch pr.propID {
	case viewSysPropTitle:
		return evalText(row.Title)
	case viewSysPropTags:
		switch op {
		case "is_empty":
			return len(row.Tags) == 0
		case "is_not_empty":
			return len(row.Tags) > 0
		}
		if pr.wantTag == "" {
			return true
		}
		hasTag := false
		for _, t := range row.Tags {
			if strings.EqualFold(strings.TrimSpace(strings.TrimLeft(t, "#")), pr.wantTag) {
				hasTag = true
				break
			}
		}
		if op == "not_contains" {
			return !hasTag
		}
		return hasTag
	case viewSysPropCreated:
		return evalDate(formatDayKey(row.CreatedAt))
	case viewSysPropEdited:
		return evalDate(formatDayKey(row.UpdatedAt))
	}

	if !pr.hasProp {
		return true
	}
	prop := pr.prop

	switch prop.Type {
	case "created_time":
		return evalDate(formatDayKey(row.CreatedAt))
	case "updated_time":
		return evalDate(formatDayKey(row.UpdatedAt))
	case "date":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue("date", rowVals[prop.ID].ValueJSON)
		}
		return evalDate(normalizeFilterDateKey(txt))
	case "checkbox":
		var b bool
		if useDecoded {
			b = getDecoded(prop.ID).Bool
		} else {
			_, b = decodeCellRawValue("checkbox", rowVals[prop.ID].ValueJSON)
		}
		switch op {
		case "checked":
			return b
		case "unchecked":
			return !b
		case "is":
			return (want == "true" && b) || (want == "false" && !b)
		default:
			return true
		}
	case "select", "status":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
		}
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		matched := selectOptionMatchesFilter(pr.opts, trimmed, want)
		if op == "is_not" || op == "neq" {
			return !matched
		}
		return matched
	case "multi_select":
		var ids []string
		if useDecoded {
			ids = getDecoded(prop.ID).MultiIDs
		} else {
			ids = decodeMultiSelectIDs(rowVals[prop.ID].ValueJSON)
		}
		switch op {
		case "is_empty":
			return len(ids) == 0
		case "is_not_empty":
			return len(ids) > 0
		}
		hasOpt := false
		for _, id := range ids {
			if selectOptionMatchesFilter(pr.opts, id, want) {
				hasOpt = true
				break
			}
		}
		if op == "not_contains" {
			return !hasOpt
		}
		return hasOpt
	case "number":
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue("number", rowVals[prop.ID].ValueJSON)
		}
		trimmed := strings.TrimSpace(txt)
		switch op {
		case "is_empty":
			return trimmed == ""
		case "is_not_empty":
			return trimmed != ""
		}
		if !pr.wantNumOK {
			return true
		}
		gotNum, errGot := strconv.ParseFloat(trimmed, 64)
		if trimmed == "" || errGot != nil {
			return op == "neq" || op == "is_not"
		}
		switch op {
		case "eq", "is":
			return gotNum == pr.wantNum
		case "neq", "is_not":
			return gotNum != pr.wantNum
		case "gt":
			return gotNum > pr.wantNum
		case "lt":
			return gotNum < pr.wantNum
		case "gte":
			return gotNum >= pr.wantNum
		case "lte":
			return gotNum <= pr.wantNum
		default:
			return true
		}
	default:
		// text, url, email, phone
		var txt string
		if useDecoded {
			txt = getDecoded(prop.ID).Text
		} else {
			txt, _ = decodeCellRawValue(prop.Type, rowVals[prop.ID].ValueJSON)
		}
		return evalText(txt)
	}
}

func filterCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	cfg viewFilterConfig,
) []noteops.NoteSummary {
	return filterCollectionRowsDB(rows, props, valMap, cfg, nil)
}

func filterCollectionRowsDB(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	cfg viewFilterConfig,
	dbIdx *dbCollectionIndex,
) []noteops.NoteSummary {
	if len(cfg.Rules) == 0 {
		return rows
	}
	var propByID map[string]model.PropertyDefinition
	if dbIdx != nil && dbIdx.propByID != nil {
		propByID = dbIdx.propByID
	} else {
		propByID = make(map[string]model.PropertyDefinition, len(props))
		for _, p := range props {
			propByID[p.ID] = p
		}
	}
	var parsedOptsCache map[string][]collectionPropDraftOption
	prepared := make([]preparedFilterRule, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		if !isFilterRuleEffective(r) {
			continue
		}
		op := strings.TrimSpace(r.Op)
		want := strings.TrimSpace(r.Value)
		pr := preparedFilterRule{
			propID:      r.PropID,
			op:          op,
			want:        want,
			wantLower:   strings.ToLower(want),
			wantDateKey: normalizeFilterDateKey(want),
			wantTag:     strings.TrimSpace(strings.TrimLeft(want, "#")),
			dbPropIdx:   -1,
		}
		if p, ok := propByID[r.PropID]; ok {
			pr.hasProp = true
			pr.prop = p
			if dbIdx != nil {
				pr.dbPropIdx = dbIdx.propIndex(p.ID)
			}
			if p.Type == "number" && op != "is_empty" && op != "is_not_empty" {
				if num, err := strconv.ParseFloat(want, 64); err == nil {
					pr.wantNum = num
					pr.wantNumOK = true
				}
			} else if isOptionBasedPropType(p.Type) && op != "is_empty" && op != "is_not_empty" {
				if dbIdx != nil {
					if meta, okm := dbIdx.propMeta[p.ID]; okm && meta.HasOptions {
						pr.opts = meta.Options
					}
				}
				if pr.opts == nil {
					if parsedOptsCache == nil {
						parsedOptsCache = make(map[string][]collectionPropDraftOption, 4)
					}
					opts, cached := parsedOptsCache[p.ID]
					if !cached {
						opts = parsePropertyOptionsOrdered(p.ConfigJSON)
						parsedOptsCache[p.ID] = opts
					}
					pr.opts = opts
				}
			}
		}
		prepared = append(prepared, pr)
	}
	if len(prepared) == 0 {
		return rows
	}
	isOR := strings.ToLower(strings.TrimSpace(cfg.MatchMode)) == "or"
	out := make([]noteops.NoteSummary, 0, len(rows))
	sameSlice := dbIdx != nil && len(rows) == len(dbIdx.rows) && len(rows) > 0 && &rows[0] == &dbIdx.rows[0]
	for i, row := range rows {
		var rowVals map[string]model.NotePropertyValue
		rowIdx := -1
		if dbIdx != nil {
			if sameSlice {
				rowIdx = i
			} else {
				rowIdx = dbIdx.rowIndex(row.ID)
			}
		} else {
			rowVals = valMap[row.ID]
		}
		matched := !isOR
		for pi := range prepared {
			ok := evalPreparedFilterRule(row, rowVals, dbIdx, rowIdx, &prepared[pi])
			if isOR {
				if ok {
					matched = true
					break
				}
			} else if !ok {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, row)
		}
	}
	return out
}

type colSortKeyKind uint8

const (
	colSortNone colSortKeyKind = iota
	colSortTitle
	colSortStrEmptyLast
	colSortInt
	colSortBool
	colSortNumEmptyLast
)

type colSortKey struct {
	empty bool
	str   string
	raw   string
	i64   int64
	f64   float64
	f64OK bool
	b     bool
}

type preparedSortRule struct {
	propID    string
	desc      bool
	kind      colSortKeyKind
	dbPropIdx int
	prop      model.PropertyDefinition
	hasMeta   bool
	meta      parsedPropMeta
	opts      []collectionPropDraftOption
}

func sortCollectionRows(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	sortRules []viewSortRule,
) []noteops.NoteSummary {
	return sortCollectionRowsDB(rows, props, valMap, sortRules, nil)
}

func sortCollectionRowsDB(
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	valMap map[string]map[string]model.NotePropertyValue,
	sortRules []viewSortRule,
	dbIdx *dbCollectionIndex,
) []noteops.NoteSummary {
	if len(rows) <= 1 {
		return append([]noteops.NoteSummary(nil), rows...)
	}
	if len(sortRules) == 0 {
		out := append([]noteops.NoteSummary(nil), rows...)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].CreatedAt != out[j].CreatedAt {
				return out[i].CreatedAt < out[j].CreatedAt
			}
			return out[i].ID < out[j].ID
		})
		return out
	}

	var propByID map[string]model.PropertyDefinition
	if dbIdx != nil && dbIdx.propByID != nil {
		propByID = dbIdx.propByID
	} else {
		propByID = make(map[string]model.PropertyDefinition, len(props))
		for _, p := range props {
			propByID[p.ID] = p
		}
	}
	useDecoded := dbIdx != nil
	var fallbackOpts map[string][]collectionPropDraftOption

	ruleCount := len(sortRules)
	prepRules := make([]preparedSortRule, ruleCount)
	for ri, sr := range sortRules {
		pr := preparedSortRule{
			propID:    sr.PropID,
			desc:      sr.Dir == "desc",
			dbPropIdx: -1,
		}
		switch sr.PropID {
		case viewSysPropTitle:
			pr.kind = colSortTitle
		case viewSysPropTags:
			pr.kind = colSortStrEmptyLast
		case viewSysPropCreated, viewSysPropEdited:
			pr.kind = colSortInt
		default:
			if p, ok := propByID[sr.PropID]; ok {
				pr.prop = p
				if useDecoded {
					pr.dbPropIdx = dbIdx.propIndex(p.ID)
				}
				switch p.Type {
				case "created_time", "updated_time":
					pr.kind = colSortInt
				case "checkbox":
					pr.kind = colSortBool
				case "number":
					pr.kind = colSortNumEmptyLast
				case "select", "status", "multi_select":
					pr.kind = colSortStrEmptyLast
					if useDecoded {
						if m, okm := dbIdx.propMeta[p.ID]; okm && m.HasOptions {
							pr.meta = m
							pr.hasMeta = true
						}
					}
					if !pr.hasMeta {
						if fallbackOpts == nil {
							fallbackOpts = make(map[string][]collectionPropDraftOption, 4)
						}
						opts, ok2 := fallbackOpts[p.ID]
						if !ok2 {
							opts = parsePropertyOptionsOrdered(p.ConfigJSON)
							fallbackOpts[p.ID] = opts
						}
						pr.opts = opts
					}
				default:
					pr.kind = colSortStrEmptyLast
				}
			}
		}
		prepRules[ri] = pr
	}

	// Schwartzian transform: decode and normalize sort keys ONCE per row before sorting.
	keys := make([]colSortKey, len(rows)*ruleCount)
	var msLbls []string
	sameSlice := useDecoded && len(rows) == len(dbIdx.rows) && &rows[0] == &dbIdx.rows[0]
	for rowIdx, row := range rows {
		dbRowIdx := -1
		var rowVals map[string]model.NotePropertyValue
		if useDecoded {
			if sameSlice {
				dbRowIdx = rowIdx
			} else {
				dbRowIdx = dbIdx.rowIndex(row.ID)
			}
		} else {
			rowVals = valMap[row.ID]
		}
		base := rowIdx * ruleCount
		for ri := range prepRules {
			pr := &prepRules[ri]
			var k colSortKey
			switch pr.propID {
			case viewSysPropTitle:
				k.str = strings.ToLower(strings.TrimSpace(row.Title))
				k.raw = row.Title
			case viewSysPropTags:
				if len(row.Tags) == 0 {
					k.empty = true
				} else {
					k.str = strings.ToLower(strings.Join(row.Tags, ","))
				}
			case viewSysPropCreated:
				k.i64 = row.CreatedAt
			case viewSysPropEdited:
				k.i64 = row.UpdatedAt
			default:
				if pr.kind == colSortNone {
					break
				}
				p := pr.prop
				var dv decodedCellVal
				if useDecoded {
					if dbRowIdx >= 0 && pr.dbPropIdx >= 0 {
						dv = dbIdx.decodedCellAt(dbRowIdx, pr.dbPropIdx)
					} else {
						dv, _ = dbIdx.decodedCell(row.ID, p.ID)
					}
				}
				switch p.Type {
				case "created_time":
					k.i64 = row.CreatedAt
				case "updated_time":
					k.i64 = row.UpdatedAt
				case "checkbox":
					if useDecoded {
						k.b = dv.Bool
					} else {
						_, k.b = decodeCellRawValue("checkbox", rowVals[p.ID].ValueJSON)
					}
				case "number":
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue("number", rowVals[p.ID].ValueJSON)
					}
					txt = strings.TrimSpace(txt)
					if txt == "" {
						k.empty = true
					} else {
						k.raw = txt
						if f, err := strconv.ParseFloat(txt, 64); err == nil {
							k.f64 = f
							k.f64OK = true
						}
					}
				case "date":
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue("date", rowVals[p.ID].ValueJSON)
					}
					d := normalizeFilterDateKey(txt)
					if d == "" {
						k.empty = true
					} else {
						k.str = d
					}
				case "select", "status":
					var lbl string
					if useDecoded && pr.hasMeta {
						lbl = dv.DisplayText
					} else {
						var txt string
						if useDecoded {
							txt = dv.Text
						} else {
							txt, _ = decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON)
						}
						if pr.hasMeta {
							lbl, _ = pr.meta.resolveDisplay(txt)
						} else {
							lbl, _ = resolveSelectOptionDisplay(pr.opts, txt)
						}
					}
					if lbl == "" {
						k.empty = true
					} else {
						k.str = strings.ToLower(lbl)
					}
				case "multi_select":
					if useDecoded && pr.hasMeta {
						if len(dv.MultiIDs) == 0 {
							k.empty = true
						} else {
							msLbls = msLbls[:0]
							for _, b := range dv.MultiBadges {
								if b.Label != "" {
									msLbls = append(msLbls, strings.ToLower(b.Label))
								}
							}
							k.str = strings.Join(msLbls, ",")
						}
					} else {
						var ids []string
						if useDecoded {
							ids = dv.MultiIDs
						} else {
							ids = decodeMultiSelectIDs(rowVals[p.ID].ValueJSON)
						}
						if len(ids) == 0 {
							k.empty = true
						} else {
							msLbls = msLbls[:0]
							for _, id := range ids {
								var l string
								if pr.hasMeta {
									l, _ = pr.meta.resolveDisplay(id)
								} else {
									l, _ = resolveSelectOptionDisplay(pr.opts, id)
								}
								if l != "" {
									msLbls = append(msLbls, strings.ToLower(l))
								}
							}
							k.str = strings.Join(msLbls, ",")
						}
					}
				default:
					var txt string
					if useDecoded {
						txt = dv.Text
					} else {
						txt, _ = decodeCellRawValue(p.Type, rowVals[p.ID].ValueJSON)
					}
					txt = strings.TrimSpace(txt)
					if txt == "" {
						k.empty = true
					} else {
						k.str = strings.ToLower(txt)
					}
				}
			}
			keys[base+ri] = k
		}
	}

	order := make([]int, len(rows))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		ia, ib := order[i], order[j]
		baseA, baseB := ia*ruleCount, ib*ruleCount
		for ri := range prepRules {
			pr := &prepRules[ri]
			if pr.kind == colSortNone {
				continue
			}
			ka, kb := &keys[baseA+ri], &keys[baseB+ri]
			var cmp int
			switch pr.kind {
			case colSortTitle:
				if ka.str != kb.str {
					cmp = strings.Compare(ka.str, kb.str)
				} else {
					cmp = strings.Compare(ka.raw, kb.raw)
				}
			case colSortStrEmptyLast:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					cmp = strings.Compare(ka.str, kb.str)
				}
			case colSortInt:
				if ka.i64 < kb.i64 {
					cmp = -1
				} else if ka.i64 > kb.i64 {
					cmp = 1
				}
			case colSortBool:
				if ka.b != kb.b {
					if !ka.b {
						cmp = -1
					} else {
						cmp = 1
					}
				}
			case colSortNumEmptyLast:
				if ka.empty != kb.empty {
					return !ka.empty
				}
				if !ka.empty {
					if ka.f64OK && kb.f64OK {
						if ka.f64 < kb.f64 {
							cmp = -1
						} else if ka.f64 > kb.f64 {
							cmp = 1
						}
					} else {
						cmp = strings.Compare(ka.raw, kb.raw)
					}
				}
			}
			if cmp != 0 {
				if pr.desc {
					return cmp > 0
				}
				return cmp < 0
			}
		}
		ra, rb := &rows[ia], &rows[ib]
		if ra.CreatedAt != rb.CreatedAt {
			return ra.CreatedAt < rb.CreatedAt
		}
		return ra.ID < rb.ID
	})

	out := make([]noteops.NoteSummary, len(rows))
	for i, src := range order {
		out[i] = rows[src]
	}
	return out
}

func (a *App) saveViewFilterConfig(db model.Database, view model.View, cfg viewFilterConfig) {
	_ = a.saveViewFilterConfigOK(db, view, cfg)
}

func (a *App) saveViewFilterConfigOK(db model.Database, view model.View, cfg viewFilterConfig) bool {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return false
	}
	raw := encodeViewFilterConfig(cfg)
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.FilterJSON = string(raw)
		if _, ok := a.ensureRealView(db, view); !ok {
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		FilterJSON: &raw,
	}); err != nil {
		a.ToastError("Failed to save view filter", err.Error())
		return false
	}
	_ = a.st.Refresh(context.Background())
	return true
}

func mergeCollectionFilterDrafts(drafts map[string]string, viewID string, cfg *viewFilterConfig) bool {
	if len(drafts) == 0 || cfg == nil {
		return false
	}
	changed := false
	for i := range cfg.Rules {
		dk := viewID + ":" + cfg.Rules[i].ID
		if draft, ok := drafts[dk]; ok && draft != cfg.Rules[i].Value {
			cfg.Rules[i].Value = draft
			changed = true
		}
	}
	return changed
}

func (a *App) flushPendingFilterDrafts() {
	cs := a.colState()
	if len(cs.filterDrafts) == 0 || cs.filterActiveDB.ID == "" {
		return
	}
	db := cs.filterActiveDB
	activeView := cs.filterActiveView
	if latest, ok := a.st.FindDatabaseAny(db.ID); ok {
		db = latest
	}
	next := parseViewFilterConfig(activeView.FilterJSON)
	for _, v := range collectionViewsForDB(a.st.Snapshot(), db.ID) {
		if v.ID == activeView.ID {
			activeView = v
			next = parseViewFilterConfig(v.FilterJSON)
			break
		}
	}
	if mergeCollectionFilterDrafts(cs.filterDrafts, activeView.ID, &next) {
		a.saveViewFilterConfig(db, activeView, next)
	}
}

func (a *App) clearViewFilters(db model.Database, view model.View) {
	prevCfg := parseViewFilterConfig(view.FilterJSON)
	prevRules := append([]viewFilterRule(nil), prevCfg.Rules...)
	cfg := prevCfg
	cfg.Rules = nil
	cfg.MatchMode = "and"
	if !a.saveViewFilterConfigOK(db, view, cfg) {
		return
	}
	clear(a.colState().filterDrafts)
	if len(prevRules) > 0 {
		prevCfg.Rules = prevRules
		dbCopy := db
		viewCopy := view
		a.ToastUndo("Cleared filter rules", func() {
			a.saveViewFilterConfig(dbCopy, viewCopy, prevCfg)
		})
	}
}

func (a *App) saveViewSortRules(db model.Database, view model.View, rules []viewSortRule) {
	_ = a.saveViewSortRulesOK(db, view, rules)
}

func (a *App) saveViewSortRulesOK(db model.Database, view model.View, rules []viewSortRule) bool {
	ops := a.st.NoteOps()
	if ops == nil || db.ID == "" {
		return false
	}
	raw := encodeViewSortRules(rules)
	if view.ID == "default-table" || strings.HasPrefix(view.ID, "embed-default-") {
		view.SortJSON = string(raw)
		if _, ok := a.ensureRealView(db, view); !ok {
			return false
		}
		_ = a.st.Refresh(context.Background())
		return true
	}
	if _, err := ops.UpdateView(context.Background(), view.ID, noteops.UpdateViewInput{
		SortJSON: &raw,
	}); err != nil {
		a.ToastError("Failed to save view sort", err.Error())
		return false
	}
	_ = a.st.Refresh(context.Background())
	return true
}

func (a *App) clearViewSorts(db model.Database, view model.View) {
	prevRules := parseViewSortRules(view.SortJSON)
	if !a.saveViewSortRulesOK(db, view, nil) {
		return
	}
	if len(prevRules) > 0 {
		rulesCopy := append([]viewSortRule(nil), prevRules...)
		dbCopy := db
		viewCopy := view
		a.ToastUndo("Cleared sort rules", func() {
			a.saveViewSortRules(dbCopy, viewCopy, rulesCopy)
		})
	}
}

func filterCollectionRowsByQueryDB(
	dbIdx *dbCollectionIndex,
	rows []noteops.NoteSummary,
	props []model.PropertyDefinition,
	query string,
) []noteops.NoteSummary {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || len(rows) == 0 {
		return rows
	}
	out := make([]noteops.NoteSummary, 0, len(rows))
	var propIdxBuf [32]int
	propIdxs := propIdxBuf[:0]
	if dbIdx != nil {
		for _, p := range props {
			propIdxs = append(propIdxs, dbIdx.propIndex(p.ID))
		}
	}
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.Title), q) || strings.Contains(strings.ToLower(r.Excerpt), q) {
			out = append(out, r)
			continue
		}
		matched := false
		for _, tag := range r.Tags {
			if strings.Contains(strings.ToLower(tag), q) {
				matched = true
				break
			}
		}
		if !matched && dbIdx != nil {
			dbRowIdx := dbIdx.rowIndex(r.ID)
			for i, p := range props {
				var dv decodedCellVal
				var ok bool
				if dbRowIdx >= 0 && propIdxs[i] >= 0 {
					dv = dbIdx.decodedCellAt(dbRowIdx, propIdxs[i])
					ok = dv.HasValue
				} else {
					dv, ok = dbIdx.decodedCell(r.ID, p.ID)
				}
				if !ok {
					continue
				}
				if dv.Text != "" && strings.Contains(strings.ToLower(dv.Text), q) {
					matched = true
					break
				}
				if (p.Type == "select" || p.Type == "status") && dv.DisplayText != "" && strings.Contains(strings.ToLower(dv.DisplayText), q) {
					matched = true
					break
				}
				if p.Type == "multi_select" {
					for _, b := range dv.MultiBadges {
						if b.Label != "" && strings.Contains(strings.ToLower(b.Label), q) {
							matched = true
							break
						}
					}
					if matched {
						break
					}
				}
			}
		}
		if matched {
			out = append(out, r)
		}
	}
	return out
}
