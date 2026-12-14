package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmz006/datawatch/internal/compute"
	"github.com/dmz006/datawatch/internal/config"
)

// Source: docs/operations.md "Pinning a model on a GPU node": clearing a pin stops the loading.
func TestPinKeeperFollowsTheNodeRecord(t *testing.T) {
	changes := map[string]func(*compute.Registry, compute.Node) error{
		"pin cleared": func(r *compute.Registry, n compute.Node) error {
			n.NodePinnedModel = ""
			return r.Update(&n)
		},
		"node deleted": func(r *compute.Registry, n compute.Node) error { return r.Delete(n.Name) },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var loads atomic.Int32
			// Nothing is ever reported loaded, so every check of a pinned node asks for a load.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/generate" {
					loads.Add(1)
				}
				_, _ = w.Write([]byte(`{"models":[]}`))
			}))
			t.Cleanup(srv.Close)
			reg, err := compute.NewRegistry(filepath.Join(t.TempDir(), "nodes.json"))
			if err != nil {
				t.Fatal(err)
			}
			node := compute.Node{Name: "gpu1", Kind: compute.KindOllama, Address: srv.URL, NodePinnedModel: "qwen3:8b"}
			if err := reg.Add(&node); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			stop := startPinKeepers(ctx, &config.Config{PinCheckSeconds: 1}, reg, nil, nil)
			t.Cleanup(stop)

			deadline := time.Now().Add(5 * time.Second)
			for loads.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if loads.Load() == 0 {
				t.Fatal("the pinned node was never asked to load its model")
			}
			if err := change(reg, node); err != nil {
				t.Fatal(err)
			}
			time.Sleep(200 * time.Millisecond) // lets a check already under way finish
			before := loads.Load()
			time.Sleep(2500 * time.Millisecond)
			if after := loads.Load(); after != before {
				t.Fatalf("%d more load requests after the change, want 0", after-before)
			}
		})
	}
}
