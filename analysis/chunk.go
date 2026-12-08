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

import "sync"

// Chunked analysis lets a very large text field be analyzed a piece at a
// time, so that its tokens are never all materialized at once (for a 100
// MB field, tens of millions of Token structs and stemmed terms). It
// applies only where analyzing in pieces gives exactly what analyzing the
// whole does: see Chunkable.

// PerTokenFilter is a TokenFilter whose output for each token depends on
// that token alone, and which leaves Start, End and Position as they are:
// a stream may be filtered in pieces.
type PerTokenFilter interface {
	TokenFilter
	PerTokenFilter()
}

// WhitespaceSplittableTokenizer is a Tokenizer for which a word boundary
// always falls between an ASCII whitespace byte and a following ASCII
// letter or digit (as in Unicode word segmentation, UAX #29), whose
// offsets are relative to its input and whose positions run 1, 2, ... in
// the order it emits tokens: its input may be split at such a boundary
// and tokenized in pieces.
type WhitespaceSplittableTokenizer interface {
	Tokenizer
	WhitespaceSplittable()
}

// TokenizerInto is a Tokenizer that can make its tokens in Tokens and a
// stream it is given (slab and ts, either nil), growing them as needed,
// and return them for the next call, which may overwrite them.
type TokenizerInto interface {
	Tokenizer
	TokenizeInto(input []byte, slab []Token, ts TokenStream) ([]Token, TokenStream)
}

// Chunkable reports whether a can analyze an input in chunks
// (AnalyzeInChunks) with the same result as analyzing it whole: a
// DefaultAnalyzer with no char filters, a WhitespaceSplittableTokenizer
// and only PerTokenFilters.
func Chunkable(a Analyzer) (*DefaultAnalyzer, bool) {
	da, ok := a.(*DefaultAnalyzer)
	if !ok || len(da.CharFilters) > 0 {
		return nil, false
	}
	if _, ok := da.Tokenizer.(WhitespaceSplittableTokenizer); !ok {
		return nil, false
	}
	for _, f := range da.TokenFilters {
		if _, ok := f.(PerTokenFilter); !ok {
			return nil, false
		}
	}
	return da, true
}

func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func isASCIIAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

// chunkEnd is where the chunk of input beginning at start ends: at the
// first split point (ASCII whitespace, then an ASCII letter or digit) at
// or after start+size, or the end of input if there is none.
func chunkEnd(input []byte, start, size int) int {
	if size < 1 {
		size = 1
	}
	if len(input)-start <= size {
		return len(input)
	}
	for i := start + size; i < len(input); i++ {
		if isASCIIAlnum(input[i]) && isASCIISpace(input[i-1]) {
			return i
		}
	}
	return len(input)
}

// tokenBuf: Tokens, and a stream of pointers to them, kept for the next
// field AnalyzeInChunks tokenizes.
type tokenBuf struct {
	slab    []Token
	ts      TokenStream
	scratch []byte // chunks copied (copyChunks)
}

var tokenBufPool = sync.Pool{New: func() any { return new(tokenBuf) }}

// maxPooledTokens: a slab larger than this is left to the collector.
const maxPooledTokens = 1 << 16

// maxPooledScratch: a chunk copy larger than this is not kept.
const maxPooledScratch = 2 << 20

// AnalyzeInChunks analyzes input with a (which must be Chunkable) in
// chunks of about size bytes, passing each chunk's tokens to fn with
// offsets and positions as analyzing the whole input would give them.
// The tokens passed to fn are not retained afterwards. With copyChunks,
// input is left as it was: each chunk is analyzed in a copy (in one
// buffer reused for every chunk), so fn must not keep its tokens' Term
// bytes either.
func AnalyzeInChunks(a *DefaultAnalyzer, input []byte, size int, copyChunks bool, fn func(TokenStream)) {
	var scratch []byte
	// a tokenizer that can reuses one chunk's Tokens for the next, and
	// one field's for the next field's (fn keeps no Token)
	into, reuse := a.Tokenizer.(TokenizerInto)
	var slab []Token
	var ts TokenStream
	if reuse {
		tb := tokenBufPool.Get().(*tokenBuf)
		slab, ts, scratch = tb.slab, tb.ts, tb.scratch
		defer func() {
			if len(slab) <= maxPooledTokens {
				// the Tokens kept, at their full length (a TokenizerInto
				// fills a slab to its length), but no input
				clear(slab)
				clear(ts[:cap(ts)])
				tb.slab, tb.ts = slab, ts[:0]
				if cap(scratch) <= maxPooledScratch {
					tb.scratch = scratch[:0]
				} else {
					tb.scratch = nil
				}
				tokenBufPool.Put(tb)
			}
		}()
	}
	pos := 0 // positions used by the chunks so far
	for start := 0; start < len(input); {
		end := chunkEnd(input, start, size)
		chunk := input[start:end]
		if copyChunks {
			scratch = append(scratch[:0], chunk...)
			chunk = scratch
		}
		var tokens TokenStream
		if reuse {
			slab, ts = into.TokenizeInto(chunk, slab, ts)
			tokens = ts
		} else {
			tokens = a.Tokenizer.Tokenize(chunk)
		}
		for _, t := range tokens {
			t.Start += start
			t.End += start
			t.Position += pos
		}
		if n := len(tokens); n > 0 {
			pos = tokens[n-1].Position
		}
		for _, f := range a.TokenFilters {
			tokens = f.Filter(tokens)
		}
		fn(tokens)
		start = end
	}
}
