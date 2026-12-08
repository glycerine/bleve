package bleve

import (
	"testing"

	"github.com/blevesearch/bleve/v2/index/scorch"
	zapv17 "github.com/blevesearch/zapx/v17"
)

func segVersion(t *testing.T, idx Index) uint32 {
	t.Helper()
	i, err := idx.Advanced()
	if err != nil {
		t.Fatal(err)
	}
	return i.(*scorch.Scorch).SegmentVersion()
}

// New indexes use zap's delta-encoded locations (VersionDeltaLocs); an
// index made with v17 segments stays v17 when reopened, and is searchable.
func TestDeltaLocsDefaultSegmentVersion(t *testing.T) {
	dir := t.TempDir()
	idx, err := New(dir+"/new", NewIndexMapping())
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.Index("a", map[string]any{"body": "the quick brown fox jumps over the lazy dog fox"}); err != nil {
		t.Fatal(err)
	}
	if v := segVersion(t, idx); v != zapv17.VersionDeltaLocs {
		t.Fatalf("new index segment version %d, want %d", v, zapv17.VersionDeltaLocs)
	}
	r, err := idx.Search(NewSearchRequest(NewMatchPhraseQuery("brown fox")))
	if err != nil || r.Total != 1 {
		t.Fatalf("phrase search: %v %v", err, r)
	}
	idx.Close()

	old, err := NewUsing(dir+"/old", NewIndexMapping(), scorch.Name, scorch.Name,
		map[string]interface{}{"forceSegmentType": "zap", "forceSegmentVersion": int(zapv17.Version)})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Index("a", map[string]any{"body": "the quick brown fox"}); err != nil {
		t.Fatal(err)
	}
	old.Close()
	old, err = Open(dir + "/old")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v := segVersion(t, old); v != zapv17.Version {
		t.Fatalf("reopened v17 index segment version %d", v)
	}
	r, err = old.Search(NewSearchRequest(NewMatchPhraseQuery("brown fox")))
	if err != nil || r.Total != 1 {
		t.Fatalf("phrase search on v17 index: %v %v", err, r)
	}
}
