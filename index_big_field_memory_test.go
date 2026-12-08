package bleve

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/glycerine/bleve/v2/analysis/lang/en"
	"github.com/glycerine/bleve/v2/document"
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
	// what stays: the field's bytes (1x, analysis lowercases them in
	// place), its term locations packed in zap's blocks (a few percent
	// here, the text being regular, and shared with _all), and the
	// segment, which copies them, made room for at once. Before packing:
	// 19x, and 41x allocated; with delta-encoded locations, 2.9x and
	// 3.3x; block-packed on disk only, 1.5x and 1.9x.
	if peak > 13*n/10 {
		t.Fatalf("indexing a %d MB field grew the heap by %d MB (%.1fx), want at most 1.3x",
			n>>20, peak>>20, float64(peak)/float64(n))
	}
	if alloc > 13*uint64(n)/10 {
		t.Fatalf("indexing a %d MB field allocated %d MB (%.1fx), want at most 1.3x",
			n>>20, alloc>>20, float64(alloc)/float64(n))
	}
}

// varietyText mixes words, stop words, possessives, numbers, punctuation,
// non-ASCII letters and line breaks.
func varietyText(n int, seed int64) string {
	r := rand.New(rand.NewSource(seed))
	parts := []string{"the", "The", "John's", "running", "families", "x1", "42", "3.14",
		"don't", "café", "naïve", "日本語", "foo-bar", "e-mail", "U.S.A.", ",", ".",
		"(paren)", "über", "Straße", "fox", "jumps", "brown"}
	seps := []string{" ", " ", " ", "  ", "\n", "\r\n", "\t", ", ", ". "}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(parts[r.Intn(len(parts))])
		b.WriteString(seps[r.Intn(len(seps))])
	}
	return b.String()
}

type vec struct {
	Field           string
	Pos, Start, End uint64
	AP              []uint64
}

type posting struct {
	Doc  string
	Freq uint64
	Norm float64
	Vecs []vec
}

// postingsOf is every term of field with its postings, term vectors included.
func postingsOf(t *testing.T, idx Index, field string) map[string][]posting {
	t.Helper()
	ai, err := idx.Advanced()
	if err != nil {
		t.Fatal(err)
	}
	r, err := ai.Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	d, err := r.FieldDict(field)
	if err != nil {
		t.Fatal(err)
	}
	var terms []string
	for e, err := d.Next(); e != nil && err == nil; e, err = d.Next() {
		terms = append(terms, e.Term)
	}
	d.Close()
	out := map[string][]posting{}
	for _, term := range terms {
		tfr, err := r.TermFieldReader(context.Background(), []byte(term), field, true, true, true)
		if err != nil {
			t.Fatal(err)
		}
		for td, err := tfr.Next(nil); td != nil && err == nil; td, err = tfr.Next(nil) {
			id, err := r.ExternalID(td.ID)
			if err != nil {
				t.Fatal(err)
			}
			p := posting{Doc: id, Freq: td.Freq, Norm: td.Norm}
			for _, v := range td.Vectors {
				p.Vecs = append(p.Vecs, vec{v.Field, v.Pos, v.Start, v.End, v.ArrayPositions})
			}
			// _all's locations come field by field, in the order the
			// document's fields were mapped (a Go map's order)
			sort.Slice(p.Vecs, func(i, j int) bool {
				a, b := p.Vecs[i], p.Vecs[j]
				if a.Field != b.Field {
					return a.Field < b.Field
				}
				if c := slices.Compare(a.AP, b.AP); c != 0 {
					return c < 0
				}
				return a.Pos < b.Pos || a.Pos == b.Pos && a.Start < b.Start
			})
			out[term] = append(out[term], p)
		}
		tfr.Close()
	}
	return out
}

// An index whose large fields are analyzed in chunks (and their term
// locations packed) holds exactly the postings, frequencies, norms and
// term vectors of one whose fields are analyzed whole, for the fields
// and for _all, with small and large fields, arrays, in one batch.
func TestIndexChunkedFieldsSamePostings(t *testing.T) {
	defer func(c int) { document.AnalyzeChunkBytes = c }(document.AnalyzeChunkBytes)
	docs := map[string]map[string]any{
		"a": {"title": "the brown fox", "body": varietyText(200<<10, 1), "notes": varietyText(90<<10, 2)},
		"b": {"title": "jumps", "body": varietyText(50<<10, 3),
			"tags": []any{varietyText(40<<10, 4), "fox brown", varietyText(30<<10, 5)}},
		"c": {"body": "a small one: the fox's families"},
	}
	build := func(chunk int) Index {
		document.AnalyzeChunkBytes = chunk
		im := NewIndexMapping()
		im.DefaultAnalyzer = en.AnalyzerName
		im.StoreDynamic = false
		idx, err := New(t.TempDir()+"/x", im)
		if err != nil {
			t.Fatal(err)
		}
		b := idx.NewBatch()
		for id, d := range docs {
			if err := b.Index(id, d); err != nil {
				t.Fatal(err)
			}
		}
		if err := idx.Batch(b); err != nil {
			t.Fatal(err)
		}
		return idx
	}
	whole := build(1 << 40)
	defer whole.Close()
	chunked := build(10 << 10)
	defer chunked.Close()
	for _, field := range []string{"_all", "body", "notes", "tags", "title"} {
		w, c := postingsOf(t, whole, field), postingsOf(t, chunked, field)
		if len(w) == 0 {
			t.Fatalf("%s: no terms", field)
		}
		if !reflect.DeepEqual(w, c) {
			for term, wp := range w {
				if !reflect.DeepEqual(wp, c[term]) {
					t.Fatalf("%s: term %q: %s", field, term, firstDiff(wp, c[term]))
				}
			}
			t.Fatalf("%s: %d terms whole, %d chunked", field, len(w), len(c))
		}
	}
}

func firstDiff(w, c []posting) string {
	if len(w) != len(c) {
		return fmt.Sprintf("%d postings whole, %d chunked", len(w), len(c))
	}
	for i := range w {
		if w[i].Doc != c[i].Doc || w[i].Freq != c[i].Freq || w[i].Norm != c[i].Norm || len(w[i].Vecs) != len(c[i].Vecs) {
			return fmt.Sprintf("posting %d: whole %s freq %d norm %v %d vecs, chunked %s freq %d norm %v %d vecs",
				i, w[i].Doc, w[i].Freq, w[i].Norm, len(w[i].Vecs), c[i].Doc, c[i].Freq, c[i].Norm, len(c[i].Vecs))
		}
		for j := range w[i].Vecs {
			if !reflect.DeepEqual(w[i].Vecs[j], c[i].Vecs[j]) {
				return fmt.Sprintf("doc %s vec %d: whole %+v chunked %+v", w[i].Doc, j, w[i].Vecs[j], c[i].Vecs[j])
			}
		}
	}
	return "equal"
}
