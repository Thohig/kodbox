package ormtornet_test

import (
	"context"
	"os"
	"testing"
	"time"

	"kodbox/internal/ormtornet"
)

// TestIdleLive är tyst förbi flera ping från en riktig tornväktare.
func TestIdleLive(t *testing.T) {
	url := os.Getenv("KODBOX_TOWER")
	if url == "" {
		t.Skip("KODBOX_TOWER är inte satt")
	}
	c, err := ormtornet.New(url, "ssh://kodbox")
	if err != nil {
		t.Fatal(err)
	}
	tower, err := c.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p := c.Enter(tower, ormtornet.NewWanderer())
	defer p.Close()
	for end := time.After(50 * time.Second); ; {
		select {
		case event := <-p.Events():
			switch event.(type) {
			case ormtornet.Lost, ormtornet.Ended:
				t.Fatalf("förbindelsen bröts: %T", event)
			}
		case <-end:
			return
		}
	}
}
