package domain

import (
	"slices"
	"strconv"
	"strings"
)

// read reads the first line of a Result cell: a result word, or a result word, one space and its caveats in brackets,
// as in "Pass (on replay, not compared with main)". The whole line is tried as a word first, so a word that holds
// brackets itself reads as that word with no caveat. A line that fits neither form, a head that is no word and an
// empty caveat read as none.
func (ws ResultWords) read(line string) (word ResultWord, caveats []string, ok bool) {
	text := cellText(line)
	if word, ok = ws.find(text); ok {
		return word, nil, true
	}
	at := strings.LastIndex(text, " (")
	if at < 0 || !strings.HasSuffix(text, ")") {
		return ResultWord{}, nil, false
	}
	if word, ok = ws.find(text[:at]); !ok {
		return ResultWord{}, nil, false
	}
	for _, c := range strings.Split(text[at+2:len(text)-1], ",") {
		if c = strings.TrimSpace(c); c == "" {
			return ResultWord{}, nil, false
		} else if !slices.Contains(caveats, c) {
			caveats = append(caveats, c)
		}
	}
	return word, caveats, true
}

// caveatCounts is the bracketed list a counts line puts after word: each caveat of the rows that hold it, in the order
// it first appears, with how many of those rows have it, as " (1 on replay, 12 not compared with main)". It is empty
// when no row of word has a caveat.
func caveatCounts(rows []CaseRow, word string) string {
	var order []string
	n := map[string]int{}
	for _, r := range rows {
		if r.Result != word {
			continue
		}
		for _, c := range r.Caveats {
			if n[c]++; n[c] == 1 {
				order = append(order, c)
			}
		}
	}
	for i, c := range order {
		order[i] = strconv.Itoa(n[c]) + " " + c
	}
	if len(order) == 0 {
		return ""
	}
	return " (" + strings.Join(order, ", ") + ")"
}
