package icenet

import (
	"context"
	"testing"

	"github.com/cerera/config"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestParseBootstrapPeersSkipsBareMultiaddrWithoutPeerID(t *testing.T) {
	h := newPubSubTestHost(t)
	d := &Discovery{
		host:      h,
		ctx:       context.Background(),
		connected: make(map[peer.ID]bool),
		cfg: &config.Config{
			NetCfg: config.NetworkConfig{
				SeedNodes: []string{
					"/ip4/127.0.0.1/tcp/31100",
					GetFullAddresses(h)[0],
				},
			},
		},
	}

	if err := d.parseBootstrapPeers(); err != nil {
		t.Fatalf("parseBootstrapPeers: %v", err)
	}
	if len(d.bootstrapPeers) != 1 || d.bootstrapPeers[0].ID != h.ID() {
		t.Fatalf("expected 1 parsed bootstrap peer, got %+v", d.bootstrapPeers)
	}
	if !d.hasConfiguredBootstrap {
		t.Fatal("node with configured seeds must still report configured bootstrap peers")
	}
}
