package document

import (
	"runtime"
	"testing"

	"github.com/glycerine/bleve/v2/analysis/lang/en"
	index "github.com/blevesearch/bleve_index_api"
)

// TestSmallFieldPackedAllocs: a small field to be packed (scorch sets
// PackLocations when its segment plugin reads packed locations) is
// analyzed as a large one is, into packed locations with Tokens reused,
// rather than a Token and a TokenLocation for every word: at most 4
// bytes allocated for each byte of a 4 KB English field (37 before).
func TestSmallFieldPackedAllocs(t *testing.T) {
	opts := index.IndexField | index.IncludeTermVectors
	az := analyzerNamed(t, en.AnalyzerName)
	texts := make([][]byte, 64)
	in := 0
	for i := range texts {
		texts[i] = chunkTestText(4096, int64(i+1))
		in += len(texts[i])
	}
	run := func() {
		for _, x := range texts {
			f := NewTextFieldCustom("body", nil, x, opts, az)
			f.PackLocations()
			f.Analyze()
		}
	}
	run() // warm pools
	best := uint64(1 << 62)
	for range 5 {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		run()
		runtime.ReadMemStats(&m1)
		best = min(best, m1.TotalAlloc-m0.TotalAlloc)
	}
	per := float64(best) / float64(in)
	t.Logf("%d bytes of 4 KB fields: %d bytes allocated (%.2f a byte)", in, best, per)
	if per > 4 {
		t.Fatalf("%.2f bytes allocated a byte of input, want at most 4", per)
	}
}
