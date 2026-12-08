package scorch

// fieldLengther is a segment that keeps its documents' field lengths
// (zapx's field lengths section).
type fieldLengther interface {
	FieldLengths(field string) (lens []uint32, docs, total uint64, ok bool)
}

// FieldLengthStats returns how many live documents of the snapshot
// have field and their total length (analyzed tokens): BM25's avgdl,
// as Lucene computes it, is total / docs. A segment without the
// lengths (written before they were kept) adds nothing.
func (is *IndexSnapshot) FieldLengthStats(field string) (docs, total uint64, err error) {
	for _, ss := range is.segment {
		fl, ok := ss.segment.(fieldLengther)
		if !ok {
			continue
		}
		lens, d, t, ok := fl.FieldLengths(field)
		if !ok {
			continue
		}
		docs += d
		total += t
		if ss.deleted != nil {
			it := ss.deleted.Iterator()
			for it.HasNext() {
				if n := it.Next(); int(n) < len(lens) && lens[n] > 0 {
					docs--
					total -= uint64(lens[n])
				}
			}
		}
	}
	return docs, total, nil
}
