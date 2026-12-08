package bleve

import (
	"fmt"
	"testing"

	"github.com/glycerine/bleve/v2/index/scorch"
	zapv17 "github.com/glycerine/zapx/v17"
)

func segVersion(t *testing.T, idx Index) uint32 {
	t.Helper()
	i, err := idx.Advanced()
	if err != nil {
		t.Fatal(err)
	}
	return i.(*scorch.Scorch).SegmentVersion()
}

// New indexes use zap's block-packed locations (VersionBlockLocs); an
// index made with v17 or delta-location segments keeps its version when
// reopened, and is searchable.
func TestBlockLocsDefaultSegmentVersion(t *testing.T) {
	dir := t.TempDir()
	idx, err := New(dir+"/new", NewIndexMapping())
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.Index("a", map[string]any{"body": "the quick brown fox jumps over the lazy dog fox"}); err != nil {
		t.Fatal(err)
	}
	if v := segVersion(t, idx); v != zapv17.VersionBlockLocs {
		t.Fatalf("new index segment version %d, want %d", v, zapv17.VersionBlockLocs)
	}
	r, err := idx.Search(NewSearchRequest(NewMatchPhraseQuery("brown fox")))
	if err != nil || r.Total != 1 {
		t.Fatalf("phrase search: %v %v", err, r)
	}
	idx.Close()

	for _, ver := range []uint32{zapv17.Version, zapv17.VersionDeltaLocs} {
		path := fmt.Sprintf("%s/old%d", dir, ver)
		old, err := NewUsing(path, NewIndexMapping(), scorch.Name, scorch.Name,
			map[string]interface{}{"forceSegmentType": "zap", "forceSegmentVersion": int(ver)})
		if err != nil {
			t.Fatal(err)
		}
		if err := old.Index("a", map[string]any{"body": "the quick brown fox"}); err != nil {
			t.Fatal(err)
		}
		old.Close()
		old, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if v := segVersion(t, old); v != ver {
			t.Fatalf("reopened version %d index segment version %d", ver, v)
		}
		r, err = old.Search(NewSearchRequest(NewMatchPhraseQuery("brown fox")))
		if err != nil || r.Total != 1 {
			t.Fatalf("phrase search on version %d index: %v %v", ver, err, r)
		}
		old.Close()
	}
}
