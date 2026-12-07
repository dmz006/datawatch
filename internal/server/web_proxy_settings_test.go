package server

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/settings"
)

// Source: settings table design, "Web screen": the key list of loadProxySettings equals the table's.
func TestWebProxyScreenKeysEqualTheTable(t *testing.T) {
	raw, err := os.ReadFile("web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	_, body, found := strings.Cut(string(raw), "function loadProxySettings(")
	body, _, closed := strings.Cut(body, "\n}")
	if !found || !closed {
		t.Fatal("web/app.js has no loadProxySettings function")
	}
	var screen []string
	for _, m := range regexp.MustCompile(`key:\s*'(proxy\.[^']*)'`).FindAllStringSubmatch(body, -1) {
		screen = append(screen, m[1])
	}
	slices.Sort(screen)

	var table []string
	for _, s := range settings.All() {
		if strings.HasPrefix(s.Key, "proxy.") {
			table = append(table, s.Key)
		}
	}
	if len(table) == 0 || !slices.Equal(screen, table) {
		t.Errorf("the web proxy screen lists %v, the settings table %v", screen, table)
	}
}
