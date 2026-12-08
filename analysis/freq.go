//  Copyright (c) 2014 Couchbase, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// 		http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package analysis

import (
	"encoding/binary"
	"slices"
	"unsafe"

	index "github.com/blevesearch/bleve_index_api"
)

func TokenFrequency(tokens TokenStream, arrayPositions []uint64, options index.FieldIndexingOptions) index.TokenFrequencies {
	b := NewTokenFrequencyBuilder(arrayPositions, options, len(tokens))
	b.Add(tokens)
	return b.Frequencies()
}

// keyBytes is the bytes of a term's map key, for its TokenFreq's Term:
// the token's own Term bytes may be a buffer reused for the next chunk
// (AnalyzeInChunks with copyChunks), and the key is a copy already.
// Nothing changes a TokenFreq's Term.
func keyBytes(k string) []byte { return unsafe.Slice(unsafe.StringData(k), len(k)) }

// TokenFrequencyBuilder gathers the token frequencies of a field from its
// tokens, given a part at a time (Add), as TokenFrequency does for all of
// them at once.
type TokenFrequencyBuilder struct {
	rv             index.TokenFrequencies
	arrayPositions []uint64
	options        index.FieldIndexingOptions
	n              int

	// packed: the term locations are kept packed (PackedLocs) instead
	// of as TokenLocations, which the TokenFreqs then do not have
	packed map[string]*packedTerm

	// inputLen: the bytes of the field, if known (SetInputLen)
	inputLen int

	// arena: where grown packed locations are carved from
	arena packArena
}

// packArena hands out byte slices of an exact capacity from shared
// pages, so that a term's packed locations, grown to their projected
// size, take that size rather than the next malloc size class (a 4,125
// byte slice takes 4,864 bytes of heap).
type packArena struct{ page []byte }

const packArenaPage = 1 << 20

func (a *packArena) carve(n int) []byte {
	if n > packArenaPage/8 {
		return make([]byte, 0, n)
	}
	if cap(a.page)-len(a.page) < n {
		a.page = make([]byte, 0, packArenaPage)
	}
	l := len(a.page)
	a.page = a.page[:l+n]
	return a.page[l:l:l+n]
}

// SetInputLen tells the builder the field's length in bytes, so that
// packed locations can grow in proportion to it (see PackedLocs.add).
func (b *TokenFrequencyBuilder) SetInputLen(n int) { b.inputLen = n }

// packedTerm is a term's frequency (whose Locations stay nil) and its
// packed locations.
type packedTerm struct {
	tf   index.TokenFreq
	locs PackedLocs
}

// PackedLocs is a term's locations in a field, packed: for each in turn
// the zigzag varint of its position less the previous one's, then of
// its start less the previous one's (both from 0), then the uvarint of
// its end less its start. That is 3 to 6 bytes a location, where a
// TokenLocation and a pointer to it take 72.
type PackedLocs struct {
	N     int    // the number of locations
	Bytes []byte // the locations, packed

	pos, start int // the last location's
}

// add appends a location. Out of room, the bytes grow to what the term
// will take at its rate so far if that holds over all inputLen bytes of
// the field (but at most 4 times as much), once a chunk's worth has been
// seen, rather than double again and again.
func (p *PackedLocs) add(pos, start, end, inputLen int, arena *packArena) {
	if cap(p.Bytes)-len(p.Bytes) < 3*binary.MaxVarintLen32 && inputLen > 0 && end > projectAfter {
		want := int(int64(len(p.Bytes)) * int64(inputLen) / int64(end) * 17 / 16)
		switch {
		case want > 4*cap(p.Bytes):
			// still far off: grow on the heap, where it can be freed
			p.Bytes = slices.Grow(p.Bytes, 4*cap(p.Bytes)-len(p.Bytes))
		case want > cap(p.Bytes) && arena != nil:
			// the projected size: carved exactly
			p.Bytes = append(arena.carve(want), p.Bytes...)
		case want > cap(p.Bytes):
			p.Bytes = slices.Grow(p.Bytes, want-len(p.Bytes))
		}
	}
	p.Bytes = binary.AppendVarint(p.Bytes, int64(pos-p.pos))
	p.Bytes = binary.AppendVarint(p.Bytes, int64(start-p.start))
	p.Bytes = binary.AppendUvarint(p.Bytes, uint64(end-start))
	p.pos, p.start = pos, start
	p.N++
}

// projectAfter: how far into a field a term's rate is taken to hold for
// the rest of it (PackedLocs.add).
const projectAfter = 1 << 20

// VisitPackedLocs calls fn with each of the n locations packed in b.
func VisitPackedLocs(b []byte, n int, fn func(pos, start, end int)) {
	pos, start := 0, 0
	for range n {
		dp, k := binary.Varint(b)
		b = b[k:]
		ds, k := binary.Varint(b)
		b = b[k:]
		l, k := binary.Uvarint(b)
		b = b[k:]
		pos += int(dp)
		start += int(ds)
		fn(pos, start, start+int(l))
	}
}

// NewPackedTokenFrequencyBuilder is NewTokenFrequencyBuilder, but keeps
// the term locations packed (see Packed) rather than in the
// TokenFreqs.
func NewPackedTokenFrequencyBuilder(arrayPositions []uint64, options index.FieldIndexingOptions, tokens int) *TokenFrequencyBuilder {
	b := NewTokenFrequencyBuilder(arrayPositions, options, tokens)
	if options.IncludeTermVectors() {
		b.packed = make(map[string]*packedTerm, min(tokens, maxFreqMapHint))
	}
	return b
}

// Packed returns the packed locations of term, or nil when the builder
// does not pack them or term has none.
func (b *TokenFrequencyBuilder) Packed(term string) *PackedLocs {
	if pt := b.packed[term]; pt != nil {
		return &pt.locs
	}
	return nil
}

// IsPacked reports whether the builder packs the term locations.
func (b *TokenFrequencyBuilder) IsPacked() bool { return b.packed != nil }

// PackedSize is the memory the packed locations take.
func (b *TokenFrequencyBuilder) PackedSize() int {
	n := 0
	for k, pt := range b.packed {
		n += len(k) + cap(pt.locs.Bytes) + 128
	}
	return n
}

// maxFreqMapHint bounds the initial size of the term map: a field's
// distinct terms are usually far fewer than its tokens.
const maxFreqMapHint = 1024

// NewTokenFrequencyBuilder starts the frequencies of a field of about
// tokens tokens.
func NewTokenFrequencyBuilder(arrayPositions []uint64, options index.FieldIndexingOptions, tokens int) *TokenFrequencyBuilder {
	return &TokenFrequencyBuilder{rv: make(map[string]*index.TokenFreq, min(tokens, maxFreqMapHint)),
		arrayPositions: arrayPositions, options: options}
}

// Len is the number of tokens added.
func (b *TokenFrequencyBuilder) Len() int { return b.n }

// Frequencies returns the frequencies of the tokens added.
func (b *TokenFrequencyBuilder) Frequencies() index.TokenFrequencies { return b.rv }

// Add counts tokens. It keeps no reference to the Token structs.
func (b *TokenFrequencyBuilder) Add(tokens TokenStream) {
	b.n += len(tokens)
	rv, options, arrayPositions := b.rv, b.options, b.arrayPositions
	if b.packed != nil {
		for _, token := range tokens {
			pt, ok := b.packed[string(token.Term)]
			if !ok {
				k := string(token.Term)
				pt = &packedTerm{tf: index.TokenFreq{Term: keyBytes(k)}}
				b.packed[k] = pt
				rv[k] = &pt.tf
			}
			pt.locs.add(token.Position, token.Start, token.End, b.inputLen, &b.arena)
			if !options.SkipFreqNorm() {
				pt.tf.SetFrequency(pt.tf.Frequency() + 1)
			}
		}
		return
	}
	if options.IncludeTermVectors() {
		tls := make([]index.TokenLocation, len(tokens))
		tlNext := 0

		for _, token := range tokens {
			tls[tlNext] = index.TokenLocation{
				ArrayPositions: arrayPositions,
				Start:          token.Start,
				End:            token.End,
				Position:       token.Position,
			}

			curr, ok := rv[string(token.Term)]
			if ok {
				curr.Locations = append(curr.Locations, &tls[tlNext])
			} else {
				k := string(token.Term)
				curr = &index.TokenFreq{
					Term:      keyBytes(k),
					Locations: []*index.TokenLocation{&tls[tlNext]},
				}
				rv[k] = curr
			}

			if !options.SkipFreqNorm() {
				curr.SetFrequency(curr.Frequency() + 1)
			}

			tlNext++
		}
	} else {
		for _, token := range tokens {
			curr, exists := rv[string(token.Term)]
			if !exists {
				k := string(token.Term)
				curr = &index.TokenFreq{
					Term: keyBytes(k),
				}
				rv[k] = curr
			}

			if !options.SkipFreqNorm() {
				curr.SetFrequency(curr.Frequency() + 1)
			}
		}
	}
}
