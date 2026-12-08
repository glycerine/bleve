package analysis

import (
	"fmt"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
)

// TestPackedLocsSlack: a large field's packed locations, grown to their
// projected size, waste little capacity. Grown on the heap, a term of
// about 4 KB took the next malloc size class (4,125 bytes asked, 4,864
// given: 18% spare); carved from shared pages it takes what it asked.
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
	slack := float64(held-used) / float64(used)
	t.Logf("%d terms: %d bytes of packed locations held for %d used (%.1f%% spare)", terms, held, used, 100*slack)
	if slack > 0.08 {
		t.Fatalf("packed locations hold %.1f%% spare capacity, want at most 8%%", 100*slack)
	}
}
