package peers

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

func newPeersTestHost(t *testing.T) host.Host {
	t.Helper()
	h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
	if err != nil {
		t.Fatalf("libp2p.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func newTestManager(t *testing.T, maxPeers int) (*Manager, host.Host) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := newPeersTestHost(t)
	m := NewManager(ctx, h, maxPeers)
	t.Cleanup(m.Stop)
	return m, h
}

func TestManagerConnectDisconnect(t *testing.T) {
	m, h1 := newTestManager(t, 10)
	h2 := newPeersTestHost(t)

	connected := make(chan peer.ID, 1)
	disconnected := make(chan peer.ID, 1)
	m.SetOnPeerConnected(func(id peer.ID) { connected <- id })
	m.SetOnPeerDisconnected(func(id peer.ID) { disconnected <- id })

	if err := h1.Connect(context.Background(), peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	select {
	case id := <-connected:
		if id != h2.ID() {
			t.Fatalf("connected callback for %s, want %s", id, h2.ID())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for connect callback")
	}

	info := m.GetPeer(h2.ID())
	if info == nil {
		t.Fatal("expected peer info after connect")
	}
	if info.Score != InitialScore {
		t.Fatalf("initial score = %f, want %f", info.Score, InitialScore)
	}
	if info.Direction != "outbound" && info.Direction != "inbound" {
		t.Fatalf("unexpected direction %q", info.Direction)
	}
	if m.GetPeerCount() != 1 {
		t.Fatalf("peer count = %d, want 1", m.GetPeerCount())
	}

	if err := h1.Network().ClosePeer(h2.ID()); err != nil {
		t.Fatalf("ClosePeer: %v", err)
	}

	select {
	case id := <-disconnected:
		if id != h2.ID() {
			t.Fatalf("disconnected callback for %s, want %s", id, h2.ID())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for disconnect callback")
	}

	waitFor(t, 5*time.Second, "peer removal", func() bool {
		return m.GetPeerCount() == 0
	})
	if m.GetPeer(h2.ID()) != nil {
		t.Fatal("expected nil peer info after disconnect")
	}
}

func TestManagerMaxPeersRejectsExtra(t *testing.T) {
	m, h1 := newTestManager(t, 1)
	h2 := newPeersTestHost(t)
	h3 := newPeersTestHost(t)

	if err := h1.Connect(context.Background(), peer.AddrInfo{ID: h2.ID(), Addrs: h2.Addrs()}); err != nil {
		t.Fatalf("Connect h2: %v", err)
	}
	waitFor(t, 5*time.Second, "first peer", func() bool { return m.GetPeerCount() == 1 })

	if err := h1.Connect(context.Background(), peer.AddrInfo{ID: h3.ID(), Addrs: h3.Addrs()}); err == nil {
		// Connection may succeed at the transport level; the manager must drop it.
		waitFor(t, 5*time.Second, "extra peer dropped", func() bool {
			return m.GetPeer(h3.ID()) == nil
		})
	}
	if m.GetPeerCount() != 1 {
		t.Fatalf("peer count = %d, want 1 (maxPeers)", m.GetPeerCount())
	}
}

func TestManagerUpdateMethods(t *testing.T) {
	m, _ := newTestManager(t, 10)
	pid := peer.ID("peer-update")
	m.mu.Lock()
	m.peers[pid] = &PeerInfo{ID: pid, Score: InitialScore}
	m.mu.Unlock()

	status := protocol.Status{ChainID: 7, StorageData: 3}
	addr := types.Address{0x01}
	m.UpdatePeerInfo(pid, 42, status, addr)
	m.UpdatePeerPing(pid, 25*time.Millisecond)
	m.MarkPeerSyncing(pid, true)
	m.MarkPeerReady(pid, true)

	info := m.GetPeer(pid)
	if info.Height != 42 {
		t.Fatalf("height = %d, want 42", info.Height)
	}
	if info.Status.ChainID != 7 || info.Address != addr {
		t.Fatalf("info not updated: %+v", info)
	}
	if info.LastPingTime != 25*time.Millisecond {
		t.Fatalf("ping = %v", info.LastPingTime)
	}
	if !info.IsSyncing || !info.IsReady {
		t.Fatalf("flags not set: syncing=%v ready=%v", info.IsSyncing, info.IsReady)
	}

	m.UpdatePeerHeight(pid, 50)
	if m.GetPeer(pid).Height != 50 {
		t.Fatal("UpdatePeerHeight did not apply")
	}

	// Mutating the returned copy must not affect the manager.
	info.Height = -1
	if m.GetPeer(pid).Height != 50 {
		t.Fatal("GetPeer must return a copy")
	}

	// Unknown peer: updates are no-ops, no panic.
	m.UpdatePeerInfo(peer.ID("ghost"), 1, status, addr)
	m.UpdatePeerHeight(peer.ID("ghost"), 1)
	m.UpdatePeerPing(peer.ID("ghost"), time.Second)
	m.MarkPeerSyncing(peer.ID("ghost"), true)
	m.MarkPeerReady(peer.ID("ghost"), true)
}

func TestManagerGetBestPeerAndHeightFilters(t *testing.T) {
	m, _ := newTestManager(t, 10)
	m.mu.Lock()
	m.peers[peer.ID("not-ready-high")] = &PeerInfo{ID: peer.ID("not-ready-high"), Height: 100, IsReady: false}
	m.peers[peer.ID("ready-low")] = &PeerInfo{ID: peer.ID("ready-low"), Height: 5, IsReady: true}
	m.peers[peer.ID("ready-high")] = &PeerInfo{ID: peer.ID("ready-high"), Height: 20, IsReady: true}
	m.mu.Unlock()

	best := m.GetBestPeer()
	if best == nil || best.ID != peer.ID("ready-high") {
		t.Fatalf("GetBestPeer = %+v, want ready-high", best)
	}

	above := m.GetPeersAboveHeight(5)
	if len(above) != 2 {
		t.Fatalf("GetPeersAboveHeight(5) = %d peers, want 2", len(above))
	}

	ids := m.GetPeerIDs()
	if len(ids) != 3 {
		t.Fatalf("GetPeerIDs = %d, want 3", len(ids))
	}
	if len(m.GetPeers()) != 3 {
		t.Fatalf("GetPeers = %d, want 3", len(m.GetPeers()))
	}
}

func TestManagerGetBestPeerNoneReady(t *testing.T) {
	m, _ := newTestManager(t, 10)
	m.mu.Lock()
	m.peers[peer.ID("p")] = &PeerInfo{ID: peer.ID("p"), Height: 10, IsReady: false}
	m.mu.Unlock()

	if best := m.GetBestPeer(); best != nil {
		t.Fatalf("expected nil best peer, got %+v", best)
	}
}

func TestManagerBanUnban(t *testing.T) {
	m, _ := newTestManager(t, 10)
	pid := peer.ID("bad-peer")
	m.mu.Lock()
	m.peers[pid] = &PeerInfo{ID: pid}
	m.mu.Unlock()

	m.BanPeer(pid, time.Hour, "test ban")
	if !m.IsBanned(pid) {
		t.Fatal("expected peer banned")
	}
	if m.GetPeer(pid) != nil {
		t.Fatal("banned peer must be removed from peers")
	}

	m.UnbanPeer(pid)
	if m.IsBanned(pid) {
		t.Fatal("expected peer unbanned")
	}

	// Expired ban is not active.
	m.mu.Lock()
	m.banned[pid] = time.Now().Add(-time.Minute)
	m.mu.Unlock()
	if m.IsBanned(pid) {
		t.Fatal("expired ban must not be active")
	}
}

func TestManagerCleanup(t *testing.T) {
	m, _ := newTestManager(t, 10)
	stale := peer.ID("stale")
	fresh := peer.ID("fresh")
	expiredBan := peer.ID("expired-ban")
	activeBan := peer.ID("active-ban")

	m.mu.Lock()
	m.peers[stale] = &PeerInfo{ID: stale, LastSeen: time.Now().Add(-PeerInactiveTimeout - time.Minute)}
	m.peers[fresh] = &PeerInfo{ID: fresh, LastSeen: time.Now()}
	m.banned[expiredBan] = time.Now().Add(-time.Minute)
	m.banned[activeBan] = time.Now().Add(time.Hour)
	m.mu.Unlock()

	m.cleanup()

	if m.GetPeer(stale) != nil {
		t.Fatal("stale disconnected peer must be removed")
	}
	if m.GetPeer(fresh) == nil {
		t.Fatal("fresh peer must be kept")
	}
	m.mu.RLock()
	_, expiredExists := m.banned[expiredBan]
	_, activeExists := m.banned[activeBan]
	m.mu.RUnlock()
	if expiredExists {
		t.Fatal("expired ban must be removed")
	}
	if !activeExists {
		t.Fatal("active ban must be kept")
	}
}

func TestManagerPeerCountHelpers(t *testing.T) {
	m, _ := newTestManager(t, 2)

	if !m.NeedMorePeers() {
		t.Fatal("empty manager must need more peers")
	}
	if !m.CanAcceptPeer() {
		t.Fatal("empty manager must accept peers")
	}

	m.mu.Lock()
	for _, id := range []peer.ID{"a", "b", "c", "d", "e"} {
		m.peers[id] = &PeerInfo{ID: id}
	}
	m.mu.Unlock()

	if m.CanAcceptPeer() {
		t.Fatal("full manager must not accept peers")
	}
	if m.NeedMorePeers() {
		t.Fatal("manager at min must not report needing peers")
	}
}

func TestManagerNewWithDefaultMaxPeers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newPeersTestHost(t)
	m := NewManager(ctx, h, 0)
	defer m.Stop()
	if m.maxPeers != DefaultMaxPeers {
		t.Fatalf("maxPeers = %d, want default %d", m.maxPeers, DefaultMaxPeers)
	}
}
