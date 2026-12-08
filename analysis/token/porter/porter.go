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

package porter

import (
	"unicode/utf8"

	"github.com/glycerine/bleve/v2/analysis"
	"github.com/glycerine/bleve/v2/registry"

	"github.com/blevesearch/go-porterstemmer"
)

const Name = "stemmer_porter"

type PorterStemmer struct {
}

func NewPorterStemmer() *PorterStemmer {
	return &PorterStemmer{}
}

func (s *PorterStemmer) Filter(input analysis.TokenStream) analysis.TokenStream {
	var buf []rune  // reused: the stemmer edits it in place
	var arena []byte // the changed terms, all in one allocation
	for i, token := range input {
		// if it is not a protected keyword, stem it
		if !token.KeyWord {
			buf = appendRunes(buf[:0], token.Term)
			stemmedRunes := porterstemmer.StemWithoutLowerCasing(buf)
			if !sameRunes(token.Term, stemmedRunes) {
				n := runesLen(stemmedRunes)
				if cap(arena)-len(arena) < n {
					// room for the rest of the terms (a stem is no longer
					// than its term), up to 64 KB at a time
					arena = make([]byte, 0, max(min(termBytes(input[i:]), 64<<10), n))
				}
				start := len(arena)
				for _, r := range stemmedRunes {
					arena = utf8.AppendRune(arena, r)
				}
				token.Term = arena[start:len(arena):len(arena)]
			}
		}
	}
	return input
}

func runesLen(runes []rune) int {
	n := 0
	for _, r := range runes {
		n += utf8.RuneLen(max(r, 0))
	}
	return n
}

// termBytes is the bytes of the terms of tokens, counted up to 64 KB.
func termBytes(tokens analysis.TokenStream) int {
	n := 0
	for _, t := range tokens {
		if n += len(t.Term); n >= 64<<10 {
			break
		}
	}
	return n
}

// appendRunes appends the runes of b to buf, as bytes.Runes gives them.
func appendRunes(buf []rune, b []byte) []rune {
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		buf = append(buf, r)
		b = b[n:]
	}
	return buf
}

// sameRunes reports whether term is exactly the UTF-8 encoding of runes,
// so that a term the stemmer left unchanged is kept, not rebuilt. Invalid
// UTF-8 in term is never the same (rebuilding replaces it with U+FFFD).
func sameRunes(term []byte, runes []rune) bool {
	for _, r := range runes {
		got, n := utf8.DecodeRune(term)
		if n == 0 || got != r || got == utf8.RuneError && n == 1 {
			return false
		}
		term = term[n:]
	}
	return len(term) == 0
}

func PorterStemmerConstructor(config map[string]interface{}, cache *registry.Cache) (analysis.TokenFilter, error) {
	return NewPorterStemmer(), nil
}

func init() {
	err := registry.RegisterTokenFilter(Name, PorterStemmerConstructor)
	if err != nil {
		panic(err)
	}
}

// PerTokenFilter marks PorterStemmer as an analysis.PerTokenFilter: it filters each
// token on its own.
func (*PorterStemmer) PerTokenFilter() {}
