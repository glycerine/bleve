//  Copyright (c) 2014 Couchbase, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// 		http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package document

import (
	"bytes"
	"fmt"
	"reflect"
	"unsafe"

	index "github.com/blevesearch/bleve_index_api"
	"github.com/glycerine/bleve/v2/analysis"
	"github.com/glycerine/bleve/v2/size"
)

var reflectStaticSizeTextField int

func init() {
	var f TextField
	reflectStaticSizeTextField = int(reflect.TypeOf(f).Size())
}

const DefaultTextIndexingOptions = index.IndexField | index.DocValues

// AnalyzeChunkBytes: a text field longer than this is analyzed in chunks
// of about this size, when its analyzer allows it (see Analyze).
var AnalyzeChunkBytes = 1 << 20

type TextField struct {
	name              string
	arrayPositions    []uint64
	options           index.FieldIndexingOptions
	analyzer          analysis.Analyzer
	value             []byte
	numPlainTextBytes uint64
	length            int
	frequencies       index.TokenFrequencies

	// packLocs: a field analyzed in chunks keeps its term locations
	// packed (in fb), not as TokenLocations (see PackLocations)
	packLocs bool
	fb       *analysis.TokenFrequencyBuilder

	// readOnly: value is a string's bytes, never to be changed
	readOnly bool
}

// PackLocations asks that the field, if large enough to be analyzed in
// chunks, keep its term locations packed: its TokenFreqs then have no
// Locations, and VisitPackedLocations gives them. Only an index whose
// segments read packed locations (zapx's) asks for this.
func (t *TextField) PackLocations() { t.packLocs = true }

// HasPackedLocations reports whether the field's term locations are
// packed (see PackLocations).
func (t *TextField) HasPackedLocations() bool { return t.fb != nil && t.fb.IsPacked() }

// VisitPackedLocations calls fn with term's packed locations, if the
// field has any: field is "" (this field), and packed holds n locations
// as analysis.PackedLocs describes.
func (t *TextField) VisitPackedLocations(term string, fn func(field string, arrayPositions []uint64, n int, packed []byte)) {
	if t.fb == nil {
		return
	}
	if pl := t.fb.Packed(term); pl != nil {
		fn("", t.arrayPositions, pl.N, pl.Bytes)
	}
}

func (t *TextField) Size() int {
	var freqSize int
	if t.frequencies != nil {
		freqSize = t.frequencies.Size()
	}
	return reflectStaticSizeTextField + size.SizeOfPtr +
		len(t.name) +
		len(t.arrayPositions)*size.SizeOfUint64 +
		len(t.value) +
		freqSize + t.packedSize()
}

func (t *TextField) packedSize() int {
	if t.fb == nil {
		return 0
	}
	return t.fb.PackedSize()
}

func (t *TextField) Name() string {
	return t.name
}

func (t *TextField) ArrayPositions() []uint64 {
	return t.arrayPositions
}

func (t *TextField) Options() index.FieldIndexingOptions {
	return t.options
}

func (t *TextField) EncodedFieldType() byte {
	return 't'
}

func (t *TextField) AnalyzedLength() int {
	return t.length
}

func (t *TextField) AnalyzedTokenFrequencies() index.TokenFrequencies {
	return t.frequencies
}

func (t *TextField) Analyze() {
	var tokens analysis.TokenStream
	if t.analyzer != nil {
		bytesToAnalyze := t.Value()
		// analysis changes what it analyzes (lowercasing in place): a
		// stored or read-only value is analyzed in a copy
		keep := t.options.IsStored() || t.readOnly
		// a large field, or one whose locations are to be packed: the
		// packed builder keeps a location in a few bytes, not a
		// TokenLocation, and chunks reuse their Tokens
		if da, ok := analysis.Chunkable(t.analyzer); ok && (len(bytesToAnalyze) > AnalyzeChunkBytes || t.packLocs) {
			// a large field, analyzed a chunk at a time: the same
			// result, without every token in memory at once
			newBuilder := analysis.NewTokenFrequencyBuilder
			if t.packLocs {
				newBuilder = analysis.NewPackedTokenFrequencyBuilder
			}
			fb := newBuilder(t.arrayPositions, t.options, len(bytesToAnalyze)/8)
			fb.SetInputLen(len(bytesToAnalyze))
			// a chunk at a time, copied if the value is to be kept
			analysis.AnalyzeInChunks(da, bytesToAnalyze, AnalyzeChunkBytes, keep, fb.Add)
			t.length = fb.Len()
			t.frequencies = fb.Frequencies()
			if fb.IsPacked() {
				fb.Compact()
				t.fb = fb
			}
			return
		}
		if keep {
			bytesToAnalyze = bytes.Clone(bytesToAnalyze)
		}
		tokens = t.analyzer.Analyze(bytesToAnalyze)
	} else {
		tokens = analysis.TokenStream{
			&analysis.Token{
				Start:    0,
				End:      len(t.value),
				Term:     t.value,
				Position: 1,
				Type:     analysis.AlphaNumeric,
			},
		}
	}
	t.length = len(tokens) // number of tokens in this doc field
	t.frequencies = analysis.TokenFrequency(tokens, t.arrayPositions, t.options)
}

func (t *TextField) Analyzer() analysis.Analyzer {
	return t.analyzer
}

func (t *TextField) Value() []byte {
	return t.value
}

func (t *TextField) Text() string {
	return string(t.value)
}

func (t *TextField) GoString() string {
	return fmt.Sprintf("&document.TextField{Name:%s, Options: %s, Analyzer: %v, Value: %s, ArrayPositions: %v}", t.name, t.options, t.analyzer, t.value, t.arrayPositions)
}

func (t *TextField) NumPlainTextBytes() uint64 {
	return t.numPlainTextBytes
}

func NewTextField(name string, arrayPositions []uint64, value []byte) *TextField {
	return NewTextFieldWithIndexingOptions(name, arrayPositions, value, DefaultTextIndexingOptions)
}

func NewTextFieldWithIndexingOptions(name string, arrayPositions []uint64, value []byte, options index.FieldIndexingOptions) *TextField {
	return &TextField{
		name:              name,
		arrayPositions:    arrayPositions,
		options:           options,
		value:             value,
		numPlainTextBytes: uint64(len(value)),
	}
}

func NewTextFieldWithAnalyzer(name string, arrayPositions []uint64, value []byte, analyzer analysis.Analyzer) *TextField {
	return &TextField{
		name:              name,
		arrayPositions:    arrayPositions,
		options:           DefaultTextIndexingOptions,
		analyzer:          analyzer,
		value:             value,
		numPlainTextBytes: uint64(len(value)),
	}
}

func NewTextFieldCustom(name string, arrayPositions []uint64, value []byte, options index.FieldIndexingOptions, analyzer analysis.Analyzer) *TextField {
	return &TextField{
		name:              name,
		arrayPositions:    arrayPositions,
		options:           options,
		analyzer:          analyzer,
		value:             value,
		numPlainTextBytes: uint64(len(value)),
	}
}

// NewTextFieldFromString is NewTextFieldCustom for a string value. A
// large value is not copied: the field refers to the string, which
// analysis leaves as it is (it lowercases a chunk at a time in a copy).
func NewTextFieldFromString(name string, arrayPositions []uint64, value string, options index.FieldIndexingOptions, analyzer analysis.Analyzer) *TextField {
	if len(value) <= AnalyzeChunkBytes {
		return NewTextFieldCustom(name, arrayPositions, []byte(value), options, analyzer)
	}
	f := NewTextFieldCustom(name, arrayPositions, unsafe.Slice(unsafe.StringData(value), len(value)), options, analyzer)
	f.readOnly = true
	return f
}
