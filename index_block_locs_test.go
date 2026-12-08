package bleve

import (
	"reflect"
	"sort"
	"testing"

	"github.com/glycerine/bleve/v2/index/scorch"
)

// A large field's term locations, packed in blocks as analysis keeps
// them and written into a block-location segment as they are, read back
// as the same field indexed without packing (in a zap v16 segment) does:
// every term's positions and offsets, in the field and in _all.
func TestBlockLocsLargeFieldLocations(t *testing.T) {
	text := varietyText(3<<20, 7)
	doc := map[string]any{"body": text, "title": "the running families"}
	open := func(name string, config map[string]interface{}) Index {
		idx, err := NewUsing(t.TempDir()+"/"+name, NewIndexMapping(), scorch.Name, scorch.Name, config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { idx.Close() })
		if err := idx.Index("d", doc); err != nil {
			t.Fatal(err)
		}
		return idx
	}
	packed := open("packed", nil)
	plain := open("plain", map[string]interface{}{"forceSegmentType": "zap", "forceSegmentVersion": 16})
	type loc struct{ Pos, Start, End uint64 }
	locsOf := func(idx Index, field, term string) []loc {
		q := NewTermQuery(term)
		q.SetField(field)
		req := NewSearchRequest(q)
		req.IncludeLocations = true
		r, err := idx.Search(req)
		if err != nil {
			t.Fatal(err)
		}
		if r.Total == 0 {
			return nil // a stop word
		}
		var out []loc
		for _, tl := range r.Hits[0].Locations {
			for _, ls := range tl {
				for _, l := range ls {
					out = append(out, loc{l.Pos, l.Start, l.End})
				}
			}
		}
		sort.Slice(out, func(i, j int) bool {
			return out[i].Pos < out[j].Pos || out[i].Pos == out[j].Pos && out[i].Start < out[j].Start
		})
		return out
	}
	terms := []string{"the", "running", "families", "x1", "42", "3.14", "don't", "café", "naïve", "日本語", "e", "mail", "u.s.a"}
	checked := 0
	for _, field := range []string{"body", "_all"} {
		for _, term := range terms {
			want, got := locsOf(plain, field, term), locsOf(packed, field, term)
			if len(want) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, want) {
				n := 0
				for n < len(got) && n < len(want) && got[n] == want[n] {
					n++
				}
				t.Fatalf("%s:%s: %d locations packed, %d plain, first difference at %d", field, term, len(got), len(want), n)
			}
			checked += len(want)
		}
	}
	if checked < 100000 {
		t.Fatalf("checked only %d locations", checked)
	}
	t.Logf("%d locations the same", checked)
}
