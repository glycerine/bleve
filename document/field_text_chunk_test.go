package document

import (
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/standard"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/registry"
	index "github.com/blevesearch/bleve_index_api"
)

// chunkTestText mixes words, stop words, possessives, numbers, punctuation,
// non-ASCII letters, combining marks, emoji and line breaks.
func chunkTestText(n int, seed int64) []byte {
	r := rand.New(rand.NewSource(seed))
	parts := []string{"the", "The", "John's", "running", "families", "x1", "42", "3.14",
		"don't", "café", "café", "naïve", "日本語", "😀", "foo-bar", "a.b.c",
		"e-mail", "U.S.A.", ",", ".", "!", "(paren)", "\"quoted\"", "über", "Straße"}
	seps := []string{" ", " ", " ", "  ", "\n", "\r\n", "\t", ", ", ". ", " ", "　"}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(parts[r.Intn(len(parts))])
		b.WriteString(seps[r.Intn(len(seps))])
	}
	return []byte(b.String())
}

type flatLoc struct {
	Term                 string
	Start, End, Position int
}

func flatten(tf index.TokenFrequencies) (out []flatLoc, freqs map[string]int) {
	freqs = map[string]int{}
	for term, f := range tf {
		if term != string(f.Term) {
			panic("term key mismatch")
		}
		freqs[term] = f.Frequency()
		for _, l := range f.Locations {
			out = append(out, flatLoc{term, l.Start, l.End, l.Position})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Position < out[j].Position || out[i].Position == out[j].Position && out[i].Term < out[j].Term
	})
	return
}

func analyzerNamed(t *testing.T, name string) analysis.Analyzer {
	t.Helper()
	a, err := registry.NewCache().AnalyzerNamed(name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// A large field analyzed in chunks yields exactly what analyzing it
// whole does: the same terms, frequencies, offsets and positions.
func TestTextFieldChunkedAnalysisMatchesWhole(t *testing.T) {
	defer func(c int) { AnalyzeChunkBytes = c }(AnalyzeChunkBytes)
	opts := DefaultTextIndexingOptions | index.IncludeTermVectors
	for _, name := range []string{en.AnalyzerName, standard.Name} {
		for seed := int64(1); seed <= 5; seed++ {
			text := chunkTestText(300<<10, seed)
			AnalyzeChunkBytes = 1 << 40 // never chunk
			whole := NewTextFieldCustom("body", nil, text, opts, analyzerNamed(t, name))
			whole.Analyze()
			AnalyzeChunkBytes = 777 + int(seed)*1000 // many small chunks
			chunked := NewTextFieldCustom("body", nil, text, opts, analyzerNamed(t, name))
			chunked.Analyze()
			if whole.AnalyzedLength() != chunked.AnalyzedLength() {
				t.Fatalf("%s seed %d: length %d whole, %d chunked", name, seed, whole.AnalyzedLength(), chunked.AnalyzedLength())
			}
			wl, wf := flatten(whole.AnalyzedTokenFrequencies())
			cl, cf := flatten(chunked.AnalyzedTokenFrequencies())
			if !reflect.DeepEqual(wf, cf) {
				t.Fatalf("%s seed %d: frequencies differ", name, seed)
			}
			if !reflect.DeepEqual(wl, cl) {
				for i := range min(len(wl), len(cl)) {
					if wl[i] != cl[i] {
						t.Fatalf("%s seed %d: location %d: whole %+v chunked %+v", name, seed, i, wl[i], cl[i])
					}
				}
				t.Fatalf("%s seed %d: %d locations whole, %d chunked", name, seed, len(wl), len(cl))
			}
		}
	}
}

// Analyzing a 32 MB field keeps the heap within a small multiple of the
// field: tokens are not all materialized at once.
func TestTextFieldLargeAnalysisMemory(t *testing.T) {
	var b strings.Builder
	words := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	for i := 0; b.Len() < 32<<20; i++ {
		fmt.Fprintf(&b, "%s%d ", words[i%len(words)], i%5000)
	}
	text := []byte(b.String())
	b = strings.Builder{}
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var peak uint64
	done := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			peak = max(peak, m.HeapAlloc)
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	f := NewTextFieldCustom("body", nil, text, DefaultTextIndexingOptions|index.IncludeTermVectors, analyzerNamed(t, en.AnalyzerName))
	f.Analyze()
	close(done)
	<-sampled
	growth := int64(peak) - int64(base.HeapAlloc)
	t.Logf("32 MB field: %d tokens, peak heap growth %d MB", f.AnalyzedLength(), growth>>20)
	// the term locations themselves (48 bytes for each of ~4.4M tokens)
	// must stay; everything else should be transient per chunk.
	if growth > 12*int64(len(text)) {
		t.Fatalf("analysis of a %d MB field grew the heap by %d MB", len(text)>>20, growth>>20)
	}
}
