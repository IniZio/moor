package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestALongAnswerIsCutToOneLineThatSaysSo(t *testing.T) {
	line := Ask{ID: 4, Answer: strings.Repeat("é", maxAnswerLine)}.AnswerLine()
	if !strings.HasPrefix(line, "moor answer to ask 4: éé") || !strings.HasSuffix(line, answerCut) || len(line) > maxAnswerLine+100 || !utf8.ValidString(line) {
		t.Errorf("a long answer became %d bytes ending %q", len(line), line[max(0, len(line)-60):])
	}
}
