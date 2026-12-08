package scorch

import (
	"testing"

	index "github.com/blevesearch/bleve_index_api"
	"github.com/glycerine/bleve/v2/document"
)

// A snapshot sums, across its segments, how many live documents have a
// field and their total length (analyzed tokens): BM25's avgdl as
// Lucene has it. A deleted or replaced document no longer counts.
func TestFieldLengthStats(t *testing.T) {
	cfg := CreateConfig("TestFieldLengthStats")
	if err := InitTest(cfg); err != nil {
		t.Fatal(err)
	}
	defer DestroyTest(cfg)
	idx, err := NewScorch(Name, cfg, index.NewAnalysisQueue(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.Open(); err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	put := func(id, body string) {
		d := document.NewDocument(id)
		if body != "" {
			d.AddField(document.NewTextFieldWithAnalyzer("body", nil, []byte(body), testAnalyzer))
		}
		if err := idx.Update(d); err != nil {
			t.Fatal(err)
		}
	}
	put("1", "xa xb xc")
	put("2", "xd xe")
	put("3", "xf")
	put("4", "")
	if err := idx.Delete("2"); err != nil {
		t.Fatal(err)
	}
	put("3", "xg xh xi xj") // replaced: 4 now, not 1
	r, err := idx.Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	fl, ok := r.(interface {
		FieldLengthStats(field string) (docs, total uint64, err error)
	})
	if !ok {
		t.Fatalf("%T has no FieldLengthStats", r)
	}
	docs, total, err := fl.FieldLengthStats("body")
	if err != nil || docs != 2 || total != 7 {
		t.Fatalf("body: %d docs, total %d, %v; want 2 docs, total 7", docs, total, err)
	}
}
