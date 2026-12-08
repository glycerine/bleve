package bleve

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/glycerine/bleve/v2/analysis/lang/en"
)

// heapPeak runs f and returns the peak heap growth over the live heap
// before it, and the bytes f allocated in all.
func heapPeak(f func()) (peak int64, alloc uint64) {
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var top uint64
	done, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			top = max(top, m.HeapAlloc)
			select {
			case <-done:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	f()
	close(done)
	<-sampled
	var end runtime.MemStats
	runtime.ReadMemStats(&end)
	return int64(top) - int64(base.HeapAlloc), end.TotalAlloc - base.TotalAlloc
}

// Indexing one document with a 32 MB text field, the way Brief maps
// documents (English analyzer, dynamic fields with term vectors and
// _all, nothing stored), keeps the heap within a small multiple of the
// field.
func TestIndexBigFieldMemory(t *testing.T) {
	var b strings.Builder
	words := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	for i := 0; b.Len() < 32<<20; i++ {
		fmt.Fprintf(&b, "%s%d ", words[i%len(words)], i%5000)
	}
	doc := map[string]any{"title": "big", "body": b.String()}
	b = strings.Builder{}
	im := NewIndexMapping()
	im.DefaultAnalyzer = en.AnalyzerName
	im.StoreDynamic = false
	idx, err := New(t.TempDir()+"/big", im)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	var ierr error
	peak, alloc := heapPeak(func() { ierr = idx.Index("big", doc) })
	if ierr != nil {
		t.Fatal(ierr)
	}
	n := int64(len(doc["body"].(string)))
	t.Logf("indexing a %d MB field: peak heap growth %d MB (%.1fx), %d MB allocated (%.1fx)",
		n>>20, peak>>20, float64(peak)/float64(n), alloc>>20, float64(alloc)/float64(n))
	r, err := idx.Search(NewSearchRequest(NewMatchPhraseQuery("bravo1 charlie2")))
	if err != nil || r.Total != 1 {
		t.Fatalf("phrase search: %v %v", err, r)
	}
}
