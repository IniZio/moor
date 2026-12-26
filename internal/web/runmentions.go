package web

import (
	"strings"

	"github.com/IniZio/moor/internal/domain"
)

// mention keeps where the line written outside moor stands, by the key of its reply.
func (b *threadBuilder) mention(d domain.MessageData, s slot) {
	if d.Origin != nil {
		b.mentions[domain.ReplyKey(d.ID)] = s
	}
}

// noted splits a turn's folded work into what stays folded and the person lines with a note, which a person must see
// without opening the fold.
func noted(fold []entry) (folded, kept []entry) {
	for _, e := range fold {
		if e.item.Kind == itemPerson && e.item.Note != "" {
			kept = append(kept, e)
		} else {
			folded = append(folded, e)
		}
	}
	return folded, kept
}

// unpostedNotes says, under each line written outside moor whose reply was not posted and is not since, why.
func (b *threadBuilder) unpostedNotes() {
	for key, why := range b.unposted {
		if s, ok := b.mentions[key]; ok {
			it := &s.tn.entries[s.i].item
			it.Note = strings.TrimSpace(it.Note + " " + why)
		}
	}
}
