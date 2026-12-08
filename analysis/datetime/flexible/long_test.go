package flexible

import (
	"strings"
	"testing"
)

// A long text is rejected without trying every layout on it (each
// failure copies the input into its error).
func TestLongInputNotParsed(t *testing.T) {
	p := New([]string{"2006-01-02", "2006-01-02T15:04:05Z07:00"})
	in := strings.Repeat("x", 1<<20)
	if n := testing.AllocsPerRun(5, func() { p.ParseDateTime(in) }); n > 1 {
		t.Fatalf("parsing a 1 MB text allocated %v times", n)
	}
	if _, _, err := p.ParseDateTime("2006-01-02T15:04:05.123456789Z"); err != nil {
		t.Fatal(err)
	}
}
