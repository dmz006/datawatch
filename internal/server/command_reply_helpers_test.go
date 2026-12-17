package server

import (
	"strings"
	"testing"
)

func replyEnglish(t *testing.T, c *replyCode, args ...string) string {
	t.Helper()
	en := loadLocaleBundle(t, "en")
	s, ok := en[c.key()]
	if !ok {
		t.Fatalf("en.json has no key %s", c.key())
	}
	for i, a := range args {
		s = strings.ReplaceAll(s, "%"+string(rune('1'+i))+"$s", a)
	}
	return s
}

func renderedReply(t *testing.T, r commandReply) string {
	t.Helper()
	s, ok := renderReply(r.Code, r.Args)
	if !ok {
		t.Fatalf("reply %+v does not render", r)
	}
	return s
}
