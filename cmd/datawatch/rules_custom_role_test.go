package main

import (
	"context"
	"strings"
	"testing"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/delivery"
	"github.com/dmz006/datawatch/internal/pause"
	"github.com/dmz006/datawatch/internal/session"
)

// Source: role list design: a role of your own behaves like its base role, its rules text included.
// Stand-ins: fakeRulesSource and fakeRulesRequests; rules text reaching a live session stays unverified.
func TestCustomRoleGetsTheRulesTextOfItsBase(t *testing.T) {
	prev := roleList
	t.Cleanup(func() {
		roleList = prev
		session.SetRoleBaseResolver(func(name string) string { return name })
		pause.SetRoleNames(nil)
	})
	list, err := wireRoles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := list.Add("lead", "", "supervisor"); err != nil {
		t.Fatal(err)
	}
	wireRoleResolvers()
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
	if len(got[0].Uncovered) != 0 {
		t.Fatalf("a supervisor-based role is listed as having no rule text: %v", got[0].Uncovered)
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
