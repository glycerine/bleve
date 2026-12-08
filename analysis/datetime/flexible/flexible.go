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

package flexible

import (
	"fmt"
	"time"

	"github.com/glycerine/bleve/v2/analysis"
	"github.com/glycerine/bleve/v2/registry"
)

const Name = "flexiblego"

type DateTimeParser struct {
	layouts []string
	maxLen  int // no input longer than this matches a layout
}

// maxLenSlack: how much longer than its layout a value may be (month and
// day names, zone abbreviations, and fractional seconds, which Parse
// takes after the seconds even where the layout has none).
const maxLenSlack = 256

func New(layouts []string) *DateTimeParser {
	n := 0
	for _, l := range layouts {
		n = max(n, len(l))
	}
	return &DateTimeParser{
		layouts: layouts,
		maxLen:  n + maxLenSlack,
	}
}

func (p *DateTimeParser) ParseDateTime(input string) (time.Time, string, error) {
	// a long text is not a date: and every layout it failed to match
	// would copy it into its error
	if len(input) > p.maxLen {
		return time.Time{}, "", analysis.ErrInvalidDateTime
	}
	for _, layout := range p.layouts {
		rv, err := time.Parse(layout, input)
		if err == nil {
			return rv, layout, nil
		}
	}
	return time.Time{}, "", analysis.ErrInvalidDateTime
}

func DateTimeParserConstructor(config map[string]interface{}, cache *registry.Cache) (analysis.DateTimeParser, error) {
	layouts, ok := config["layouts"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("must specify layouts")
	}
	var layoutStrs []string
	for _, layout := range layouts {
		layoutStr, ok := layout.(string)
		if ok {
			layoutStrs = append(layoutStrs, layoutStr)
		}
	}
	return New(layoutStrs), nil
}

func init() {
	err := registry.RegisterDateTimeParser(Name, DateTimeParserConstructor)
	if err != nil {
		panic(err)
	}
}
