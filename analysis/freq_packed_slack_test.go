package analysis

import (
	"fmt"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
)

// TestPackedLocsSlack: a large field's packed locations, grown to their
// projected size, hold little memory a location. Varint deltas grown on
// the heap took 6.4 bytes a location here, a term of about 4 KB taking
// the next malloc size class (4,125 bytes asked, 4,864 given); carved
// from shared pages, 5.9; block-packed, they should hold under one.
func TestPackedLocsSlack(t *testing.T) {
	const terms, inputLen = 2000, 16 << 20
	b := NewPackedTokenFrequencyBuilder(nil, index.IndexField|index.IncludeTermVectors, 0)
	b.SetInputLen(inputLen)
	names := make([][]byte, terms)
	for i := range names {
		names[i] = []byte(fmt.Sprintf("t%d", i))
	}
	const tokLen = 9
	pos, off := 1, 0
	for off < inputLen {
		ts := make(TokenStream, 0, 4096)
		for k := 0; k < 4096 && off < inputLen; k++ {
			ts = append(ts, &Token{Term: names[(pos-1)%terms], Position: pos, Start: off, End: off + tokLen - 1})
			pos++
			off += tokLen
		}
		b.Add(ts)
	}
	used, held := 0, 0
	for _, n := range names {
		p := b.Packed(string(n))
		used += len(p.Bytes)
		held += cap(p.Bytes)
	}
	locs := pos - 1
	per := float64(held) / float64(locs)
	t.Logf("%d terms, %d locations: %d bytes of packed locations held, %d used (%.2f bytes a location held)",
		terms, locs, held, used, per)
	if per > 1 {
		t.Fatalf("packed locations hold %.2f bytes a location, want at most 1", per)
	}
}
