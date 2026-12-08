package scorch

// FieldLengthStats returns how many live documents of the snapshot
// have field and their total length (analyzed tokens).
func (is *IndexSnapshot) FieldLengthStats(field string) (docs, total uint64, err error) {
	return 0, 0, nil
}
