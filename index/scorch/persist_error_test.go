package scorch

import (
	"os"
	"testing"

	"github.com/glycerine/bleve/v2/document"
	index "github.com/blevesearch/bleve_index_api"
)

// A batch whose segment is introduced but cannot be persisted (here, a
// directory the persister cannot write) reports the error, but must not
// close its segment: the root already holds it. A closed segment in the
// root panics the next batch that looks up its ids ("assignment to entry
// in nil map" in zap's dictionary cache), so a full disk crashed the
// process one batch later. Once the disk takes writes again, so does the
// index, and the document is there.
func TestBatchPersistErrorKeepsIntroducedSegment(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only directory")
	}
	cfg := CreateConfig("TestBatchPersistErrorKeepsIntroducedSegment")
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
	dir := cfg["path"].(string)
	batch := func(text string) error {
		b := index.NewBatch()
		d := document.NewDocument("1")
		d.AddField(document.NewTextField("name", []uint64{}, []byte(text)))
		b.Update(d)
		return idx.Batch(b)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := batch("first"); err == nil {
		t.Fatal("persisting into a read-only directory succeeded; the test needs it to fail")
	}
	batch("second") // must not panic; it may fail to persist too
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := batch("third"); err != nil {
		t.Fatalf("after the directory is writable again: %v", err)
	}
	r, err := idx.Reader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if n, err := r.DocCount(); err != nil || n != 1 {
		t.Fatalf("doc count %d, %v; want 1", n, err)
	}
}
