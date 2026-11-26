package yjsutil

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf16"
)

// Yjs v1 struct and content reference IDs (matching yjs 13.x).
const (
	structGC   byte = 0
	structSkip byte = 10

	contentDeleted byte = 1
	contentJSON    byte = 2
	contentBinary  byte = 3
	contentString  byte = 4
	contentEmbed   byte = 5
	contentFormat  byte = 6
	contentType    byte = 7
	contentAny     byte = 8
	contentDoc     byte = 9

	bitHasOrigin      byte = 0x80 // BIT8
	bitHasRightOrigin byte = 0x40 // BIT7
	bitHasParentSub   byte = 0x20 // BIT6
	bits5Mask         byte = 0x1f

	typeRefArray       uint64 = 0
	typeRefMap         uint64 = 1
	typeRefText        uint64 = 2
	typeRefXmlElement  uint64 = 3
	typeRefXmlFragment uint64 = 4
	typeRefXmlHook     uint64 = 5
	typeRefXmlText     uint64 = 6
)

// ID uniquely identifies a Yjs struct position (clientID, clock).
type ID struct {
	Client uint64
	Clock  uint64
}

func idsEqual(a, b *ID) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Client == b.Client && a.Clock == b.Clock
}

// AbstractType represents a Yjs shared type (Y.XmlFragment, Y.XmlElement, Y.XmlText, etc.).
type AbstractType struct {
	RootName string
	TypeRef  uint64
	NodeName string
	Item     *Item
	Start    *Item
	Map      map[string]*Item
}

func newAbstractType(rootName string, typeRef uint64, nodeName string) *AbstractType {
	return &AbstractType{
		RootName: rootName,
		TypeRef:  typeRef,
		NodeName: nodeName,
		Map:      make(map[string]*Item),
	}
}

// GetAttribute returns the current (non-deleted) attribute value for key, if any.
func (t *AbstractType) GetAttribute(key string) (any, bool) {
	if t == nil {
		return nil, false
	}
	item, ok := t.Map[key]
	if !ok || item == nil || item.Deleted {
		return nil, false
	}
	if item.Content == nil {
		return nil, false
	}
	switch item.Content.Kind {
	case contentAny:
		if len(item.Content.AnyVals) > 0 {
			return item.Content.AnyVals[len(item.Content.AnyVals)-1], true
		}
	case contentString:
		return item.Content.Str, true
	case contentJSON:
		if len(item.Content.JSONVals) > 0 {
			return item.Content.JSONVals[len(item.Content.JSONVals)-1], true
		}
	}
	return nil, false
}

// LastItem returns the rightmost item in this type's sequence list (including deleted items).
func (t *AbstractType) LastItem() *Item {
	if t == nil || t.Start == nil {
		return nil
	}
	curr := t.Start
	for curr.Right != nil {
		curr = curr.Right
	}
	return curr
}

// Content holds the decoded payload of a Yjs Item.
type Content struct {
	Kind     byte
	Length   uint64
	Str      string
	Type     *AbstractType
	AnyVals  []any
	JSONVals []string
	Binary   []byte
	Embed    string
	FmtKey   string
	FmtVal   string
	DocGUID  string
	DocOpts  any
}

func (c *Content) split(offset uint64) (*Content, *Content) {
	if offset == 0 || offset >= c.Length {
		return c, nil
	}
	switch c.Kind {
	case contentString:
		u16 := utf16.Encode([]rune(c.Str))
		if offset >= uint64(len(u16)) {
			return c, nil
		}
		leftStr := string(utf16.Decode(u16[:offset]))
		rightStr := string(utf16.Decode(u16[offset:]))
		return &Content{
			Kind:   contentString,
			Length: offset,
			Str:    leftStr,
		}, &Content{
			Kind:   contentString,
			Length: uint64(len(u16)) - offset,
			Str:    rightStr,
		}
	case contentAny:
		leftVals := append([]any(nil), c.AnyVals[:offset]...)
		rightVals := append([]any(nil), c.AnyVals[offset:]...)
		return &Content{
			Kind:    contentAny,
			Length:  uint64(len(leftVals)),
			AnyVals: leftVals,
		}, &Content{
			Kind:    contentAny,
			Length:  uint64(len(rightVals)),
			AnyVals: rightVals,
		}
	case contentJSON:
		leftVals := append([]string(nil), c.JSONVals[:offset]...)
		rightVals := append([]string(nil), c.JSONVals[offset:]...)
		return &Content{
			Kind:     contentJSON,
			Length:   uint64(len(leftVals)),
			JSONVals: leftVals,
		}, &Content{
			Kind:     contentJSON,
			Length:   uint64(len(rightVals)),
			JSONVals: rightVals,
		}
	case contentDeleted:
		return &Content{
			Kind:   contentDeleted,
			Length: offset,
		}, &Content{
			Kind:   contentDeleted,
			Length: c.Length - offset,
		}
	default:
		return c, nil
	}
}

// Item represents one integrated struct (Item, GC, or Skip) in a Yjs Doc.
type Item struct {
	ID      ID
	Length  uint64
	IsGC    bool
	IsSkip  bool
	Deleted bool

	Origin       *ID
	RightOrigin  *ID
	ParentYKey   string
	ParentItemID *ID
	ParentSub    *string

	Parent *AbstractType
	Left   *Item
	Right  *Item

	Content *Content
}

// LastID returns the ID of the rightmost clock unit covered by this Item.
func (it *Item) LastID() ID {
	if it.Length <= 1 {
		return it.ID
	}
	return ID{Client: it.ID.Client, Clock: it.ID.Clock + it.Length - 1}
}

type deleteRange struct {
	clock  uint64
	length uint64
}

// Doc is a pure-Go in-memory Yjs v1 document model capable of decoding real Yjs v1
// snapshots/updates, integrating YATA items, applying DeleteSets, and inspecting
// Y.XmlFragment('content') trees.
type Doc struct {
	Share   map[string]*AbstractType
	Clients map[uint64][]*Item
}

// NewDoc creates an empty Yjs Doc.
func NewDoc() *Doc {
	return &Doc{
		Share:   make(map[string]*AbstractType),
		Clients: make(map[uint64][]*Item),
	}
}

func (d *Doc) getOrCreateRoot(name string) *AbstractType {
	if t, ok := d.Share[name]; ok {
		return t
	}
	t := newAbstractType(name, typeRefXmlFragment, "")
	d.Share[name] = t
	return t
}

func (d *Doc) clientState(client uint64) uint64 {
	structs := d.Clients[client]
	if len(structs) == 0 {
		return 0
	}
	last := structs[len(structs)-1]
	return last.ID.Clock + last.Length
}

func (d *Doc) findIndex(client uint64, clock uint64) (int, bool) {
	structs := d.Clients[client]
	if len(structs) == 0 {
		return 0, false
	}
	lo, hi := 0, len(structs)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		s := structs[mid]
		if clock < s.ID.Clock {
			hi = mid - 1
		} else if clock >= s.ID.Clock+s.Length {
			lo = mid + 1
		} else {
			return mid, true
		}
	}
	return lo, false
}

func (d *Doc) getItem(id ID) *Item {
	idx, ok := d.findIndex(id.Client, id.Clock)
	if !ok {
		return nil
	}
	return d.Clients[id.Client][idx]
}

func (d *Doc) splitStructAt(client uint64, idx int, offset uint64) (*Item, *Item) {
	structs := d.Clients[client]
	it := structs[idx]
	if offset == 0 || offset >= it.Length {
		return it, nil
	}
	if it.IsGC || it.IsSkip {
		right := &Item{
			ID:      ID{Client: it.ID.Client, Clock: it.ID.Clock + offset},
			Length:  it.Length - offset,
			IsGC:    it.IsGC,
			IsSkip:  it.IsSkip,
			Deleted: true,
		}
		it.Length = offset
		structs = append(structs, nil)
		copy(structs[idx+2:], structs[idx+1:])
		structs[idx+1] = right
		d.Clients[client] = structs
		return it, right
	}

	leftContent, rightContent := it.Content.split(offset)
	if rightContent == nil {
		return it, nil
	}
	origLast := ID{Client: it.ID.Client, Clock: it.ID.Clock + offset - 1}
	right := &Item{
		ID:          ID{Client: it.ID.Client, Clock: it.ID.Clock + offset},
		Length:      rightContent.Length,
		Deleted:     it.Deleted,
		Origin:      &origLast,
		RightOrigin: it.RightOrigin,
		Parent:      it.Parent,
		ParentSub:   it.ParentSub,
		Left:        it,
		Right:       it.Right,
		Content:     rightContent,
	}
	if it.Right != nil {
		it.Right.Left = right
	}
	it.Content = leftContent
	it.Length = leftContent.Length
	it.Right = right
	if it.Parent != nil && it.ParentSub != nil && it.Parent.Map[*it.ParentSub] == it {
		it.Parent.Map[*it.ParentSub] = right
	}

	structs = append(structs, nil)
	copy(structs[idx+2:], structs[idx+1:])
	structs[idx+1] = right
	d.Clients[client] = structs
	return it, right
}

func (d *Doc) getItemCleanStart(id ID) *Item {
	idx, ok := d.findIndex(id.Client, id.Clock)
	if !ok {
		return nil
	}
	it := d.Clients[id.Client][idx]
	if it.ID.Clock < id.Clock {
		_, right := d.splitStructAt(id.Client, idx, id.Clock-it.ID.Clock)
		return right
	}
	return it
}

func (d *Doc) getItemCleanEnd(id ID) *Item {
	idx, ok := d.findIndex(id.Client, id.Clock)
	if !ok {
		return nil
	}
	it := d.Clients[id.Client][idx]
	if it.ID.Clock+it.Length-1 > id.Clock {
		left, _ := d.splitStructAt(id.Client, idx, id.Clock-it.ID.Clock+1)
		return left
	}
	return it
}

func (d *Doc) addStruct(it *Item) {
	structs := d.Clients[it.ID.Client]
	if len(structs) == 0 {
		d.Clients[it.ID.Client] = []*Item{it}
		return
	}
	last := structs[len(structs)-1]
	if last.ID.Clock+last.Length <= it.ID.Clock {
		d.Clients[it.ID.Client] = append(structs, it)
		return
	}
	// Insert in sorted clock order if gaps existed (e.g. Skip structs).
	pos := sort.Search(len(structs), func(i int) bool {
		return structs[i].ID.Clock >= it.ID.Clock
	})
	structs = append(structs, nil)
	copy(structs[pos+1:], structs[pos:])
	structs[pos] = it
	d.Clients[it.ID.Client] = structs
}

// ApplyUpdate decodes a standard Yjs v1 binary update and integrates its structs and deletes.
func (d *Doc) ApplyUpdate(update []byte) error {
	if len(update) == 0 {
		return nil
	}
	dec := NewDecoder(update)
	numClients, err := dec.ReadVarUint()
	if err != nil {
		return err
	}

	type clientQueue struct {
		client uint64
		items  []*Item
		idx    int
	}
	queues := make(map[uint64]*clientQueue, numClients)
	clientOrder := make([]uint64, 0, numClients)

	for i := uint64(0); i < numClients; i++ {
		numStructs, err := dec.ReadVarUint()
		if err != nil {
			return err
		}
		client, err := dec.ReadVarUint()
		if err != nil {
			return err
		}
		clock, err := dec.ReadVarUint()
		if err != nil {
			return err
		}
		items := make([]*Item, 0, numStructs)
		for j := uint64(0); j < numStructs; j++ {
			info, err := dec.ReadUint8()
			if err != nil {
				return err
			}
			tag := info & bits5Mask
			switch tag {
			case structGC:
				length, err := dec.ReadVarUint()
				if err != nil {
					return err
				}
				items = append(items, &Item{
					ID:      ID{Client: client, Clock: clock},
					Length:  length,
					IsGC:    true,
					Deleted: true,
				})
				clock += length
			case structSkip:
				length, err := dec.ReadVarUint()
				if err != nil {
					return err
				}
				items = append(items, &Item{
					ID:      ID{Client: client, Clock: clock},
					Length:  length,
					IsSkip:  true,
					Deleted: true,
				})
				clock += length
			default:
				it, err := readDecodedItem(dec, client, clock, info)
				if err != nil {
					return err
				}
				items = append(items, it)
				clock += it.Length
			}
		}
		queues[client] = &clientQueue{client: client, items: items}
		clientOrder = append(clientOrder, client)
	}

	// Read DeleteSet (may be empty or omitted if stream ends).
	var deletes map[uint64][]deleteRange
	if dec.Remaining() > 0 {
		numDSClients, err := dec.ReadVarUint()
		if err != nil {
			return err
		}
		if numDSClients > 0 {
			deletes = make(map[uint64][]deleteRange, numDSClients)
			for i := uint64(0); i < numDSClients; i++ {
				client, err := dec.ReadVarUint()
				if err != nil {
					return err
				}
				numDel, err := dec.ReadVarUint()
				if err != nil {
					return err
				}
				ranges := make([]deleteRange, 0, numDel)
				for j := uint64(0); j < numDel; j++ {
					dsClock, err := dec.ReadVarUint()
					if err != nil {
						return err
					}
					dsLen, err := dec.ReadVarUint()
					if err != nil {
						return err
					}
					ranges = append(ranges, deleteRange{clock: dsClock, length: dsLen})
				}
				deletes[client] = ranges
			}
		}
	}

	// Integrate structs in dependency order (handling cross-client origin / parent refs).
	// Repeat passes until no further progress can be made.
	for {
		progressed := false
		pending := 0
		for _, client := range clientOrder {
			q := queues[client]
			for q.idx < len(q.items) {
				it := q.items[q.idx]
				state := d.clientState(client)

				if it.IsSkip {
					q.idx++
					progressed = true
					continue
				}
				if it.ID.Clock+it.Length <= state {
					// Already integrated in doc.
					q.idx++
					progressed = true
					continue
				}
				if it.ID.Clock > state {
					// Gap before this struct (cannot integrate sequentially yet).
					pending++
					break
				}
				offset := state - it.ID.Clock
				if !d.canIntegrate(it, offset) {
					pending++
					break
				}
				d.integrateItem(it, offset)
				q.idx++
				progressed = true
			}
		}
		if pending == 0 || !progressed {
			break
		}
	}

	// Apply DeleteSet.
	for client, ranges := range deletes {
		for _, dr := range ranges {
			d.applyDeleteRange(client, dr.clock, dr.length)
		}
	}

	return nil
}

func (d *Doc) canIntegrate(it *Item, offset uint64) bool {
	if it.IsGC || it.IsSkip {
		return true
	}
	if offset == 0 {
		if it.Origin != nil && it.Origin.Clock >= d.clientState(it.Origin.Client) {
			return false
		}
		if it.RightOrigin != nil && it.RightOrigin.Clock >= d.clientState(it.RightOrigin.Client) {
			return false
		}
		if it.Origin == nil && it.RightOrigin == nil && it.ParentItemID != nil {
			if it.ParentItemID.Clock >= d.clientState(it.ParentItemID.Client) {
				return false
			}
		}
	}
	return true
}

func (d *Doc) integrateItem(it *Item, offset uint64) {
	if it.IsGC {
		if offset > 0 {
			it.ID.Clock += offset
			it.Length -= offset
		}
		d.addStruct(it)
		return
	}

	if offset > 0 {
		it.ID.Clock += offset
		_, rightContent := it.Content.split(offset)
		if rightContent == nil {
			return
		}
		it.Content = rightContent
		it.Length = rightContent.Length
		prevID := ID{Client: it.ID.Client, Clock: it.ID.Clock - 1}
		left := d.getItemCleanEnd(prevID)
		it.Left = left
		if left != nil {
			lastID := left.LastID()
			it.Origin = &lastID
			it.Parent = left.Parent
			it.ParentSub = left.ParentSub
		}
	} else {
		if it.Origin != nil {
			it.Left = d.getItemCleanEnd(*it.Origin)
			if it.Left != nil && !it.Left.IsGC {
				it.Parent = it.Left.Parent
				it.ParentSub = it.Left.ParentSub
			}
		}
		if it.RightOrigin != nil {
			it.Right = d.getItemCleanStart(*it.RightOrigin)
			if it.Parent == nil && it.Right != nil && !it.Right.IsGC {
				it.Parent = it.Right.Parent
				it.ParentSub = it.Right.ParentSub
			}
		}
		if it.Parent == nil {
			if it.ParentYKey != "" {
				it.Parent = d.getOrCreateRoot(it.ParentYKey)
			} else if it.ParentItemID != nil {
				parentIt := d.getItem(*it.ParentItemID)
				if parentIt != nil && !parentIt.IsGC && parentIt.Content != nil && parentIt.Content.Type != nil {
					it.Parent = parentIt.Content.Type
				}
			}
		}
	}

	if it.Parent == nil {
		// Parent missing or GC'd: convert to GC struct just like Yjs.
		gc := &Item{
			ID:      it.ID,
			Length:  it.Length,
			IsGC:    true,
			Deleted: true,
		}
		d.addStruct(gc)
		return
	}

	// Exact YATA conflict resolution from yjs Item.prototype.integrate.
	if (it.Left == nil && (it.Right == nil || it.Right.Left != nil)) ||
		(it.Left != nil && it.Left.Right != it.Right) {
		left := it.Left
		var o *Item
		if left != nil {
			o = left.Right
		} else if it.ParentSub != nil {
			o = it.Parent.Map[*it.ParentSub]
			for o != nil && o.Left != nil {
				o = o.Left
			}
		} else {
			o = it.Parent.Start
		}

		conflictingItems := make(map[*Item]struct{})
		itemsBeforeOrigin := make(map[*Item]struct{})

		for o != nil && o != it.Right {
			itemsBeforeOrigin[o] = struct{}{}
			conflictingItems[o] = struct{}{}
			if idsEqual(it.Origin, o.Origin) {
				if o.ID.Client < it.ID.Client {
					left = o
					clear(conflictingItems)
				} else if idsEqual(it.RightOrigin, o.RightOrigin) {
					break
				}
			} else if o.Origin != nil {
				oOriginItem := d.getItem(*o.Origin)
				if _, seen := itemsBeforeOrigin[oOriginItem]; seen {
					if _, inConflict := conflictingItems[oOriginItem]; !inConflict {
						left = o
						clear(conflictingItems)
					}
				} else {
					break
				}
			} else {
				break
			}
			o = o.Right
		}
		it.Left = left
	}

	// Reconnect left/right pointers and update parent Start / Map.
	if it.Left != nil {
		right := it.Left.Right
		it.Right = right
		it.Left.Right = it
	} else {
		var r *Item
		if it.ParentSub != nil {
			r = it.Parent.Map[*it.ParentSub]
			for r != nil && r.Left != nil {
				r = r.Left
			}
		} else {
			r = it.Parent.Start
			it.Parent.Start = it
		}
		it.Right = r
	}

	if it.Right != nil {
		it.Right.Left = it
	} else if it.ParentSub != nil {
		it.Parent.Map[*it.ParentSub] = it
		if it.Left != nil {
			it.Left.Deleted = true
		}
	}

	if it.Content != nil && it.Content.Kind == contentType && it.Content.Type != nil {
		it.Content.Type.Item = it
	}
	if it.Content != nil && it.Content.Kind == contentDeleted {
		it.Deleted = true
	}
	if (it.Parent.Item != nil && it.Parent.Item.Deleted) || (it.ParentSub != nil && it.Right != nil) {
		it.Deleted = true
	}

	d.addStruct(it)
}

func (d *Doc) applyDeleteRange(client, clock, length uint64) {
	if length == 0 {
		return
	}
	end := clock + length
	idx, ok := d.findIndex(client, clock)
	if !ok {
		// Advance to first struct with clock >= delete start.
		structs := d.Clients[client]
		if idx >= len(structs) {
			return
		}
	}
	for {
		structs := d.Clients[client]
		if idx >= len(structs) {
			break
		}
		it := structs[idx]
		if it.ID.Clock >= end {
			break
		}
		if it.ID.Clock < clock {
			d.splitStructAt(client, idx, clock-it.ID.Clock)
			idx++
			continue
		}
		if it.ID.Clock+it.Length > end {
			d.splitStructAt(client, idx, end-it.ID.Clock)
			it = d.Clients[client][idx]
		}
		it.Deleted = true
		idx++
	}
}

func readID(dec *Decoder) (ID, error) {
	c, err := dec.ReadVarUint()
	if err != nil {
		return ID{}, err
	}
	clk, err := dec.ReadVarUint()
	if err != nil {
		return ID{}, err
	}
	return ID{Client: c, Clock: clk}, nil
}

func readDecodedItem(dec *Decoder, client, clock uint64, info byte) (*Item, error) {
	it := &Item{
		ID: ID{Client: client, Clock: clock},
	}
	hasOrigin := (info & bitHasOrigin) != 0
	hasRightOrigin := (info & bitHasRightOrigin) != 0
	cantCopyParentInfo := !hasOrigin && !hasRightOrigin

	if hasOrigin {
		id, err := readID(dec)
		if err != nil {
			return nil, err
		}
		it.Origin = &id
	}
	if hasRightOrigin {
		id, err := readID(dec)
		if err != nil {
			return nil, err
		}
		it.RightOrigin = &id
	}
	if cantCopyParentInfo {
		parentInfo, err := dec.ReadVarUint()
		if err != nil {
			return nil, err
		}
		if parentInfo == 1 {
			key, err := dec.ReadVarString()
			if err != nil {
				return nil, err
			}
			it.ParentYKey = key
		} else {
			pid, err := readID(dec)
			if err != nil {
				return nil, err
			}
			it.ParentItemID = &pid
		}
		if (info & bitHasParentSub) != 0 {
			sub, err := dec.ReadVarString()
			if err != nil {
				return nil, err
			}
			it.ParentSub = &sub
		}
	}

	c, err := readContent(dec, info&bits5Mask)
	if err != nil {
		return nil, err
	}
	it.Content = c
	it.Length = c.Length
	if c.Kind == contentDeleted {
		it.Deleted = true
	}
	return it, nil
}

func readContent(dec *Decoder, tag byte) (*Content, error) {
	switch tag {
	case contentDeleted:
		n, err := dec.ReadVarUint()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentDeleted, Length: n}, nil
	case contentJSON:
		n, err := dec.ReadVarUint()
		if err != nil {
			return nil, err
		}
		vals := make([]string, n)
		for i := uint64(0); i < n; i++ {
			s, err := dec.ReadVarString()
			if err != nil {
				return nil, err
			}
			vals[i] = s
		}
		return &Content{Kind: contentJSON, Length: n, JSONVals: vals}, nil
	case contentBinary:
		b, err := dec.ReadVarBytes()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentBinary, Length: 1, Binary: b}, nil
	case contentString:
		s, err := dec.ReadVarString()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentString, Length: utf16Len(s), Str: s}, nil
	case contentEmbed:
		s, err := dec.ReadVarString()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentEmbed, Length: 1, Embed: s}, nil
	case contentFormat:
		k, err := dec.ReadVarString()
		if err != nil {
			return nil, err
		}
		v, err := dec.ReadVarString()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentFormat, Length: 1, FmtKey: k, FmtVal: v}, nil
	case contentType:
		tref, err := dec.ReadVarUint()
		if err != nil {
			return nil, err
		}
		var nodeName string
		if tref == typeRefXmlElement || tref == typeRefXmlHook {
			nodeName, err = dec.ReadVarString()
			if err != nil {
				return nil, err
			}
		}
		return &Content{
			Kind:   contentType,
			Length: 1,
			Type:   newAbstractType("", tref, nodeName),
		}, nil
	case contentAny:
		n, err := dec.ReadVarUint()
		if err != nil {
			return nil, err
		}
		vals := make([]any, n)
		for i := uint64(0); i < n; i++ {
			v, err := dec.ReadAny()
			if err != nil {
				return nil, err
			}
			vals[i] = v
		}
		return &Content{Kind: contentAny, Length: n, AnyVals: vals}, nil
	case contentDoc:
		guid, err := dec.ReadVarString()
		if err != nil {
			return nil, err
		}
		opts, err := dec.ReadAny()
		if err != nil {
			return nil, err
		}
		return &Content{Kind: contentDoc, Length: 1, DocGUID: guid, DocOpts: opts}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported Yjs content tag %d", errInvalidFormat, tag)
	}
}

// utf16Len computes the JavaScript String.prototype.length (UTF-16 code units).
func utf16Len(s string) uint64 {
	var n uint64
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func randomClientID(exclude map[uint64][]*Item) uint64 {
	for attempt := 0; attempt < 32; attempt++ {
		var b [4]byte
		_, _ = rand.Read(b[:])
		// Keep in non-zero 31-bit unsigned range (identical to yjs clientID generation).
		id := uint64(binary.BigEndian.Uint32(b[:]) & 0x7fffffff)
		if id == 0 {
			id = 1
		}
		if exclude == nil {
			return id
		}
		if _, exists := exclude[id]; !exists {
			return id
		}
	}
	// Deterministic fallback guaranteed unused.
	var maxID uint64 = 1
	for c := range exclude {
		if c >= maxID {
			maxID = c + 1
		}
	}
	return maxID
}

// updateBuilder constructs a contiguous single-client Yjs v1 update starting at clock 0.
type updateBuilder struct {
	clientID uint64
	clock    uint64
	structs  []encodedStruct
}

type encodedStruct struct {
	info         byte
	origin       *ID
	parentYKey   string
	parentItemID *ID
	parentSub    *string
	writeContent func(enc *Encoder)
	length       uint64
}

func newUpdateBuilder(clientID uint64) *updateBuilder {
	return &updateBuilder{clientID: clientID}
}

func (b *updateBuilder) appendXmlElement(parentYKey string, parentItemID *ID, origin *ID, nodeName string) ID {
	id := ID{Client: b.clientID, Clock: b.clock}
	info := contentType
	if origin != nil {
		info |= bitHasOrigin
	}
	b.structs = append(b.structs, encodedStruct{
		info:         info,
		origin:       origin,
		parentYKey:   parentYKey,
		parentItemID: parentItemID,
		length:       1,
		writeContent: func(enc *Encoder) {
			enc.WriteVarUint(typeRefXmlElement)
			enc.WriteVarString(nodeName)
		},
	})
	b.clock++
	return id
}

func (b *updateBuilder) appendXmlText(parentItemID ID, origin *ID) ID {
	id := ID{Client: b.clientID, Clock: b.clock}
	info := contentType
	if origin != nil {
		info |= bitHasOrigin
	}
	pid := parentItemID
	b.structs = append(b.structs, encodedStruct{
		info:         info,
		origin:       origin,
		parentItemID: &pid,
		length:       1,
		writeContent: func(enc *Encoder) {
			enc.WriteVarUint(typeRefXmlText)
		},
	})
	b.clock++
	return id
}

func (b *updateBuilder) appendString(parentItemID ID, text string) ID {
	id := ID{Client: b.clientID, Clock: b.clock}
	length := utf16Len(text)
	if length == 0 {
		return id
	}
	pid := parentItemID
	b.structs = append(b.structs, encodedStruct{
		info:         contentString,
		parentItemID: &pid,
		length:       length,
		writeContent: func(enc *Encoder) {
			enc.WriteVarString(text)
		},
	})
	b.clock += length
	return id
}

func (b *updateBuilder) setAttribute(parentItemID ID, key string, val any) ID {
	id := ID{Client: b.clientID, Clock: b.clock}
	pid := parentItemID
	k := key
	b.structs = append(b.structs, encodedStruct{
		info:         contentAny | bitHasParentSub,
		parentItemID: &pid,
		parentSub:    &k,
		length:       1,
		writeContent: func(enc *Encoder) {
			enc.WriteVarUint(1)
			enc.WriteAny(val)
		},
	})
	b.clock++
	return id
}

func (b *updateBuilder) encode() []byte {
	enc := NewEncoder()
	if len(b.structs) == 0 {
		enc.WriteVarUint(0) // 0 clients
		enc.WriteVarUint(0) // empty delete set
		return enc.Bytes()
	}
	enc.WriteVarUint(1) // 1 client
	enc.WriteVarUint(uint64(len(b.structs)))
	enc.WriteVarUint(b.clientID)
	enc.WriteVarUint(0) // start clock 0

	for _, st := range b.structs {
		enc.WriteUint8(st.info)
		hasOrigin := (st.info & bitHasOrigin) != 0
		if hasOrigin {
			enc.WriteVarUint(st.origin.Client)
			enc.WriteVarUint(st.origin.Clock)
		} else {
			if st.parentYKey != "" {
				enc.WriteVarUint(1)
				enc.WriteVarString(st.parentYKey)
			} else {
				enc.WriteVarUint(0)
				enc.WriteVarUint(st.parentItemID.Client)
				enc.WriteVarUint(st.parentItemID.Clock)
			}
			if (st.info & bitHasParentSub) != 0 {
				enc.WriteVarString(*st.parentSub)
			}
		}
		st.writeContent(enc)
	}
	enc.WriteVarUint(0) // empty DeleteSet
	return enc.Bytes()
}
