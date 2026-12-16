package admin

import (
	"strings"
	"testing"
)

func TestNoticeLikeKeywordEscapesWildcards(t *testing.T) {
	got := likeKeyword("100%_done!")
	if got != "%100!%!_done!!%" {
		t.Fatalf("likeKeyword = %q", got)
	}
	if !strings.Contains(got, "!%") {
		t.Fatalf("missing wildcard escape: %q", got)
	}
}
