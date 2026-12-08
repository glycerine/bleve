package porter

import (
	"testing"

	"github.com/glycerine/bleve/v2/analysis"
)

// Stemming many words does not allocate per changed term: the changed
// terms share a few allocations.
func TestPorterFewAllocations(t *testing.T) {
	words := []string{"families", "running", "happily", "nationalization", "jumps"}
	var tokens analysis.TokenStream
	var terms [][]byte // the unstemmed terms, which stemming leaves be
	for i := range 10000 {
		terms = append(terms, []byte(words[i%len(words)]))
		tokens = append(tokens, &analysis.Token{})
	}
	f := NewPorterStemmer()
	var got analysis.TokenStream
	allocs := testing.AllocsPerRun(1, func() {
		for i, tok := range tokens {
			tok.Term = terms[i]
		}
		got = f.Filter(tokens)
	})
	if string(got[0].Term) != "famili" || string(got[3].Term) != "nation" || string(got[4].Term) != "jump" {
		t.Fatalf("stems %q %q %q", got[0].Term, got[3].Term, got[4].Term)
	}
	if allocs > 20 {
		t.Fatalf("stemming %d terms allocated %v times", len(tokens), allocs)
	}
}
