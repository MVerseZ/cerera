package sync

import (
	"testing"

	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/events"
	"github.com/cerera/internal/observer"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestHandleNewBlockNil(t *testing.T) {
	m, _ := testSyncManager(t, 1)

	if err := m.HandleNewBlock(nil, peer.ID("p")); err == nil {
		t.Fatal("expected error for nil block")
	}
	if err := m.HandleNewBlock(&block.Block{}, peer.ID("p")); err == nil {
		t.Fatal("expected error for block without header")
	}
}

func TestHandleNewBlockOldHeightSkipped(t *testing.T) {
	m, _ := testSyncManager(t, 5)
	fd := &mockForkDetector{}
	m.SetForkDetector(fd)

	old := syncTestBlock(2, common.Hash{}, "old-2")
	if err := m.HandleNewBlock(old, peer.ID("p")); err != nil {
		t.Fatalf("HandleNewBlock: %v", err)
	}
	if fd.competing != 0 || fd.orphanCalls != 0 {
		t.Fatalf("no fork handling expected for old block: competing=%d orphan=%d", fd.competing, fd.orphanCalls)
	}
}

func TestHandleNewBlockSameHeightSameHashIgnored(t *testing.T) {
	m, bc := testSyncManager(t, 3)
	fd := &mockForkDetector{}
	m.SetForkDetector(fd)

	local := bc.GetBlockByHeight(3)
	same := &block.Block{
		Head: &block.Header{Height: 3, PrevHash: local.Head.PrevHash},
		Hash: local.Hash,
	}
	if err := m.HandleNewBlock(same, peer.ID("p")); err != nil {
		t.Fatalf("HandleNewBlock: %v", err)
	}
	if fd.competing != 0 {
		t.Fatalf("same-hash block must not trigger competing handler, got %d", fd.competing)
	}
}

func TestHandleNewBlockNextBlockAdded(t *testing.T) {
	m, bc := testSyncManager(t, 3)
	fd := &mockForkDetector{}
	m.SetForkDetector(fd)

	bus := observer.NewBus()
	headUpdates := 0
	bus.Subscribe(observer.SubscriberFunc(func(ev events.Event) error {
		if ev.Kind == events.ChainHeadUpdated {
			headUpdates++
		}
		return nil
	}))
	m.SetEventPublisher(bus)

	head := bc.GetLatestBlock()
	next := syncTestBlock(4, head.Hash, "next-4")

	if err := m.HandleNewBlock(next, peer.ID("p")); err != nil {
		t.Fatalf("HandleNewBlock: %v", err)
	}
	if got := bc.GetLatestBlock().Head.Height; got != 4 {
		t.Fatalf("chain height = %d, want 4", got)
	}
	if fd.linked != 1 {
		t.Fatalf("OnBlockLinked calls = %d, want 1", fd.linked)
	}
	if headUpdates != 1 {
		t.Fatalf("ChainHeadUpdated events = %d, want 1", headUpdates)
	}
}

func TestHandleNewBlockNextBlockPrevMismatch(t *testing.T) {
	m, _ := testSyncManager(t, 3)
	fd := &mockForkDetector{}
	m.SetForkDetector(fd)

	forked := syncTestBlock(4, common.BytesToHash([]byte("alien-parent")), "fork-4")
	if err := m.HandleNewBlock(forked, peer.ID("p")); err != nil {
		t.Fatalf("HandleNewBlock: %v", err)
	}
	if fd.prevMismatch != 1 {
		t.Fatalf("OnPrevHashMismatch calls = %d, want 1", fd.prevMismatch)
	}
	if fd.orphanCalls != 1 {
		t.Fatalf("ProcessOrphan calls = %d, want 1", fd.orphanCalls)
	}
}

func TestHandleNewBlockFarAheadStoredAsOrphan(t *testing.T) {
	m, bc := testSyncManager(t, 3)
	fd := &mockForkDetector{}
	m.SetForkDetector(fd)

	ahead := syncTestBlock(10, common.BytesToHash([]byte("unknown-parent")), "ahead-10")
	if err := m.HandleNewBlock(ahead, peer.ID("p")); err != nil {
		t.Fatalf("HandleNewBlock: %v", err)
	}
	if fd.orphanCalls != 1 {
		t.Fatalf("ProcessOrphan calls = %d, want 1", fd.orphanCalls)
	}
	if got := bc.GetLatestBlock().Head.Height; got != 3 {
		t.Fatalf("chain height must stay 3, got %d", got)
	}
}

func TestManagerGettersAndCallbacks(t *testing.T) {
	m, _ := testSyncManager(t, 1)
	m.progress = NewSyncProgress()

	if m.IsSyncing() {
		t.Fatal("fresh manager must not be syncing")
	}
	if m.GetSyncPeer() != "" {
		t.Fatalf("sync peer = %q, want empty", m.GetSyncPeer())
	}
	if got := m.GetProgress().State; got != StateIdle {
		t.Fatalf("progress state = %v, want Idle", got)
	}

	completed := false
	m.SetOnSyncComplete(func() { completed = true })
	m.onSyncComplete()
	if !completed {
		t.Fatal("onSyncComplete callback not wired")
	}
}

func TestApplyVaultSnapshotChunkNoProvider(t *testing.T) {
	m := &Manager{}
	if err := m.applyVaultSnapshotChunk(0, nil); err == nil {
		t.Fatal("expected error without service provider")
	}
	if got := m.localVaultKindCount(0); got != 0 {
		t.Fatalf("localVaultKindCount without provider = %d, want 0", got)
	}
}

func TestSyncChainWithPeerSkipsWhenAlreadySyncing(t *testing.T) {
	m, _ := testSyncManager(t, 1)
	m.isSyncing = true
	m.syncPeer = peer.ID("busy")

	// Must return immediately without touching progress or the network.
	m.syncChainWithPeer(peer.ID("other"), 1, 10)

	if !m.IsSyncing() || m.GetSyncPeer() != peer.ID("busy") {
		t.Fatalf("sync state clobbered: syncing=%v peer=%s", m.IsSyncing(), m.GetSyncPeer())
	}
}
