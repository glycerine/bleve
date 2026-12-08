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

	// arena: what packing reuses
	arena packArena

	// isPacked: the locations are packed, a small field's from a
	// record of each token (small), a large one's as they come (packed)
	isPacked bool
	// noLocs: packed, but the field has no term vectors: its terms and
	// frequencies are packed, without locations
	noLocs bool
	small  *smallPack
	// out: the packed terms, once Finish has made them
	out *PackedTerms
}

// packArena is what a builder's packing reuses: the scratch a block is
// packed into (PackedLocs.packTail).
type packArena struct {
	scratch []byte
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

// PackedLocs is a term's locations in a field, packed as zap's
// block-packed segments keep them (its VersionBlockLocs), so a segment
// writes them as they are: the first location as zigzag uvarints of its
// position, start and length; then blocks of BlockLocs locations, each
// with a header, bit-packed (see locblock.go); then the locations of a
// block yet to fill, zigzag uvarints of the position and start less the
// previous location's and the length less the previous length, with no
// header yet. About 3 bytes a location in English text, where a
// TokenLocation and a pointer to it take 72.
type PackedLocs struct {
	N     int    // the number of locations
	Bytes []byte // the locations, packed

	pos, start int   // the last location's
	length     int32 // the last location's
	tailLen0   int32 // the length before the block yet to fill
	tailStart  int32 // where in Bytes the block yet to fill begins
	packedEnd  int   // the end of the last location before it
}

// add appends a location. Out of room, the bytes grow to what the term
// will take at its rate so far if that holds over all inputLen bytes of
// the field (but at most 4 times as much), once a chunk's worth has been
// seen, rather than double again and again.
func (p *PackedLocs) add(pos, start, end, inputLen int, arena *packArena) {
	if cap(p.Bytes)-len(p.Bytes) < 3*binary.MaxVarintLen64 && inputLen > 0 && p.packedEnd > projectAfter {
		// the rate of the blocks packed so far, and room for a block
		// yet to pack
		want := int(int64(p.tailStart)*int64(inputLen)/int64(p.packedEnd)*17/16) +
			2*(len(p.Bytes)-int(p.tailStart)) + 3*binary.MaxVarintLen64
		switch {
		case want > 4*cap(p.Bytes):
			// still far off
			p.Bytes = slices.Grow(p.Bytes, 4*cap(p.Bytes)-len(p.Bytes))
		case want > cap(p.Bytes):
			p.Bytes = slices.Grow(p.Bytes, want-len(p.Bytes))
		}
	}
	l := int32(end - start)
	if p.N == 0 {
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(pos)))
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(start)))
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(l)))
		p.tailStart, p.tailLen0 = int32(len(p.Bytes)), l
	} else {
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(pos-p.pos)))
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(start-p.start)))
		p.Bytes = binary.AppendUvarint(p.Bytes, zigzag(int64(l-p.length)))
	}
	p.pos, p.start, p.length = pos, start, l
	p.N++
	if p.N > 1 && (p.N-1)%BlockLocs == 0 {
		p.packTail(arena)
	}
}

// packTail turns the block just filled into a block with its header,
// bit-packed unless that is larger.
func (p *PackedLocs) packTail(arena *packArena) {
	var dp, ds, ln [BlockLocs]int64
	tail := p.Bytes[p.tailStart:]
	pl := int64(p.tailLen0)
	for i := range BlockLocs {
		var v [3]uint64
		for k := range v {
			x, n := binary.Uvarint(tail)
			v[k], tail = x, tail[n:]
		}
		dp[i], ds[i] = unzigzag(v[0]), unzigzag(v[1])
		pl += unzigzag(v[2])
		ln[i] = pl
	}
	var scratch []byte
	if arena != nil {
		scratch = arena.scratch[:0]
	}
	packed := AppendLocBlock(scratch, dp[:], ds[:], ln[:], int64(p.tailLen0), true)
	if arena != nil {
		arena.scratch = packed
	}
	unpacked := len(p.Bytes) - int(p.tailStart) + 2
	if len(packed) < unpacked {
		p.Bytes = append(p.Bytes[:p.tailStart], packed...)
	} else {
		// with its header in front
		hdr := binary.AppendUvarint(nil, uint64(BlockLocs)<<1)
		p.Bytes = slices.Insert(p.Bytes, int(p.tailStart), hdr...)
	}
	p.tailStart, p.tailLen0 = int32(len(p.Bytes)), p.length
	p.packedEnd = p.start + int(p.length)
}

// projectAfter: how far into a field a term's rate is taken to hold for
// the rest of it (PackedLocs.add).
const projectAfter = 1 << 20

// VisitPackedLocs calls fn with each of the n locations packed in b (as
// PackedLocs packs them).
func VisitPackedLocs(b []byte, n int, fn func(pos, start, end int)) {
	if n == 0 {
		return
	}
	r := locBlockReader{b: b}
	r.first(fn)
	for range (n - 1) / BlockLocs {
		h := r.uv()
		r.block(int(h>>1), h&1 == 1, fn)
	}
	r.block((n-1)%BlockLocs, false, fn)
}

// NewPackedTokenFrequencyBuilder is NewTokenFrequencyBuilder, but keeps
// the terms packed (PackedTerms), with their locations (see Packed)
// when the field has term vectors, rather than in TokenFreqs.
func NewPackedTokenFrequencyBuilder(arrayPositions []uint64, options index.FieldIndexingOptions, tokens int) *TokenFrequencyBuilder {
	// its maps (a large field) or pooled state (a small one) come with
	// the first Add, by the field's size (SetInputLen)
	return &TokenFrequencyBuilder{arrayPositions: arrayPositions, options: options, isPacked: true,
		noLocs: !options.IncludeTermVectors()}
}

// Packed returns the packed locations of term, or nil when the builder
// does not pack them or term has none.
func (b *TokenFrequencyBuilder) Packed(term string) *PackedLocs {
	if b.out != nil {
		if _, n, packed, ok := b.out.Lookup(term); ok {
			return &PackedLocs{N: n, Bytes: packed}
		}
		return nil
	}
	if pt := b.packed[term]; pt != nil {
		return &pt.locs
	}
	return nil
}

// IsPacked reports whether the builder packs the term locations.
func (b *TokenFrequencyBuilder) IsPacked() bool { return b.isPacked }

// PackedSize is the memory the packed locations take.
func (b *TokenFrequencyBuilder) PackedSize() int {
	if b.out != nil {
		return cap(b.out.Bytes)
	}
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

// Frequencies returns the frequencies of the tokens added. Packed, they
// are made from the packed terms, without locations.
func (b *TokenFrequencyBuilder) Frequencies() index.TokenFrequencies {
	if b.isPacked {
		if b.rv == nil {
			b.rv = b.PackedTerms().Frequencies()
		}
		return b.rv
	}
	return b.rv
}

// Add counts tokens. It keeps no reference to the Token structs.
func (b *TokenFrequencyBuilder) Add(tokens TokenStream) {
	b.n += len(tokens)
	if b.isPacked && b.packed == nil && b.small == nil {
		if b.inputLen > 0 && b.inputLen <= smallPackMax {
			b.small = smallPackPool.Get().(*smallPack)
			b.small.noLocs = b.noLocs
		} else {
			b.packed = make(map[string]*packedTerm, min(b.inputLen/8, maxFreqMapHint))
			b.rv = make(index.TokenFrequencies, min(b.inputLen/8, maxFreqMapHint))
		}
	}
	if b.small != nil {
		b.small.add(tokens)
		return
	}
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
			if !b.noLocs {
				pt.locs.add(token.Position, token.Start, token.End, b.inputLen, &b.arena)
			}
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

// Compact gives back the spare capacity of the packed locations once
// the field is analyzed: it is Finish, which writes them, every term's,
// into one buffer of their size (PackedTerms).
func (b *TokenFrequencyBuilder) Compact() { b.Finish() }

// Finish writes the packed terms (PackedTerms) and lets go of what made
// them; Add must not follow.
func (b *TokenFrequencyBuilder) Finish() {
	if !b.isPacked || b.out != nil {
		return
	}
	freqs := !b.options.SkipFreqNorm()
	switch {
	case b.small != nil:
		b.out = b.small.pack(freqs)
		b.small.release()
		b.small = nil
	default:
		b.out = packLarge(b.packed, freqs)
	}
	b.packed, b.rv = nil, nil
	b.arena.scratch = nil
}

// PackedTerms is the packed terms (after Finish), or nil when the
// builder does not pack them.
func (b *TokenFrequencyBuilder) PackedTerms() *PackedTerms {
	if b.isPacked {
		b.Finish()
	}
	return b.out
}
