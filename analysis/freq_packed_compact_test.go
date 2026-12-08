package analysis

import (
	"fmt"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
)

// TestPackedLocsCompact: once a field is analyzed, Compact leaves its
// packed locations with no spare capacity (one allocation for all the
// terms, each capped at its length), and every location as it was.
func TestPackedLocsCompact(t *testing.T) {
	const terms, inputLen = 300, 2 << 20
	b := NewPackedTokenFrequencyBuilder(nil, index.IndexField|index.IncludeTermVectors, 0)
	b.SetInputLen(inputLen)
	names := make([][]byte, terms)
	for i := range names {
		names[i] = []byte(fmt.Sprintf("t%d", i))
	}
	type loc struct{ pos, start, end int }
	want := map[string][]loc{}
	pos, off := 1, 0
	for off < inputLen {
		ts := make(TokenStream, 0, 1024)
		for k := 0; k < 1024 && off < inputLen; k++ {
			// uneven term rates and lengths, so blocks pack and tails differ
			n := names[(pos*pos+pos/7)%terms]
			l := 3 + pos%5
			ts = append(ts, &Token{Term: n, Position: pos, Start: off, End: off + l})
			want[string(n)] = append(want[string(n)], loc{pos, off, off + l})
			pos++
			off += l + 1
		}
		b.Add(ts)
	}
	b.Compact()
	used, held := 0, 0
	for _, n := range names {
		p := b.Packed(string(n))
		if p == nil {
			continue
		}
		used += len(p.Bytes)
		held += cap(p.Bytes)
		var got []loc
		VisitPackedLocs(p.Bytes, p.N, func(pos, start, end int) { got = append(got, loc{pos, start, end}) })
		w := want[string(n)]
		if len(got) != len(w) {
			t.Fatalf("%s: %d locations, want %d", n, len(got), len(w))
		}
		for i := range w {
			if got[i] != w[i] {
				t.Fatalf("%s location %d: got %v, want %v", n, i, got[i], w[i])
			}
		}
	}
	t.Logf("%d locations: %d bytes held, %d used", pos-1, held, used)
	if held != used {
		t.Fatalf("after Compact: %d bytes held, %d used; want no spare", held, used)
	}
}
