package peers

import (
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

func scorerWithPeers(t *testing.T, ids ...peer.ID) (*Scorer, *Manager) {
	t.Helper()
	m, _ := newTestManager(t, 50)
	m.mu.Lock()
	for _, id := range ids {
		m.peers[id] = &PeerInfo{ID: id, Score: InitialScore}
	}
	m.mu.Unlock()
	return NewScorer(m), m
}

func TestAdjustScoreUpAndDown(t *testing.T) {
	s, _ := scorerWithPeers(t, peer.ID("p"))
	pid := peer.ID("p")

	if got := s.AdjustScore(pid, ScoreValidBlock, ReasonValidBlock); got != InitialScore+ScoreValidBlock {
		t.Fatalf("score after valid block = %f", got)
	}
	if got := s.AdjustScore(pid, ScoreInvalidBlock, ReasonInvalidBlock); got != InitialScore+ScoreValidBlock+ScoreInvalidBlock {
		t.Fatalf("score after invalid block = %f", got)
	}
	if got := s.GetScore(pid); got != 85.0 {
		t.Fatalf("GetScore = %f, want 85", got)
	}
}

func TestAdjustScoreClamping(t *testing.T) {
	s, _ := scorerWithPeers(t, peer.ID("p"))
	pid := peer.ID("p")

	if got := s.AdjustScore(pid, 1000, ReasonSyncHelp); got != MaxScore {
		t.Fatalf("score must clamp to max %f, got %f", MaxScore, got)
	}
	if got := s.AdjustScore(pid, -1000, ReasonMisbehavior); got != MinScore {
		t.Fatalf("score must clamp to min %f, got %f", MinScore, got)
	}
}

func TestAdjustScoreUnknownPeer(t *testing.T) {
	s, _ := scorerWithPeers(t)
	if got := s.AdjustScore(peer.ID("ghost"), 10, ReasonValidTx); got != 0 {
		t.Fatalf("unknown peer score = %f, want 0", got)
	}
	if s.GetScore(peer.ID("ghost")) != 0 {
		t.Fatal("unknown peer GetScore must be 0")
	}
}

func TestScoreHistoryRecordedAndTrimmed(t *testing.T) {
	s, _ := scorerWithPeers(t, peer.ID("p"))
	pid := peer.ID("p")

	if got := s.GetScoreHistory(pid); got != nil {
		t.Fatalf("expected nil history initially, got %d entries", len(got))
	}

	total := s.maxHistory + 5
	for i := 0; i < total; i++ {
		s.AdjustScore(pid, 0.1, ReasonValidTx)
	}

	history := s.GetScoreHistory(pid)
	if len(history) != s.maxHistory {
		t.Fatalf("history length = %d, want trimmed to %d", len(history), s.maxHistory)
	}
	last := history[len(history)-1]
	if last.PeerID != pid || last.Reason != ReasonValidTx {
		t.Fatalf("unexpected last change: %+v", last)
	}
	if last.NewScore <= last.OldScore {
		t.Fatalf("expected increasing score, got %f -> %f", last.OldScore, last.NewScore)
	}
}

func TestRecordLatencyThresholds(t *testing.T) {
	s, _ := scorerWithPeers(t, peer.ID("p"))
	pid := peer.ID("p")

	if got := s.RecordLatency(pid, 50*time.Millisecond); got != InitialScore+ScoreGoodLatency {
		t.Fatalf("good latency score = %f", got)
	}
	if got := s.RecordLatency(pid, 300*time.Millisecond); got != InitialScore+ScoreGoodLatency {
		t.Fatalf("neutral latency must not change score, got %f", got)
	}
	if got := s.RecordLatency(pid, time.Second); got != InitialScore+ScoreGoodLatency+ScoreBadLatency {
		t.Fatalf("bad latency score = %f", got)
	}
}

func TestRecordHelpersApplyExpectedDeltas(t *testing.T) {
	tests := []struct {
		name   string
		record func(s *Scorer, pid peer.ID) float64
		delta  float64
	}{
		{"ValidTx", (*Scorer).RecordValidTx, ScoreValidTx},
		{"InvalidTx", (*Scorer).RecordInvalidTx, ScoreInvalidTx},
		{"SyncHelp", (*Scorer).RecordSyncHelp, ScoreSyncHelp},
		{"Timeout", (*Scorer).RecordTimeout, ScoreTimeout},
		{"Misbehavior", (*Scorer).RecordMisbehavior, ScoreMisbehavior},
		{"Disconnect", (*Scorer).RecordDisconnect, ScoreDisconnect},
		{"ConsensusHelp", (*Scorer).RecordConsensusHelp, ScoreConsensusHelp},
		{"ConsensusFailed", (*Scorer).RecordConsensusFailed, ScoreConsensusFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := scorerWithPeers(t, peer.ID("p"))
			got := tt.record(s, peer.ID("p"))
			want := InitialScore + tt.delta
			if want < MinScore {
				want = MinScore
			}
			if got != want {
				t.Fatalf("score = %f, want %f", got, want)
			}
		})
	}
}

func TestBanOnLowScore(t *testing.T) {
	s, m := scorerWithPeers(t, peer.ID("bad"))
	pid := peer.ID("bad")

	banned := make(chan ScoreReason, 1)
	changed := make(chan ScoreChange, 10)
	s.SetOnBan(func(_ peer.ID, reason ScoreReason) { banned <- reason })
	s.SetOnScoreChange(func(c ScoreChange) { changed <- c })

	// Drive the score below BanThreshold.
	s.AdjustScore(pid, -(InitialScore - BanThreshold), ReasonMisbehavior)

	select {
	case reason := <-banned:
		if reason != ReasonMisbehavior {
			t.Fatalf("ban reason = %s, want %s", reason, ReasonMisbehavior)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ban callback")
	}

	if !m.IsBanned(pid) {
		t.Fatal("manager must ban peer after low score")
	}

	select {
	case c := <-changed:
		if c.PeerID != pid {
			t.Fatalf("score change for %s, want %s", c.PeerID, pid)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for score change callback")
	}
}

func TestGetTopPeers(t *testing.T) {
	s, m := scorerWithPeers(t, peer.ID("a"), peer.ID("b"), peer.ID("c"))
	m.mu.Lock()
	m.peers[peer.ID("a")].Score = 150
	m.peers[peer.ID("b")].Score = 50
	m.peers[peer.ID("c")].Score = 100
	m.mu.Unlock()

	top := s.GetTopPeers(2)
	if len(top) != 2 {
		t.Fatalf("got %d peers, want 2", len(top))
	}
	if top[0].ID != peer.ID("a") || top[1].ID != peer.ID("c") {
		t.Fatalf("wrong order: %s, %s", top[0].ID, top[1].ID)
	}

	all := s.GetTopPeers(10)
	if len(all) != 3 {
		t.Fatalf("n clamp: got %d, want 3", len(all))
	}
}

func TestGetPeersAboveScore(t *testing.T) {
	s, m := scorerWithPeers(t, peer.ID("high"), peer.ID("low"))
	m.mu.Lock()
	m.peers[peer.ID("high")].Score = 150
	m.peers[peer.ID("low")].Score = 20
	m.mu.Unlock()

	above := s.GetPeersAboveScore(100)
	if len(above) != 1 || above[0].ID != peer.ID("high") {
		t.Fatalf("GetPeersAboveScore(100) = %+v", above)
	}
	if got := len(s.GetPeersAboveScore(0)); got != 2 {
		t.Fatalf("GetPeersAboveScore(0) = %d, want 2", got)
	}
}
