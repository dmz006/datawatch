package server

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/settings"
)

// Source: settings table design, "Web screen": the settings the proxy screen saves equal the table's.
func TestWebProxyScreenKeysEqualTheTable(t *testing.T) {
	const render = `
const src = require('fs').readFileSync('web/app.js', 'utf8');
const from = src.indexOf('function loadProxySettings(');
const fn = src.slice(from, src.indexOf('\n}', from) + 2);
const el = { innerHTML: '' };
new Function('document', 'apiFetch', '_fedMsg', 't', 'escHtml', fn + '\nloadProxySettings();')(
  { getElementById: () => el }, () => Promise.resolve({}), () => '', () => '', (x) => x);
setImmediate(() => console.log(JSON.stringify([...el.innerHTML.matchAll(/ProxySetting\('([^']+)'/g)].map(m => m[1]))));
`
	out, err := exec.Command("node", "-e", render).Output()
	if err != nil {
		t.Fatalf("running loadProxySettings: %v", err)
	}
	var screen []string
	if err := json.Unmarshal(out, &screen); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	slices.Sort(screen)

	var table []string
	for _, s := range settings.All() {
		if strings.HasPrefix(s.Key, "proxy.") {
			table = append(table, s.Key)
		}
	}
	if len(table) == 0 || !slices.Equal(screen, table) {
		t.Errorf("the web proxy screen saves %v, the settings table %v", screen, table)
	}
}
