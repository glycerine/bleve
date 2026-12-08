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

package analysis

import (
	index "github.com/blevesearch/bleve_index_api"
)

func TokenFrequency(tokens TokenStream, arrayPositions []uint64, options index.FieldIndexingOptions) index.TokenFrequencies {
	b := NewTokenFrequencyBuilder(arrayPositions, options, len(tokens))
	b.Add(tokens)
	return b.Frequencies()
}

// TokenFrequencyBuilder gathers the token frequencies of a field from its
// tokens, given a part at a time (Add), as TokenFrequency does for all of
// them at once.
type TokenFrequencyBuilder struct {
	rv             index.TokenFrequencies
	arrayPositions []uint64
	options        index.FieldIndexingOptions
	n              int
}

// maxFreqMapHint bounds the initial size of the term map: a field's
// distinct terms are usually far fewer than its tokens.
const maxFreqMapHint = 1024

// NewTokenFrequencyBuilder starts the frequencies of a field of about
// tokens tokens.
func NewTokenFrequencyBuilder(arrayPositions []uint64, options index.FieldIndexingOptions, tokens int) *TokenFrequencyBuilder {
	return &TokenFrequencyBuilder{rv: make(map[string]*index.TokenFreq, min(tokens, maxFreqMapHint)),
		arrayPositions: arrayPositions, options: options}
}

// Len is the number of tokens added.
func (b *TokenFrequencyBuilder) Len() int { return b.n }

// Frequencies returns the frequencies of the tokens added.
func (b *TokenFrequencyBuilder) Frequencies() index.TokenFrequencies { return b.rv }

// Add counts tokens. It keeps no reference to the Token structs.
func (b *TokenFrequencyBuilder) Add(tokens TokenStream) {
	b.n += len(tokens)
	rv, options, arrayPositions := b.rv, b.options, b.arrayPositions
	if options.IncludeTermVectors() {
		tls := make([]index.TokenLocation, len(tokens))
		tlNext := 0

		for _, token := range tokens {
			tls[tlNext] = index.TokenLocation{
				ArrayPositions: arrayPositions,
				Start:          token.Start,
				End:            token.End,
				Position:       token.Position,
			}

			curr, ok := rv[string(token.Term)]
			if ok {
				curr.Locations = append(curr.Locations, &tls[tlNext])
			} else {
				curr = &index.TokenFreq{
					Term:      token.Term,
					Locations: []*index.TokenLocation{&tls[tlNext]},
				}
				rv[string(token.Term)] = curr
			}

			if !options.SkipFreqNorm() {
				curr.SetFrequency(curr.Frequency() + 1)
			}

			tlNext++
		}
	} else {
		for _, token := range tokens {
			curr, exists := rv[string(token.Term)]
			if !exists {
				curr = &index.TokenFreq{
					Term: token.Term,
				}
				rv[string(token.Term)] = curr
			}

			if !options.SkipFreqNorm() {
				curr.SetFrequency(curr.Frequency() + 1)
			}
		}
	}
}
