package protocol

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cerera/config"
	"github.com/cerera/core/block"
	"github.com/cerera/core/chain"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/icenet/service"
	"github.com/cerera/internal/message"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

func newTestHost(t *testing.T) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func connectHosts(t *testing.T, a, b host.Host) {
	t.Helper()
	err := a.Connect(context.Background(), peer.AddrInfo{ID: b.ID(), Addrs: b.Addrs()})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
}

func handlerTestBlock(height int, prev common.Hash, seed string) *block.Block {
	return &block.Block{
		Head: &block.Header{Height: height, PrevHash: prev},
		Hash: common.BytesToHash([]byte(seed)),
	}
}

// testServiceProvider builds an in-memory chain with the given height and wraps
// it into a ServiceProvider suitable for protocol handlers.
func testServiceProvider(t *testing.T, height int) *service.ServiceProvider {
	t.Helper()
	cfg := &config.Config{
		Chain:  config.ChainConfig{ChainID: 25331, Path: "EMPTY"},
		IN_MEM: true,
	}
	bc, err := chain.Mold(cfg)
	if err != nil {
		t.Fatalf("Mold: %v", err)
	}
	gen := bc.GetLatestBlock()
	if height > 0 {
		blocks := make([]*block.Block, 0, height+1)
		blocks = append(blocks, gen)
		prev := gen.Hash
		for h := 1; h <= height; h++ {
			b := handlerTestBlock(h, prev, fmt.Sprintf("h%d", h))
			blocks = append(blocks, b)
			prev = b.Hash
		}
		if err := bc.Reorg(blocks); err != nil {
			t.Fatalf("Reorg setup: %v", err)
		}
	}
	sp, err := service.NewServiceProvider(bc, nil, nil)
	if err != nil {
		t.Fatalf("NewServiceProvider: %v", err)
	}
	return sp
}

// setupHandlerPair creates a connected server/client host pair where the server
// has all protocol handlers registered.
func setupHandlerPair(t *testing.T, serverSP *service.ServiceProvider) (server, client *Handler, serverHost, clientHost host.Host) {
	t.Helper()
	serverHost = newTestHost(t)
	clientHost = newTestHost(t)
	connectHosts(t, clientHost, serverHost)

	server = NewHandler(serverHost, serverSP, types.Address{}, "test-1.0")
	server.RegisterHandlers()
	client = NewHandler(clientHost, nil, types.Address{}, "test-1.0")
	return server, client, serverHost, clientHost
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestRequestStatusOverWire(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, testServiceProvider(t, 5))

	resp, err := client.RequestStatus(testCtx(t), serverHost.ID())
	if err != nil {
		t.Fatalf("RequestStatus: %v", err)
	}
	if resp.Height != 5 {
		t.Fatalf("height = %d, want 5", resp.Height)
	}
	if resp.ChainID != 25331 {
		t.Fatalf("chainID = %d, want 25331", resp.ChainID)
	}
	if resp.Status.GenesisHash == (common.Hash{}) {
		t.Fatal("expected non-zero genesis hash in status")
	}
}

func TestRequestStatusWithoutServiceProvider(t *testing.T) {
	// Server without a service provider must still answer with zero-value status.
	_, client, serverHost, _ := setupHandlerPair(t, nil)

	resp, err := client.RequestStatus(testCtx(t), serverHost.ID())
	if err != nil {
		t.Fatalf("RequestStatus: %v", err)
	}
	if resp.Height != 0 {
		t.Fatalf("height = %d, want 0", resp.Height)
	}
}

func TestRequestBlocksOverWire(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, testServiceProvider(t, 10))

	blocks, err := client.RequestBlocks(testCtx(t), serverHost.ID(), 1, 5)
	if err != nil {
		t.Fatalf("RequestBlocks: %v", err)
	}
	if len(blocks) != 5 {
		t.Fatalf("got %d blocks, want 5", len(blocks))
	}
	for i, b := range blocks {
		if b.Head.Height != i+1 {
			t.Fatalf("block %d has height %d", i, b.Head.Height)
		}
	}
}

func TestRequestBlocksBeyondHead(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, testServiceProvider(t, 3))

	blocks, err := client.RequestBlocks(testCtx(t), serverHost.ID(), 2, 10)
	if err != nil {
		t.Fatalf("RequestBlocks: %v", err)
	}
	// Server chain has heights 0..3, request starts at 2 -> blocks 2 and 3.
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2", len(blocks))
	}
}

func TestRequestBlocksWithoutServiceProvider(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, nil)

	blocks, err := client.RequestBlocks(testCtx(t), serverHost.ID(), 1, 5)
	if err != nil {
		t.Fatalf("RequestBlocks: %v", err)
	}
	if len(blocks) != 0 {
		t.Fatalf("got %d blocks, want 0", len(blocks))
	}
}

func TestPingPongOverWire(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, nil)

	rtt, err := client.Ping(testCtx(t), serverHost.ID())
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if rtt < 0 {
		t.Fatalf("negative RTT: %v", rtt)
	}
}

func TestBroadcastNewBlockCallback(t *testing.T) {
	server, client, _, clientHost := setupHandlerPair(t, nil)

	received := make(chan *block.Block, 1)
	server.SetOnNewBlock(func(b *block.Block, from peer.ID) {
		if from != clientHost.ID() {
			t.Errorf("callback from %s, want %s", from, clientHost.ID())
		}
		received <- b
	})

	sent := handlerTestBlock(7, common.BytesToHash([]byte("prev")), "broadcast-7")
	if err := client.BroadcastNewBlock(testCtx(t), server.host.ID(), sent); err != nil {
		t.Fatalf("BroadcastNewBlock: %v", err)
	}

	select {
	case got := <-received:
		if got.Hash != sent.Hash {
			t.Fatalf("block hash %s, want %s", got.Hash, sent.Hash)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for onNewBlock callback")
	}
}

func TestBroadcastNewTxCallback(t *testing.T) {
	server, client, _, _ := setupHandlerPair(t, nil)

	received := make(chan *types.GTransaction, 1)
	server.SetOnNewTx(func(tx *types.GTransaction, _ peer.ID) {
		received <- tx
	})

	sent := testProtocolTx()
	if err := client.BroadcastNewTx(testCtx(t), server.host.ID(), sent); err != nil {
		t.Fatalf("BroadcastNewTx: %v", err)
	}

	select {
	case got := <-received:
		if got.Hash() != sent.Hash() {
			t.Fatalf("tx hash %s, want %s", got.Hash(), sent.Hash())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for onNewTx callback")
	}
}

func TestSendConsensusMessageCallback(t *testing.T) {
	server, client, _, _ := setupHandlerPair(t, nil)

	received := make(chan *ConsensusMessage, 1)
	server.SetOnConsensusMsg(func(m *ConsensusMessage, _ peer.ID) {
		received <- m
	})

	msg := NewConsensusMessage(message.MType(1), []byte("consensus-payload"), client.host.ID(), []byte("sig"))
	if err := client.SendConsensusMessage(testCtx(t), server.host.ID(), msg); err != nil {
		t.Fatalf("SendConsensusMessage: %v", err)
	}

	select {
	case got := <-received:
		if string(got.Payload) != "consensus-payload" {
			t.Fatalf("payload %q, want %q", got.Payload, "consensus-payload")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for onConsensusMsg callback")
	}
}

func TestVoteMessageCallback(t *testing.T) {
	server, client, _, _ := setupHandlerPair(t, nil)

	received := make(chan *VoteMessage, 1)
	server.SetOnVote(func(m *VoteMessage, _ peer.ID) {
		received <- m
	})

	hash := common.BytesToHash([]byte("vote-block"))
	s, err := client.host.NewStream(testCtx(t), server.host.ID(), ConsensusProtocolID)
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	defer s.Close()
	if err := NewEncoder(s).Encode(NewVoteMessage(hash, 9, true, types.Address{}, []byte("sig"))); err != nil {
		t.Fatalf("Encode vote: %v", err)
	}

	select {
	case got := <-received:
		if got.BlockHash != hash || got.BlockHeight != 9 || !got.Vote {
			t.Fatalf("unexpected vote: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for onVote callback")
	}
}

func TestRequestStatusToUnreachablePeer(t *testing.T) {
	client := NewHandler(newTestHost(t), nil, types.Address{}, "test-1.0")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := client.RequestStatus(ctx, peer.ID("nonexistent-peer")); err == nil {
		t.Fatal("expected error requesting status from unreachable peer")
	}
}

func TestRequestBlocksClampsOversizedCount(t *testing.T) {
	_, client, serverHost, _ := setupHandlerPair(t, testServiceProvider(t, 10))

	// A malicious peer could ask for a huge count; the server must clamp it.
	blocks, err := client.RequestBlocks(testCtx(t), serverHost.ID(), 0, 100000)
	if err != nil {
		t.Fatalf("RequestBlocks: %v", err)
	}
	if len(blocks) > MaxBlocksPerRequest {
		t.Fatalf("server returned %d blocks, want at most %d", len(blocks), MaxBlocksPerRequest)
	}
	if len(blocks) != 11 { // genesis + 10 blocks
		t.Fatalf("blocks = %d, want 11", len(blocks))
	}
}

func TestStatusRejectsDifferentChainID(t *testing.T) {
	_, _, serverHost, clientHost := setupHandlerPair(t, testServiceProvider(t, 5))
	ctx := testCtx(t)

	s, err := clientHost.NewStream(ctx, serverHost.ID(), StatusProtocolID)
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	defer s.Close()

	// Declare a chain ID different from the server's (25331).
	if err := NewEncoder(s).Encode(NewStatusRequest(999, "test-1.0", common.Hash{}, types.Address{})); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	_ = s.CloseWrite()

	// The server must drop the stream without a response.
	if _, err := NewDecoder(s).Decode(); err == nil {
		t.Fatal("expected stream to be dropped for a mismatched chain ID")
	}
}

func TestStatusAllowsUnspecifiedChainID(t *testing.T) {
	_, _, serverHost, clientHost := setupHandlerPair(t, testServiceProvider(t, 5))
	ctx := testCtx(t)

	s, err := clientHost.NewStream(ctx, serverHost.ID(), StatusProtocolID)
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	defer s.Close()

	// Chain ID 0 means "unspecified" (legacy clients) and must be let through.
	if err := NewEncoder(s).Encode(NewStatusRequest(0, "test-1.0", common.Hash{}, types.Address{})); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	resp, err := NewDecoder(s).Decode()
	if err != nil {
		t.Fatalf("expected status response for unspecified chain ID, got error: %v", err)
	}
	if _, ok := resp.(*StatusResponse); !ok {
		t.Fatalf("unexpected response type %T", resp)
	}
}
