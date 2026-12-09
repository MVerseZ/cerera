package sync

import (
	"context"
	"testing"
	"time"

	"github.com/cerera/core/types"
	"github.com/cerera/icenet/protocol"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestFetcherBatchSizeClamping(t *testing.T) {
	f := NewFetcher(context.Background(), nil, nil, NewPeerSyncTracker())
	defer f.Stop()

	if got := f.GetBatchSize(); got != DefaultBatchSize {
		t.Fatalf("default batch size = %d, want %d", got, DefaultBatchSize)
	}

	f.SetBatchSize(1)
	if got := f.GetBatchSize(); got != MinBatchSize {
		t.Fatalf("batch size below min = %d, want %d", got, MinBatchSize)
	}

	f.SetBatchSize(100000)
	if got := f.GetBatchSize(); got != MaxBatchSize {
		t.Fatalf("batch size above max = %d, want %d", got, MaxBatchSize)
	}

	f.SetBatchSize(42)
	if got := f.GetBatchSize(); got != 42 {
		t.Fatalf("batch size = %d, want 42", got)
	}
}

func TestFetcherAdaptiveBatchSize(t *testing.T) {
	f := NewFetcher(context.Background(), nil, nil, NewPeerSyncTracker())
	defer f.Stop()

	f.SetBatchSize(100)
	f.AdaptiveBatchSize(100*time.Millisecond, 0.95)
	if got := f.GetBatchSize(); got != 110 {
		t.Fatalf("fast network: batch = %d, want 110", got)
	}

	f.AdaptiveBatchSize(3*time.Second, 0.9)
	if got := f.GetBatchSize(); got != 100 {
		t.Fatalf("slow network: batch = %d, want 100", got)
	}

	f.AdaptiveBatchSize(100*time.Millisecond, 0.3)
	if got := f.GetBatchSize(); got != 90 {
		t.Fatalf("low success rate: batch = %d, want 90", got)
	}

	// Middle conditions: unchanged.
	f.AdaptiveBatchSize(time.Second, 0.7)
	if got := f.GetBatchSize(); got != 90 {
		t.Fatalf("neutral conditions: batch = %d, want 90", got)
	}

	// Clamped at bounds.
	f.SetBatchSize(MaxBatchSize)
	f.AdaptiveBatchSize(100*time.Millisecond, 1.0)
	if got := f.GetBatchSize(); got != MaxBatchSize {
		t.Fatalf("upper clamp: batch = %d, want %d", got, MaxBatchSize)
	}
	f.SetBatchSize(MinBatchSize)
	f.AdaptiveBatchSize(5*time.Second, 0.1)
	if got := f.GetBatchSize(); got != MinBatchSize {
		t.Fatalf("lower clamp: batch = %d, want %d", got, MinBatchSize)
	}
}

func TestFetcherCreateTasksRoundRobin(t *testing.T) {
	f := NewFetcher(context.Background(), nil, nil, NewPeerSyncTracker())
	defer f.Stop()
	f.SetBatchSize(10)

	peers := []*PeerSyncState{
		{PeerID: peer.ID("a"), Height: 100},
		{PeerID: peer.ID("b"), Height: 100},
	}

	tasks := f.createTasks(1, 25, peers)
	if len(tasks) != 3 {
		t.Fatalf("got %d tasks, want 3", len(tasks))
	}
	if tasks[0].StartHeight != 1 || tasks[0].Count != 10 {
		t.Fatalf("task0 = %+v", tasks[0])
	}
	if tasks[1].StartHeight != 11 || tasks[1].Count != 10 {
		t.Fatalf("task1 = %+v", tasks[1])
	}
	if tasks[2].StartHeight != 21 || tasks[2].Count != 5 {
		t.Fatalf("task2 = %+v", tasks[2])
	}
	if tasks[0].PeerID != peer.ID("a") || tasks[1].PeerID != peer.ID("b") || tasks[2].PeerID != peer.ID("a") {
		t.Fatalf("round-robin broken: %s %s %s", tasks[0].PeerID, tasks[1].PeerID, tasks[2].PeerID)
	}
}

func TestFetcherFetchBlocksInvalidRange(t *testing.T) {
	f := NewFetcher(context.Background(), nil, nil, NewPeerSyncTracker())
	defer f.Stop()

	if _, err := f.FetchBlocks(10, 5); err == nil {
		t.Fatal("expected error for inverted range")
	}
}

func TestFetcherFetchBlocksNoPeers(t *testing.T) {
	f := NewFetcher(context.Background(), nil, nil, NewPeerSyncTracker())
	defer f.Stop()

	if _, err := f.FetchBlocks(1, 10); err == nil {
		t.Fatal("expected error when no peers available")
	}
}

func newSyncTestHost(t *testing.T) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

// setupFetchPair builds a server host serving chain blocks over the sync
// protocol and a connected client fetcher that knows the server as a peer.
func setupFetchPair(t *testing.T, chainHeight int) (*Fetcher, peer.ID) {
	t.Helper()

	serverHost := newSyncTestHost(t)
	clientHost := newSyncTestHost(t)
	if err := clientHost.Connect(context.Background(), peer.AddrInfo{ID: serverHost.ID(), Addrs: serverHost.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	m, _ := testSyncManager(t, chainHeight)
	server := protocol.NewHandler(serverHost, m.serviceProvider, types.Address{}, "test-1.0")
	server.RegisterHandlers()

	clientHandler := protocol.NewHandler(clientHost, nil, types.Address{}, "test-1.0")
	tracker := NewPeerSyncTracker()
	tracker.UpdatePeer(serverHost.ID(), 100, protocol.Status{})

	f := NewFetcher(context.Background(), clientHost, clientHandler, tracker)
	t.Cleanup(f.Stop)
	return f, serverHost.ID()
}

func TestFetcherFetchBlocksOverWire(t *testing.T) {
	f, _ := setupFetchPair(t, 10)

	blocks, err := f.FetchBlocks(1, 10)
	if err != nil {
		t.Fatalf("FetchBlocks: %v", err)
	}
	if len(blocks) != 10 {
		t.Fatalf("got %d blocks, want 10", len(blocks))
	}
	for i, b := range blocks {
		if b.Head.Height != i+1 {
			t.Fatalf("blocks out of order at %d: height %d", i, b.Head.Height)
		}
	}
}

func TestFetcherFetchBlocksPartialRange(t *testing.T) {
	f, _ := setupFetchPair(t, 5)

	// Request past the peer head: only available blocks are returned.
	blocks, err := f.FetchBlocks(3, 8)
	if err != nil {
		t.Fatalf("FetchBlocks: %v", err)
	}
	if len(blocks) != 3 {
		t.Fatalf("got %d blocks, want 3 (heights 3..5)", len(blocks))
	}
}

func TestFetcherFetchSingleBlock(t *testing.T) {
	f, serverID := setupFetchPair(t, 5)

	b, err := f.FetchSingleBlock(4, serverID)
	if err != nil {
		t.Fatalf("FetchSingleBlock: %v", err)
	}
	if b.Head.Height != 4 {
		t.Fatalf("height = %d, want 4", b.Head.Height)
	}
}

func TestFetcherFetchSingleBlockMissing(t *testing.T) {
	f, serverID := setupFetchPair(t, 2)

	if _, err := f.FetchSingleBlock(100, serverID); err == nil {
		t.Fatal("expected error for block beyond peer head")
	}
}

func TestFetcherFetchBlocksWithRetryFailure(t *testing.T) {
	// Peer is tracked but serves no sync protocol: every attempt fails.
	serverHost := newSyncTestHost(t)
	clientHost := newSyncTestHost(t)
	if err := clientHost.Connect(context.Background(), peer.AddrInfo{ID: serverHost.ID(), Addrs: serverHost.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	tracker := NewPeerSyncTracker()
	tracker.UpdatePeer(serverHost.ID(), 10, protocol.Status{})

	clientHandler := protocol.NewHandler(clientHost, nil, types.Address{}, "test-1.0")
	f := NewFetcher(context.Background(), clientHost, clientHandler, tracker)
	defer f.Stop()

	if _, err := f.FetchBlocksWithRetry(1, 5); err == nil {
		t.Fatal("expected error after retries against non-serving peer")
	}
	if got := tracker.GetPeer(serverHost.ID()).FailureCount; got == 0 {
		t.Fatal("expected failures recorded for non-serving peer")
	}
}
