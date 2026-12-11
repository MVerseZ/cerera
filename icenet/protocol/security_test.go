package protocol

import (
	"testing"
	"time"

	"github.com/cerera/core/block"
	"github.com/cerera/core/types"
	"github.com/libp2p/go-libp2p/core/peer"
)

func TestGetBlocksRejectsNegativeCountWithoutCrashing(t *testing.T) {
	_, client, serverHost, clientHost := setupHandlerPair(t, testServiceProvider(t, 3))

	ctx := testCtx(t)
	s, err := clientHost.NewStream(ctx, serverHost.ID(), SyncProtocolID)
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	if err := NewEncoder(s).Encode(NewGetBlocksRequest(0, -1)); err != nil {
		t.Fatalf("Encode negative count: %v", err)
	}
	_ = s.Close()
	_ = client

	// The server process must survive and keep serving valid requests.
	time.Sleep(50 * time.Millisecond)
	blocks, err := client.RequestBlocks(ctx, serverHost.ID(), 1, 2)
	if err != nil {
		t.Fatalf("server did not survive negative Count request: %v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2", len(blocks))
	}
}

func TestStreamCallbackPanicIsRecovered(t *testing.T) {
	server, client, serverHost, _ := setupHandlerPair(t, nil)
	server.SetOnNewBlock(func(*block.Block, peer.ID) {
		panic("malicious block callback panic")
	})
	server.SetOnNewTx(func(*types.GTransaction, peer.ID) {
		panic("malicious tx callback panic")
	})

	_ = client.BroadcastNewBlock(testCtx(t), serverHost.ID(), handlerTestBlock(1, [32]byte{}, "panic"))
	_ = client.BroadcastNewTx(testCtx(t), serverHost.ID(), testProtocolTx())

	time.Sleep(50 * time.Millisecond)
	if _, err := client.Ping(testCtx(t), serverHost.ID()); err != nil {
		t.Fatalf("server did not survive callback panic: %v", err)
	}
}
