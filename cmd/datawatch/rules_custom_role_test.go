package main

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: role list design: a role of your own behaves like its base role, its rules text included.
func TestCustomRoleGetsTheRulesTextOfItsBase(t *testing.T) {
	session.SetRoleBaseResolver(func(name string) string {
		if name == "lead" {
			return "supervisor"
		}
		return name
	})
	t.Cleanup(func() { session.SetRoleBaseResolver(func(name string) string { return name }) })
	src := &fakeRulesSource{text: "rule one"}
	r := rulesRecipients{
		list: func() []*session.Session {
			return []*session.Session{{FullID: "h-aa01", LaunchRole: "lead", State: session.StateRunning}}
		},
		requests: &fakeRulesRequests{}, src: src, cfg: &config.Config{},
	}
	got, err := r.Recipients(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("recipients = %+v, %v", got, err)
	}
	sent, err := delivery.BuildRulesBundle(context.Background(), got[0].Inputs, got[0].Uncovered, got[0].Role, "")
	if err != nil {
		t.Fatal(err)
	}
	named, err := rulesBundleOf(context.Background(), src, &config.Config{}, "lead", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent.Text, "rule one") || named.Version != sent.Version {
		t.Fatalf("sent %q version %s, named version %s", sent.Text, sent.Version, named.Version)
	}
}
