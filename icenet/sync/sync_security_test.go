package sync

import (
	"context"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/peers"
	"github.com/cerera/icenet/protocol"
	"github.com/cerera/icenet/service"
	"github.com/cerera/internal/validation"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestSyncChainWithPeerAbortsOnInvalidBlock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	newHost := func() host.Host {
		h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
		if err != nil {
			t.Fatalf("libp2p.New: %v", err)
		}
		t.Cleanup(func() { _ = h.Close() })
		return h
	}
	serverHost := newHost()
	clientHost := newHost()
	if err := clientHost.Connect(ctx, peer.AddrInfo{ID: serverHost.ID(), Addrs: serverHost.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	cfg := &config.Config{Chain: config.ChainConfig{ChainID: 11, Path: "EMPTY"}, IN_MEM: true}
	serverChain, err := chain.Mold(cfg)
	if err != nil {
		t.Fatalf("server Mold: %v", err)
	}
	defer serverChain.Stop()
	clientChain, err := chain.Mold(cfg)
	if err != nil {
		t.Fatalf("client Mold: %v", err)
	}
	defer clientChain.Stop()

	// Server serves a block whose declared hash does not match its header.
	bad := &block.Block{
		Head: &block.Header{
			Height:     1,
			Index:      1,
			ChainId:    11,
			Difficulty: 1,
			GasLimit:   750000,
			PrevHash:   serverChain.GetLatestBlock().Hash,
			Timestamp:  uint64(time.Now().UnixMilli()),
		},
		Hash: common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000001"),
	}
	if err := serverChain.UpdateChain(bad); err != nil {
		t.Fatalf("server UpdateChain: %v", err)
	}

	serverSP, err := service.NewServiceProvider(serverChain, nil, nil)
	if err != nil {
		t.Fatalf("server NewServiceProvider: %v", err)
	}
	serverHandler := protocol.NewHandler(serverHost, serverSP, types.Address{}, "test")
	serverHandler.RegisterHandlers()

	bv := &validation.BlockValidator{ChainID: 11, SkipPoWAtGenesis: true}
	clientSP, err := service.NewServiceProvider(clientChain, nil, bv)
	if err != nil {
		t.Fatalf("client NewServiceProvider: %v", err)
	}
	pm := peers.NewManager(ctx, clientHost, 10)
	tracker := NewPeerSyncTracker()
	tracker.UpdatePeer(serverHost.ID(), 1, protocol.Status{})
	clientHandler := protocol.NewHandler(clientHost, clientSP, types.Address{}, "test")
	m := &Manager{
		host:            clientHost,
		handler:         clientHandler,
		peerManager:     pm,
		serviceProvider: clientSP,
		progress:        NewSyncProgress(),
		peerTracker:     tracker,
		ctx:             ctx,
		cancel:          cancel,
	}
	m.fetcher = NewFetcher(ctx, clientHost, clientHandler, tracker)

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.syncChainWithPeer(serverHost.ID(), 0, 1)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("syncChainWithPeer hung in an infinite loop on invalid block")
	}
	if clientChain.GetLatestBlock().Head.Height != 0 {
		t.Fatal("invalid block must not be added to local chain")
	}
	if m.IsSyncing() {
		t.Fatal("sync manager must release isSyncing after aborting invalid batch")
	}
}
