package settings_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/dmz006/datawatch/internal/proxy"
	"github.com/dmz006/datawatch/internal/settings"
)

const referenceChild = "SETTINGS_REFERENCE_CHILD"

// Source: settings table design, later correction 10(a): every table key has an entry in the config reference.
func TestEveryTableKeyIsInTheConfigReference(t *testing.T) {
	// A declaration cannot be removed and the table's own tests expect only their keys, so declare in a child.
	if os.Getenv(referenceChild) == "" {
		child := exec.Command(os.Args[0], "-test.run=^TestEveryTableKeyIsInTheConfigReference$")
		child.Env = append(os.Environ(), referenceChild+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	proxy.DeclareSettings()
	raw, err := os.ReadFile("../../docs/config-reference.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// A node, not a map: the file repeats some blocks, which a map decode refuses.
	var document yaml.Node
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	declared := settings.All()
	if len(declared) == 0 || len(document.Content) == 0 {
		t.Fatalf("%d table keys against %d YAML documents", len(declared), len(document.Content))
	}
	for _, s := range declared {
		if !hasEntry(document.Content[0], strings.Split(s.Key, ".")) {
			t.Errorf("docs/config-reference.yaml has no entry for %s", s.Key)
		}
	}
}

func hasEntry(node *yaml.Node, path []string) bool {
	if len(path) == 0 {
		return true
	}
	for i := 0; node.Kind == yaml.MappingNode && i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == path[0] && hasEntry(node.Content[i+1], path[1:]) {
			return true
		}
	}
	return false
}
