package ops_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/dmz006/datawatch/internal/ops"
	"github.com/dmz006/datawatch/internal/whois"
)

type sampleIn struct {
	Reason string `json:"reason" required:"true"`
	Count  int    `json:"count" required:"true"`
	Note   string `json:"note,omitempty"`
}

type sampleOut struct {
	Echo string `json:"echo"`
}

func sample() ops.Definition {
	return ops.Definition{
		ID:         "sample.set",
		Input:      reflect.TypeFor[sampleIn](),
		Output:     reflect.TypeFor[sampleOut](),
		Record:     ops.Record{Kind: "sample entry", AuditAction: "sample_set"},
		Permission: "sample:write",
		Level:      "all",
		Mode:       ops.Immediate,
		Names: ops.Names{
			REST: ops.RESTName{Method: "POST", Path: "/api/sample"},
			MCP:  "sample_set",
			CLI:  ops.CLIName{Words: []string{"sample"}, Reply: ops.Reply{Form: ops.ReplyJSON}},
			Chat: ops.ChatName{Verb: "sample", RestField: "reason", Reply: ops.Reply{Form: ops.ReplyTitleBody, Title: "sample"}},
		},
		Surfaces: ops.Surfaces{
			REST:    ops.Offer{Offered: true},
			MCP:     ops.Offer{Offered: true},
			CLI:     ops.Offer{Offered: true},
			Chat:    ops.Offer{Offered: true},
			OpenAPI: ops.Offer{Offered: true},
			WebApp:  ops.WebApp{Reason: "a test sample"},
		},
	}
}

type world struct {
	reg              *ops.Registry
	ran              []sampleIn
	records, audits  []ops.Action
	refuse, writeErr error
}

func newWorld(t *testing.T, bind bool) *world {
	t.Helper()
	w := &world{}
	w.reg = &ops.Registry{
		Gate: func(_ context.Context, _ ops.Call, def ops.Definition) error {
			if def.Permission != "sample:write" {
				t.Errorf("gate asked for %q", def.Permission)
			}
			return w.refuse
		},
		Record: func(_ context.Context, a ops.Action) error { w.records = append(w.records, a); return w.writeErr },
		Audit:  func(_ context.Context, a ops.Action) error { w.audits = append(w.audits, a); return nil },
	}
	if err := w.reg.Register(sample()); err != nil {
		t.Fatal(err)
	}
	if bind {
		err := w.reg.Bind("sample.set", func(_ context.Context, _ ops.Call, in any) (any, error) {
			got := in.(sampleIn)
			w.ran = append(w.ran, got)
			return sampleOut{Echo: got.Reason}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *world) call(body string) (json.RawMessage, error) {
	caller := whois.Caller{Kind: whois.CallerPeer, Peer: "north", Surface: whois.SurfaceREST, ClaimedName: "ana"}
	return w.reg.Call(context.Background(), "sample.set", ops.Call{Caller: caller}, []byte(body))
}

func (w *world) assertNothingHappened(t *testing.T) {
	t.Helper()
	if len(w.ran)+len(w.records)+len(w.audits) != 0 {
		t.Fatalf("ran=%d records=%d audits=%d, want none", len(w.ran), len(w.records), len(w.audits))
	}
}

// Source: design of the operation definition (piece 58), "the one place a call is run".
func TestRegistryCall(t *testing.T) {
	t.Run("decodes, runs, records and audits", func(t *testing.T) {
		w := newWorld(t, true)
		out, err := w.call(`{"reason":"freeze","count":0}`)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != `{"echo":"freeze"}` {
			t.Fatalf("output = %s", out)
		}
		if want := (sampleIn{Reason: "freeze"}); len(w.ran) != 1 || w.ran[0] != want {
			t.Fatalf("handler got %+v, want one %+v", w.ran, want)
		}
		want := ops.Action{
			Operation: "sample.set",
			Record:    ops.Record{Kind: "sample entry", AuditAction: "sample_set"},
			By:        whois.Attribution{Caller: "peer:north", NameGiven: "ana", Surface: whois.SurfaceREST},
			Input:     sampleIn{Reason: "freeze"},
			Output:    sampleOut{Echo: "freeze"},
		}
		for name, got := range map[string][]ops.Action{"record": w.records, "audit": w.audits} {
			if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Fatalf("%s = %+v, want one %+v", name, got, want)
			}
		}
	})

	t.Run("refuses bad input", func(t *testing.T) {
		for name, body := range map[string]string{
			"empty body":             ``,
			"required field absent":  `{"count":1}`,
			"required field null":    `{"reason":"x","count":null}`,
			"required text is empty": `{"reason":"","count":1}`,
			"wrong type":             `{"reason":"x","count":"one"}`,
			"not JSON":               `reason=x`,
		} {
			w := newWorld(t, true)
			if _, err := w.call(body); !errors.Is(err, ops.ErrBadInput) {
				t.Fatalf("%s: err = %v, want ErrBadInput", name, err)
			}
			w.assertNothingHappened(t)
		}
	})

	t.Run("the gate refuses", func(t *testing.T) {
		w := newWorld(t, true)
		w.refuse = errors.New("lacks sample:write")
		_, err := w.call(`{"reason":"x","count":1}`)
		if !errors.Is(err, ops.ErrRefused) || !errors.Is(err, w.refuse) {
			t.Fatalf("err = %v, want ErrRefused with the gate's reason", err)
		}
		w.assertNothingHappened(t)
	})

	t.Run("no handler is a named error", func(t *testing.T) {
		w := newWorld(t, false)
		out, err := w.call(`{"reason":"x","count":1}`)
		if !errors.Is(err, ops.ErrNoHandler) || out != nil {
			t.Fatalf("out = %s, err = %v, want ErrNoHandler", out, err)
		}
		w.assertNothingHappened(t)
	})

	t.Run("unknown operation", func(t *testing.T) {
		w := newWorld(t, true)
		if _, err := w.reg.Call(context.Background(), "sample.gone", ops.Call{}, nil); !errors.Is(err, ops.ErrUnknownOperation) {
			t.Fatalf("err = %v, want ErrUnknownOperation", err)
		}
	})

	t.Run("a missing gate, record writer or audit runs nothing", func(t *testing.T) {
		for _, remove := range []func(*ops.Registry){
			func(r *ops.Registry) { r.Gate = nil },
			func(r *ops.Registry) { r.Record = nil },
			func(r *ops.Registry) { r.Audit = nil },
		} {
			w := newWorld(t, true)
			remove(w.reg)
			if _, err := w.call(`{"reason":"x","count":1}`); !errors.Is(err, ops.ErrNotWired) {
				t.Fatalf("err = %v, want ErrNotWired", err)
			}
			w.assertNothingHappened(t)
		}
	})

	t.Run("a failed record is not a success", func(t *testing.T) {
		w := newWorld(t, true)
		w.writeErr = errors.New("disk full")
		_, err := w.call(`{"reason":"x","count":1}`)
		if !errors.Is(err, ops.ErrNotRecorded) || !errors.Is(err, w.writeErr) {
			t.Fatalf("err = %v, want ErrNotRecorded with the cause", err)
		}
		if len(w.audits) != 1 {
			t.Fatalf("audit lines = %d, want 1 although the record failed", len(w.audits))
		}
	})
}

// Source: design of the operation definition (piece 58): leaving a surface out needs a stated reason.
func TestRegisterNeedsEverySurfaceOfferedOrExplained(t *testing.T) {
	for name, change := range map[string]func(*ops.Definition){
		"left out with no reason":               func(d *ops.Definition) { d.Surfaces.MCP, d.Names.MCP = ops.Offer{}, "" },
		"offered with no name":                  func(d *ops.Definition) { d.Names.Chat = ops.ChatName{} },
		"named but left out":                    func(d *ops.Definition) { d.Surfaces.CLI = ops.Offer{Reason: "x"} },
		"no screen and no reason":               func(d *ops.Definition) { d.Surfaces.WebApp = ops.WebApp{} },
		"no permission":                         func(d *ops.Definition) { d.Permission = "" },
		"no level":                              func(d *ops.Definition) { d.Level = "" },
		"no id":                                 func(d *ops.Definition) { d.ID = "" },
		"input is not a struct":                 func(d *ops.Definition) { d.Input = reflect.TypeFor[string]() },
		"no input type":                         func(d *ops.Definition) { d.Input = nil },
		"no output":                             func(d *ops.Definition) { d.Output = nil },
		"no mode":                               func(d *ops.Definition) { d.Mode = "" },
		"chat rest field is not an input field": func(d *ops.Definition) { d.Names.Chat.RestField = "missing" },
	} {
		def := sample()
		change(&def)
		if err := (&ops.Registry{}).Register(def); !errors.Is(err, ops.ErrBadDefinition) {
			t.Errorf("%s: err = %v, want ErrBadDefinition", name, err)
		}
	}

	def := sample()
	def.Surfaces.MCP, def.Names.MCP = ops.Offer{Reason: "no agent needs it"}, ""
	reg := &ops.Registry{}
	if err := reg.Register(def); err != nil {
		t.Fatalf("left out with a reason: %v", err)
	}
	if got, ok := reg.Get("sample.set"); !ok || len(reg.All()) != 1 || got.Surfaces.MCP.Reason == "" {
		t.Fatalf("definition not listed: %+v %v", got, ok)
	}
}

// Source: design of the operation definition (piece 58): each name is typed once, in one definition.
func TestRegisterRefusesANameTakenByAnotherOperation(t *testing.T) {
	reg := &ops.Registry{}
	if err := reg.Register(sample()); err != nil {
		t.Fatal(err)
	}
	other := sample()
	other.ID = "sample.other"
	if err := reg.Register(other); !errors.Is(err, ops.ErrBadDefinition) {
		t.Fatalf("err = %v, want ErrBadDefinition", err)
	}
}

// differentNames is a definition that shares no id and no name with sample().
func differentNames(id string) ops.Definition {
	def := sample()
	def.ID = id
	def.Names.REST.Path = "/api/" + id
	def.Names.MCP = id
	def.Names.CLI.Words = []string{id}
	def.Names.Chat.Verb = id
	return def
}

// Source: design of the operation definition (piece 58): each name is typed once, in one definition.
func TestRegisterRefusesEachSurfaceNameTakenAlone(t *testing.T) {
	for surface, share := range map[string]func(d *ops.Definition){
		"rest": func(d *ops.Definition) { d.Names.REST = sample().Names.REST },
		"mcp":  func(d *ops.Definition) { d.Names.MCP = sample().Names.MCP },
		"cli":  func(d *ops.Definition) { d.Names.CLI.Words = sample().Names.CLI.Words },
		"chat": func(d *ops.Definition) { d.Names.Chat.Verb = sample().Names.Chat.Verb },
	} {
		reg := &ops.Registry{}
		if err := reg.Register(sample()); err != nil {
			t.Fatal(err)
		}
		other := differentNames("sample.other")
		share(&other)
		if err := reg.Register(other); !errors.Is(err, ops.ErrBadDefinition) {
			t.Errorf("%s: err = %v, want ErrBadDefinition for a name taken on that surface alone", surface, err)
		}
	}

	reg := &ops.Registry{}
	if err := reg.Register(sample()); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(differentNames("sample.other")); err != nil {
		t.Fatalf("a definition sharing no name: %v", err)
	}
	if err := reg.Register(differentNames("sample.set")); !errors.Is(err, ops.ErrBadDefinition) {
		t.Fatalf("same id with all names different: err = %v, want ErrBadDefinition", err)
	}
}

// Source: design of the operation definition (piece 58): an operation has one handler, bound by id.
func TestBindNeedsAKnownIDAndOneHandler(t *testing.T) {
	handler := func(context.Context, ops.Call, any) (any, error) { return nil, nil }
	reg := &ops.Registry{}
	if err := reg.Register(sample()); err != nil {
		t.Fatal(err)
	}
	if err := reg.Bind("sample.gone", handler); !errors.Is(err, ops.ErrUnknownOperation) {
		t.Fatalf("unknown id: err = %v, want ErrUnknownOperation", err)
	}
	if err := reg.Bind("sample.set", nil); !errors.Is(err, ops.ErrBadDefinition) {
		t.Fatalf("nil handler: err = %v, want ErrBadDefinition", err)
	}
	if err := reg.Bind("sample.set", handler); err != nil {
		t.Fatal(err)
	}
	if err := reg.Bind("sample.set", handler); !errors.Is(err, ops.ErrBadDefinition) {
		t.Fatalf("second handler: err = %v, want ErrBadDefinition", err)
	}
}

// Source: design of the operation definition (piece 58): listings do not change from run to run.
func TestAllListsDefinitionsByID(t *testing.T) {
	reg := &ops.Registry{}
	for _, id := range []string{"sample.c", "sample.a", "sample.b"} {
		if err := reg.Register(differentNames(id)); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, def := range reg.All() {
		got = append(got, def.ID)
	}
	if want := []string{"sample.a", "sample.b", "sample.c"}; !slices.Equal(got, want) {
		t.Fatalf("All() = %v, want %v", got, want)
	}
}
