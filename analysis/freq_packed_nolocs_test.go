package analysis

import (
	"fmt"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
)

// A field indexed without term vectors, its terms packed: the packed
// builder packs its terms and frequencies, no locations, rather than
// fall back to a map of TokenFreqs (one map a field), for small fields
// and large; the frequencies are the map builder's.
func TestPackedWithoutLocations(t *testing.T) {
	for _, words := range []int{50, 400000} {
		var tokens TokenStream
		for i := 0; i < words; i++ {
			term := fmt.Sprintf("w%d", i%97)
			tokens = append(tokens, &Token{Term: []byte(term), Position: i + 1, Start: i * 4, End: i*4 + 3})
		}
		want := TokenFrequency(tokens, nil, index.IndexField)
		b := NewPackedTokenFrequencyBuilder(nil, index.IndexField, words)
		b.SetInputLen(words * 4)
		b.Add(tokens)
		if !b.IsPacked() {
			t.Fatalf("%d words: not packed", words)
		}
		b.Finish()
		pt := b.PackedTerms()
		got := pt.Frequencies()
		if len(got) != len(want) {
			t.Fatalf("%d words: %d terms, want %d", words, len(got), len(want))
		}
		for k, tf := range want {
			if g := got[k]; g == nil || g.Frequency() != tf.Frequency() {
				t.Fatalf("%d words: %s: %v, want frequency %d", words, k, g, tf.Frequency())
			}
		}
		pt.Visit(func(term []byte, freq, n int, packed []byte) {
			if n != 0 || len(packed) != 0 {
				t.Fatalf("%d words: %s has %d locations (%d bytes) packed, want none", words, term, n, len(packed))
			}
		})
		if b.Len() != words {
			t.Fatalf("%d words: Len %d", words, b.Len())
		}
	}
}
