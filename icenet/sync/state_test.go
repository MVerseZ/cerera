package sync

import (
	"testing"
	"time"

	"github.com/cerera/core/common"
	"github.com/cerera/core/storage"
	"github.com/cerera/icenet/protocol"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestSyncStateString(t *testing.T) {
	tests := []struct {
		state SyncState
		want  string
	}{
		{StateIdle, "Idle"},
		{StateSyncing, "Syncing"},
		{StateDownloading, "Downloading"},
		{StateValidating, "Validating"},
		{StateCatchingUp, "CatchingUp"},
		{SyncState(42), "Unknown"},
	}
	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("SyncState(%d).String() = %q, want %q", int(tt.state), got, tt.want)
		}
	}
}

func TestSyncProgressLifecycle(t *testing.T) {
	p := NewSyncProgress()
	if p.GetState() != StateIdle {
		t.Fatalf("initial state = %v, want Idle", p.GetState())
	}
	if p.IsSyncing() {
		t.Fatal("new progress must not be syncing")
	}

	p.StartSync(10, 110, peer.ID("sync-peer"))
	if p.GetState() != StateSyncing {
		t.Fatalf("state after StartSync = %v, want Syncing", p.GetState())
	}
	if !p.IsSyncing() {
		t.Fatal("expected IsSyncing after StartSync")
	}
	if p.SyncingPeer != peer.ID("sync-peer") {
		t.Fatalf("syncing peer = %s", p.SyncingPeer)
	}

	p.SetState(StateDownloading)
	if p.GetState() != StateDownloading {
		t.Fatalf("state = %v, want Downloading", p.GetState())
	}

	p.UpdateProgress(60, 50, 50, 1024)
	if got := p.Percentage(); got != 50.0 {
		t.Fatalf("Percentage() = %f, want 50.0", got)
	}
	if got := p.BlocksRemaining(); got != 50 {
		t.Fatalf("BlocksRemaining() = %d, want 50", got)
	}

	p.SetLastBlockHash(common.BytesToHash([]byte("last")))
	if p.LastBlockHash == (common.Hash{}) {
		t.Fatal("expected last block hash set")
	}

	p.RecordError("boom")
	p.RecordError("boom2")
	if p.ErrorCount != 2 || p.LastError != "boom2" {
		t.Fatalf("errors: count=%d last=%q", p.ErrorCount, p.LastError)
	}

	snap := p.GetProgress()
	if snap.CurrentHeight != 60 || snap.BlocksProcessed != 50 || snap.BytesReceived != 1024 {
		t.Fatalf("unexpected snapshot: height=%d processed=%d bytes=%d",
			snap.CurrentHeight, snap.BlocksProcessed, snap.BytesReceived)
	}

	if eta := p.EstimatedTimeRemaining(); eta < 0 {
		t.Fatalf("negative ETA: %v", eta)
	}

	p.Complete()
	if p.GetState() != StateIdle || p.IsSyncing() {
		t.Fatalf("state after Complete = %v", p.GetState())
	}
}

func TestSyncProgressPercentageEdgeCases(t *testing.T) {
	p := NewSyncProgress()
	// Target <= start: treated as complete.
	p.StartSync(5, 5, peer.ID("p"))
	if got := p.Percentage(); got != 100.0 {
		t.Fatalf("Percentage() = %f, want 100.0", got)
	}

	p.StartSync(10, 20, peer.ID("p"))
	p.UpdateProgress(25, 15, 15, 0)
	if got := p.BlocksRemaining(); got != 0 {
		t.Fatalf("BlocksRemaining() = %d, want clamped 0", got)
	}

	// No blocks processed yet: ETA is zero.
	if eta := p.EstimatedTimeRemaining(); eta != 0 {
		t.Fatalf("ETA with zero processed = %v, want 0", eta)
	}
}

func TestPeerSyncTrackerUpdateAndGet(t *testing.T) {
	tr := NewPeerSyncTracker()
	pid := peer.ID("peer-a")

	if got := tr.GetPeer(pid); got != nil {
		t.Fatalf("expected nil for unknown peer, got %+v", got)
	}

	tr.UpdatePeer(pid, 10, protocol.Status{ChainID: 1})
	st := tr.GetPeer(pid)
	if st == nil || st.Height != 10 || !st.IsUsable {
		t.Fatalf("unexpected state: %+v", st)
	}

	tr.UpdatePeer(pid, 15, protocol.Status{ChainID: 1})
	st = tr.GetPeer(pid)
	if st.Height != 15 {
		t.Fatalf("height after update = %d, want 15", st.Height)
	}

	tr.RecordBlocksReceived(pid, 7)
	tr.RecordBlocksReceived(pid, 3)
	tr.RecordLatency(pid, 42*time.Millisecond)
	st = tr.GetPeer(pid)
	if st.BlocksReceived != 10 {
		t.Fatalf("blocks received = %d, want 10", st.BlocksReceived)
	}
	if st.Latency != 42*time.Millisecond {
		t.Fatalf("latency = %v", st.Latency)
	}

	// Mutating the returned copy must not affect the tracker.
	st.Height = 999
	if tr.GetPeer(pid).Height != 15 {
		t.Fatal("GetPeer must return a copy")
	}
}

func TestPeerSyncTrackerFailureAndReset(t *testing.T) {
	tr := NewPeerSyncTracker()
	pid := peer.ID("flaky")
	tr.UpdatePeer(pid, 5, protocol.Status{})

	tr.RecordFailure(pid)
	tr.RecordFailure(pid)
	if !tr.GetPeer(pid).IsUsable {
		t.Fatal("peer must stay usable after 2 failures")
	}
	tr.RecordFailure(pid)
	if tr.GetPeer(pid).IsUsable {
		t.Fatal("peer must be unusable after 3 failures")
	}
	if got := tr.GetPeer(pid).FailureCount; got != 3 {
		t.Fatalf("failure count = %d, want 3", got)
	}

	tr.ResetPeer(pid)
	st := tr.GetPeer(pid)
	if !st.IsUsable || st.FailureCount != 0 {
		t.Fatalf("after reset: %+v", st)
	}

	// Recording to unknown peers must not panic.
	tr.RecordFailure(peer.ID("ghost"))
	tr.RecordBlocksReceived(peer.ID("ghost"), 1)
	tr.RecordLatency(peer.ID("ghost"), time.Second)
	tr.ResetPeer(peer.ID("ghost"))
}

func TestPeerSyncTrackerGetBestPeers(t *testing.T) {
	tr := NewPeerSyncTracker()
	tr.UpdatePeer(peer.ID("low"), 5, protocol.Status{})
	tr.UpdatePeer(peer.ID("high"), 20, protocol.Status{})
	tr.UpdatePeer(peer.ID("mid-slow"), 10, protocol.Status{})
	tr.UpdatePeer(peer.ID("mid-fast"), 10, protocol.Status{})
	tr.UpdatePeer(peer.ID("banned"), 100, protocol.Status{})
	tr.RecordLatency(peer.ID("mid-slow"), 2*time.Second)
	tr.RecordLatency(peer.ID("mid-fast"), 10*time.Millisecond)
	for i := 0; i < 3; i++ {
		tr.RecordFailure(peer.ID("banned"))
	}

	best := tr.GetBestPeers(0)
	if len(best) != 4 {
		t.Fatalf("got %d peers, want 4 (unusable excluded)", len(best))
	}
	if best[0].PeerID != peer.ID("high") {
		t.Fatalf("first = %s, want high", best[0].PeerID)
	}
	if best[1].PeerID != peer.ID("mid-fast") {
		t.Fatalf("second = %s, want mid-fast (lower latency)", best[1].PeerID)
	}
	if best[2].PeerID != peer.ID("mid-slow") {
		t.Fatalf("third = %s, want mid-slow", best[2].PeerID)
	}
	if best[3].PeerID != peer.ID("low") {
		t.Fatalf("fourth = %s, want low", best[3].PeerID)
	}

	filtered := tr.GetBestPeers(10)
	if len(filtered) != 3 {
		t.Fatalf("minHeight filter: got %d peers, want 3", len(filtered))
	}
}

func TestPeerSyncTrackerRemovePeer(t *testing.T) {
	tr := NewPeerSyncTracker()
	pid := peer.ID("gone")
	tr.UpdatePeer(pid, 1, protocol.Status{})
	tr.RemovePeer(pid)
	if tr.GetPeer(pid) != nil {
		t.Fatal("expected peer removed")
	}
}

func TestVaultSyncNeeded(t *testing.T) {
	tests := []struct {
		name  string
		local [3]int // accounts, codes, slots
		peer  protocol.Status
		want  bool
	}{
		{"equal", [3]int{5, 2, 3}, protocol.Status{StorageData: 5, ContractCodes: 2, ContractSlots: 3}, false},
		{"peer behind", [3]int{5, 2, 3}, protocol.Status{StorageData: 4, ContractCodes: 1, ContractSlots: 2}, false},
		{"more accounts", [3]int{5, 2, 3}, protocol.Status{StorageData: 6, ContractCodes: 2, ContractSlots: 3}, false},
		{"more codes", [3]int{5, 2, 3}, protocol.Status{StorageData: 5, ContractCodes: 3, ContractSlots: 3}, true},
		{"more slots", [3]int{5, 2, 3}, protocol.Status{StorageData: 5, ContractCodes: 2, ContractSlots: 4}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local := storage.VaultSyncStats{
				Accounts:      tt.local[0],
				ContractCodes: tt.local[1],
				ContractSlots: tt.local[2],
			}
			if got := vaultSyncNeeded(local, tt.peer); got != tt.want {
				t.Fatalf("vaultSyncNeeded = %v, want %v", got, tt.want)
			}
		})
	}
}
