package document

import (
	"runtime"
	"strings"
	"testing"

	"github.com/glycerine/bleve/v2/analysis/lang/en"
	index "github.com/blevesearch/bleve_index_api"
)

// A large field made from a string is analyzed without copying the
// string whole (each chunk is copied to be lowercased in place, into a
// buffer reused for the next), leaves the string as it was, and gives
// what a field made from the string's bytes gives.
func TestTextFieldFromStringNotCopied(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < 8<<20; i++ {
		b.WriteString([]string{"Alpha ", "BRAVO ", "charlie's ", "Families "}[i%4])
	}
	s := b.String()
	orig := strings.Clone(s)
	opts := DefaultTextIndexingOptions | index.IncludeTermVectors
	a := analyzerNamed(t, en.AnalyzerName)
	runtime.GC()
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	f := NewTextFieldFromString("body", nil, s, opts, a)
	f.Analyze()
	runtime.ReadMemStats(&m1)
	if s != orig {
		t.Fatal("analysis changed the string")
	}
	whole := NewTextFieldCustom("body", nil, []byte(orig), opts, a)
	whole.Analyze()
	wl, wf := flatten(whole.AnalyzedTokenFrequencies())
	cl, cf := flatten(f.AnalyzedTokenFrequencies())
	if len(wl) != len(cl) || len(wf) != len(cf) || f.AnalyzedLength() != whole.AnalyzedLength() {
		t.Fatalf("from string: %d locations, %d terms; from bytes: %d, %d", len(cl), len(cf), len(wl), len(wf))
	}
	for k, v := range wf {
		if cf[k] != v {
			t.Fatalf("term %q: %d from string, %d from bytes", k, cf[k], v)
		}
	}
	if string(f.Value()) != orig {
		t.Fatal("value differs from the string")
	}
	if n := m1.TotalAlloc - m0.TotalAlloc; n > uint64(len(s)) {
		t.Fatalf("analyzing a %d byte string allocated %d: it was copied", len(s), n)
	}
}
