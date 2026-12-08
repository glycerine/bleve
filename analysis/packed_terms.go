package analysis

import (
	"encoding/binary"
	"sync"
	"unsafe"

	index "github.com/blevesearch/bleve_index_api"
)

// PackedTerms is an analyzed field's terms, with their frequencies and
// packed locations (as PackedLocs packs them), in one buffer rather than
// a map of TokenFreqs: for each term, uvarint(len(term)), the term,
// uvarint(frequency), uvarint(locations), uvarint(len(packed)), the
// packed locations. A segment reads them in order (Visit).
type PackedTerms struct {
	Count int    // the number of terms
	Bytes []byte // the terms

	index map[string]int32 // offsets by term, made if Lookup is used
}

// Visit calls fn with each term, its frequency, the number of its
// locations and those locations, packed. The slices are the buffer's.
func (p *PackedTerms) Visit(fn func(term []byte, freq, n int, packed []byte)) {
	b := p.Bytes
	for len(b) > 0 {
		var term, packed []byte
		var freq, n int
		b, term, freq, n, packed = nextPackedTerm(b)
		fn(term, freq, n, packed)
	}
}

func nextPackedTerm(b []byte) (rest, term []byte, freq, n int, packed []byte) {
	l, k := binary.Uvarint(b)
	b = b[k:]
	term, b = b[:l:l], b[l:]
	f, k := binary.Uvarint(b)
	b = b[k:]
	c, k := binary.Uvarint(b)
	b = b[k:]
	pl, k := binary.Uvarint(b)
	b = b[k:]
	packed, b = b[:pl:pl], b[pl:]
	return b, term, int(f), int(c), packed
}

// Lookup finds term's frequency and packed locations. Its first use
// indexes the terms.
func (p *PackedTerms) Lookup(term string) (freq, n int, packed []byte, ok bool) {
	if p.index == nil {
		p.index = make(map[string]int32, p.Count)
		for b := p.Bytes; len(b) > 0; {
			off := int32(len(p.Bytes) - len(b))
			var t []byte
			b, t, _, _, _ = nextPackedTerm(b)
			p.index[string(t)] = off
		}
	}
	off, ok := p.index[term]
	if !ok {
		return 0, 0, nil, false
	}
	_, _, freq, n, packed = nextPackedTerm(p.Bytes[off:])
	return freq, n, packed, true
}

// Frequencies is the terms as TokenFreqs, without locations (they stay
// packed), their Terms in the buffer.
func (p *PackedTerms) Frequencies() index.TokenFrequencies {
	rv := make(index.TokenFrequencies, p.Count)
	p.Visit(func(term []byte, freq, n int, packed []byte) {
		tf := &index.TokenFreq{Term: term}
		tf.SetFrequency(freq)
		rv[unsafe.String(unsafe.SliceData(term), len(term))] = tf
	})
	return rv
}

// smallPackMax: a field of at most this many bytes is packed from a
// record of each token (smallPack), which a pool keeps for the next
// field; a larger one grows each term's packed locations as it goes
// (PackedLocs), a record a token being too much to hold for it.
const smallPackMax = 1 << 20

// smallPack is the working state of packing a small field, all of it
// reused for the next: the distinct terms, and each token as the index
// of its term and its position and offsets.
type smallPack struct {
	ids    map[string]int32
	terms  []smallTerm
	names  []byte // the terms' bytes, which ids' keys point into
	toks   []smallTok
	order  []int32 // the tokens by term (pack)
	starts []int32
	out    []byte
	locs   PackedLocs
	noLocs bool // terms and frequencies only: no token is recorded
}

type smallTerm struct {
	name string
	n    int32
}

type smallTok struct {
	term, pos, start, end int32
}

var smallPackPool = sync.Pool{New: func() any { return &smallPack{ids: map[string]int32{}} }}

// maxPooledSmallPack: state larger than this is left to the collector.
const maxPooledSmallPack = 1 << 16

func (s *smallPack) add(tokens TokenStream) {
	for _, t := range tokens {
		id, ok := s.ids[string(t.Term)]
		if !ok {
			id = int32(len(s.terms))
			// the key points into names: a names grown anew leaves the
			// earlier keys on the old bytes, which nothing overwrites
			at := len(s.names)
			s.names = append(s.names, t.Term...)
			k := unsafe.String(unsafe.SliceData(s.names[at:]), len(t.Term))
			s.ids[k] = id
			s.terms = append(s.terms, smallTerm{name: k})
		}
		s.terms[id].n++
		if !s.noLocs {
			s.toks = append(s.toks, smallTok{id, int32(t.Position), int32(t.Start), int32(t.End)})
		}
	}
}

// pack writes the terms as PackedTerms, in one allocation of their size.
func (s *smallPack) pack(freqs bool) *PackedTerms {
	nt := len(s.terms)
	if s.noLocs {
		out := s.out[:0]
		for _, t := range s.terms {
			f := 0
			if freqs {
				f = int(t.n)
			}
			out = binary.AppendUvarint(out, uint64(len(t.name)))
			out = append(out, t.name...)
			out = binary.AppendUvarint(out, uint64(f))
			out = binary.AppendUvarint(out, 0) // no locations
			out = binary.AppendUvarint(out, 0)
		}
		s.out = out
		return &PackedTerms{Count: nt, Bytes: append([]byte(nil), out...)}
	}
	// the tokens by term, in the order added (so by position)
	s.starts = resize32(s.starts, nt+1)
	s.starts[0] = 0
	for i := range s.terms {
		s.starts[i+1] = s.starts[i] + s.terms[i].n
	}
	s.order = resize32(s.order, len(s.toks))
	next := s.starts[:nt]
	for i, t := range s.toks {
		s.order[next[t.term]] = int32(i)
		next[t.term]++
	}
	// next[i] is now starts[i+1]; the starts of the terms are where
	// each term's tokens end less its count
	out := s.out[:0]
	for i, t := range s.terms {
		end := int(next[i])
		begin := end - int(t.n)
		s.locs = PackedLocs{Bytes: s.locs.Bytes[:0]}
		for _, k := range s.order[begin:end] {
			tk := s.toks[k]
			s.locs.add(int(tk.pos), int(tk.start), int(tk.end), 0, nil)
		}
		f := 0
		if freqs {
			f = int(t.n)
		}
		out = binary.AppendUvarint(out, uint64(len(t.name)))
		out = append(out, t.name...)
		out = binary.AppendUvarint(out, uint64(f))
		out = binary.AppendUvarint(out, uint64(t.n))
		out = binary.AppendUvarint(out, uint64(len(s.locs.Bytes)))
		out = append(out, s.locs.Bytes...)
	}
	s.out = out
	return &PackedTerms{Count: nt, Bytes: append([]byte(nil), out...)}
}

// resize32 is b with length n, reallocated only if it has no room.
func resize32(b []int32, n int) []int32 {
	if cap(b) < n {
		return make([]int32, n, n+n/4)
	}
	return b[:n]
}

func uvarintLen(x uint64) int {
	n := 1
	for x >= 0x80 {
		x >>= 7
		n++
	}
	return n
}

func (s *smallPack) release() {
	if len(s.toks) > maxPooledSmallPack || len(s.terms) > maxPooledSmallPack {
		return
	}
	clear(s.ids)
	clear(s.terms)
	s.terms, s.names, s.toks = s.terms[:0], s.names[:0], s.toks[:0]
	smallPackPool.Put(s)
}

// packLarge writes a large field's terms (packed as they came) as
// PackedTerms.
func packLarge(terms map[string]*packedTerm, freqs bool) *PackedTerms {
	freq := func(pt *packedTerm) int {
		if freqs {
			return pt.tf.Frequency()
		}
		return 0
	}
	size := 0
	for k, pt := range terms {
		size += uvarintLen(uint64(len(k))) + len(k) + uvarintLen(uint64(freq(pt))) + uvarintLen(uint64(pt.locs.N)) +
			uvarintLen(uint64(len(pt.locs.Bytes))) + len(pt.locs.Bytes)
	}
	out := make([]byte, 0, size)
	for k, pt := range terms {
		f := freq(pt)
		out = binary.AppendUvarint(out, uint64(len(k)))
		out = append(out, k...)
		out = binary.AppendUvarint(out, uint64(f))
		out = binary.AppendUvarint(out, uint64(pt.locs.N))
		out = binary.AppendUvarint(out, uint64(len(pt.locs.Bytes)))
		out = append(out, pt.locs.Bytes...)
	}
	return &PackedTerms{Count: len(terms), Bytes: out}
}
