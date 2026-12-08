package document

import (
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	index "github.com/blevesearch/bleve_index_api"
	"github.com/glycerine/bleve/v2/analysis"
	"github.com/glycerine/bleve/v2/analysis/lang/en"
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
	allocOf := func(fn func()) uint64 {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		fn()
		runtime.ReadMemStats(&m1)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	var f *TextField
	fromString := allocOf(func() {
		f = NewTextFieldFromString("body", nil, s, opts, a)
		f.PackLocations()
		f.Analyze()
	})
	fromBytes := allocOf(func() { // as mapping did: copy, then analyze
		g := NewTextFieldCustom("body", nil, []byte(s), opts, a)
		g.PackLocations()
		g.Analyze()
	})
	if s != orig {
		t.Fatal("analysis changed the string")
	}
	whole := NewTextFieldCustom("body", nil, []byte(orig), opts, a)
	whole.Analyze()
	wl, wf := flatten(whole.AnalyzedTokenFrequencies())
	cl, cf := flatten(f.AnalyzedTokenFrequencies())
	for term := range cf {
		f.VisitPackedLocations(term, func(_ string, _ []uint64, n int, packed []byte) {
			analysis.VisitPackedLocs(packed, n, func(pos, start, end int) {
				cl = append(cl, flatLoc{term, start, end, pos})
			})
		})
	}
	sort.Slice(cl, func(i, j int) bool { return cl[i].Position < cl[j].Position })
	if len(wl) != len(cl) || len(wf) != len(cf) || f.AnalyzedLength() != whole.AnalyzedLength() {
		t.Fatalf("from string: %d locations, %d terms; from bytes: %d, %d", len(cl), len(cf), len(wl), len(wf))
	}
	if !reflect.DeepEqual(wl, cl) {
		t.Fatal("locations differ from string and from bytes")
	}
	for k, v := range wf {
		if cf[k] != v {
			t.Fatalf("term %q: %d from string, %d from bytes", k, cf[k], v)
		}
	}
	if string(f.Value()) != orig {
		t.Fatal("value differs from the string")
	}
	t.Logf("analyzing %d bytes allocated %d from the string, %d from a copy", len(s), fromString, fromBytes)
	if fromString+uint64(len(s))/2 > fromBytes {
		t.Fatalf("analyzing a %d byte string allocated %d, from a copy of it %d: it was copied", len(s), fromString, fromBytes)
	}
}
