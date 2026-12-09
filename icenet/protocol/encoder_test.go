package protocol

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"math/big"
	"testing"

	"github.com/cerera/core/address"
	"github.com/cerera/core/block"
	"github.com/cerera/core/common"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/message"
	libp2pcrypto "github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func testProtocolTx() *types.GTransaction {
	return types.NewTransaction(
		1,
		address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100),
		21000,
		big.NewInt(1),
		[]byte{0xa, 0xb},
	)
}

func testPeerID(t *testing.T) peer.ID {
	t.Helper()
	priv, _, err := libp2pcrypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	pid, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatalf("IDFromPrivateKey: %v", err)
	}
	return pid
}

func TestMessageConstructors(t *testing.T) {
	hash := common.BytesToHash([]byte("seed"))

	tests := []struct {
		name string
		msg  Message
		want MessageType
	}{
		{"StatusRequest", NewStatusRequest(1, "v", hash, types.Address{}), MsgTypeStatusRequest},
		{"StatusResponse", NewStatusResponse(1, "v", 5, Status{}, types.Address{}, 3), MsgTypeStatusResponse},
		{"GetBlocksRequest", NewGetBlocksRequest(0, 10), MsgTypeGetBlocks},
		{"BlocksResponse", NewBlocksResponse(nil, 0, 0, false), MsgTypeBlocks},
		{"NewBlockMessage", NewNewBlockMessage(block.NewBlock(&block.Header{Height: 1})), MsgTypeNewBlock},
		{"NewBlockHashMessage", NewNewBlockHashMessage(hash, 7), MsgTypeNewBlockHash},
		{"NewTxMessage", NewNewTxMessage(testProtocolTx()), MsgTypeNewTx},
		{"GetTxsRequest", NewGetTxsRequest([]common.Hash{hash}), MsgTypeGetTxs},
		{"TxsResponse", NewTxsResponse(nil), MsgTypeTxs},
		{"SyncRequest", NewSyncRequest(0, 10, hash), MsgTypeSyncRequest},
		{"SyncResponse", NewSyncResponse(true, 5, hash, ""), MsgTypeSyncResponse},
		{"ConsensusMessage", NewConsensusMessage(message.MType(0), nil, "p", nil), MsgTypePrePrepare},
		{"VoteMessage", NewVoteMessage(hash, 3, true, types.Address{}, nil), MsgTypeVote},
		{"PingMessage", NewPingMessage(42), MsgTypePing},
		{"PongMessage", NewPongMessage(42), MsgTypePong},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.msg.Type(); got != tt.want {
				t.Fatalf("Type() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessageConstructorFields(t *testing.T) {
	hash := common.BytesToHash([]byte("genesis"))

	req := NewStatusRequest(25331, "1.2.3", hash, types.Address{})
	if req.ChainID != 25331 || req.GenesisHash != hash {
		t.Fatalf("unexpected status request: %+v", req)
	}
	if req.Timestamp == 0 {
		t.Fatal("expected non-zero timestamp")
	}

	gb := NewGetBlocksRequest(10, 50)
	if gb.StartHeight != 10 || gb.Count != 50 {
		t.Fatalf("unexpected get blocks request: %+v", gb)
	}

	sr := NewSyncRequest(1, 100, hash)
	if sr.FromHeight != 1 || sr.ToHeight != 100 || sr.BestHash != hash {
		t.Fatalf("unexpected sync request: %+v", sr)
	}

	resp := NewSyncResponse(false, 7, hash, "incompatible")
	if resp.Accepted || resp.Height != 7 || resp.ErrorReason != "incompatible" {
		t.Fatalf("unexpected sync response: %+v", resp)
	}

	ping := NewPingMessage(99)
	if ping.Nonce != 99 {
		t.Fatalf("unexpected ping nonce: %d", ping.Nonce)
	}
	pong := NewPongMessage(ping.Nonce)
	if pong.Nonce != ping.Nonce {
		t.Fatalf("pong nonce %d != ping nonce %d", pong.Nonce, ping.Nonce)
	}

	vote := NewVoteMessage(hash, 12, true, types.Address{}, []byte("sig"))
	if vote.BlockHash != hash || vote.BlockHeight != 12 || !vote.Vote {
		t.Fatalf("unexpected vote message: %+v", vote)
	}
}

func TestMessageTypeString(t *testing.T) {
	tests := []struct {
		mt   MessageType
		want string
	}{
		{MsgTypeStatusRequest, "StatusRequest"},
		{MsgTypeStatusResponse, "StatusResponse"},
		{MsgTypeGetBlocks, "GetBlocks"},
		{MsgTypeBlocks, "Blocks"},
		{MsgTypeGetBlockHeaders, "GetBlockHeaders"},
		{MsgTypeBlockHeaders, "BlockHeaders"},
		{MsgTypeNewBlock, "NewBlock"},
		{MsgTypeNewBlockHash, "NewBlockHash"},
		{MsgTypeNewTx, "NewTx"},
		{MsgTypeGetTxs, "GetTxs"},
		{MsgTypeTxs, "Txs"},
		{MsgTypeSyncRequest, "SyncRequest"},
		{MsgTypeSyncResponse, "SyncResponse"},
		{MsgTypeSyncComplete, "SyncComplete"},
		{MsgTypePrePrepare, "PrePrepare"},
		{MsgTypePrepare, "Prepare"},
		{MsgTypeCommit, "Commit"},
		{MsgTypeViewChange, "ViewChange"},
		{MsgTypeNewView, "NewView"},
		{MsgTypeVote, "Vote"},
		{MsgTypeVoteResponse, "VoteResponse"},
		{MsgTypePing, "Ping"},
		{MsgTypePong, "Pong"},
		{MsgTypeCreateAccount, "CreateAccount"},
		{MsgTypeGetAccountBalance, "GetAccountBalance"},
		{MsgTypeGetAccountInputs, "GetAccountInputs"},
		{MsgTypeRestoreAccount, "RestoreAccount"},
		{MsgTypeVerifyAccount, "VerifyAccount"},
		{MessageType(255), "Unknown"},
	}

	for _, tt := range tests {
		if got := tt.mt.String(); got != tt.want {
			t.Errorf("MessageType(%d).String() = %q, want %q", uint8(tt.mt), got, tt.want)
		}
	}
}

func TestEncoderDecoderRoundtrip(t *testing.T) {
	hash := common.BytesToHash([]byte("roundtrip"))
	b := block.NewBlock(&block.Header{Height: 4})

	msgs := []Message{
		NewStatusRequest(1, "v1", hash, types.Address{}),
		NewStatusResponse(1, "v1", 9, Status{ChainID: 1, GenesisHash: hash}, types.Address{}, 2),
		NewGetBlocksRequest(3, 7),
		NewBlocksResponse([]*block.Block{b}, 3, 1, true),
		NewNewBlockMessage(b),
		NewNewBlockHashMessage(hash, 4),
		NewNewTxMessage(testProtocolTx()),
		NewGetTxsRequest([]common.Hash{hash}),
		NewTxsResponse([]*types.GTransaction{testProtocolTx()}),
		NewSyncRequest(1, 9, hash),
		NewSyncResponse(true, 9, hash, ""),
		NewConsensusMessage(message.MType(1), []byte("payload"), testPeerID(t), []byte("sig")),
		NewVoteMessage(hash, 4, false, types.Address{}, []byte("sig")),
		NewPingMessage(12345),
		NewPongMessage(12345),
	}

	for _, msg := range msgs {
		t.Run(msg.Type().String(), func(t *testing.T) {
			var buf bytes.Buffer
			if err := NewEncoder(&buf).Encode(msg); err != nil {
				t.Fatalf("Encode: %v", err)
			}
			decoded, err := NewDecoder(&buf).Decode()
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if decoded.Type() != msg.Type() {
				t.Fatalf("decoded type %v, want %v", decoded.Type(), msg.Type())
			}
		})
	}
}

func TestEncoderDecoderMultipleMessagesOnStream(t *testing.T) {
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	for i := uint64(0); i < 3; i++ {
		if err := enc.Encode(NewPingMessage(i)); err != nil {
			t.Fatalf("Encode %d: %v", i, err)
		}
	}

	dec := NewDecoder(&buf)
	for i := uint64(0); i < 3; i++ {
		msg, err := dec.Decode()
		if err != nil {
			t.Fatalf("Decode %d: %v", i, err)
		}
		ping, ok := msg.(*PingMessage)
		if !ok {
			t.Fatalf("expected *PingMessage, got %T", msg)
		}
		if ping.Nonce != i {
			t.Fatalf("nonce %d, want %d", ping.Nonce, i)
		}
	}
}

func TestDecodeEmptyStreamReturnsError(t *testing.T) {
	if _, err := NewDecoder(bytes.NewReader(nil)).Decode(); err == nil {
		t.Fatal("expected error decoding empty stream")
	}
}

func TestDecodeMessageTooLarge(t *testing.T) {
	var buf bytes.Buffer
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, MaxMessageSize+1)
	buf.Write(lenBuf)

	if _, err := NewDecoder(&buf).Decode(); err == nil {
		t.Fatal("expected error for oversized message")
	}
}

func TestDecodeMessageTooSmall(t *testing.T) {
	var buf bytes.Buffer
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, 0)
	buf.Write(lenBuf)

	if _, err := NewDecoder(&buf).Decode(); err == nil {
		t.Fatal("expected error for zero-length message")
	}
}

func TestDecodeTruncatedData(t *testing.T) {
	var buf bytes.Buffer
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, 100)
	buf.Write(lenBuf)
	buf.WriteByte(byte(MsgTypePing))
	buf.Write([]byte("short"))

	if _, err := NewDecoder(&buf).Decode(); err == nil {
		t.Fatal("expected error for truncated message data")
	}
}

func TestDecodeUnknownMessageType(t *testing.T) {
	if _, err := decodeMessage(MessageType(200), []byte("{}")); err == nil {
		t.Fatal("expected error for unknown message type")
	}
}

func TestDecodeInvalidJSON(t *testing.T) {
	if _, err := decodeMessage(MsgTypePing, []byte("{not json")); err == nil {
		t.Fatal("expected error for invalid JSON payload")
	}
}

func TestEncodeToBytesDecodeFromBytesRoundtrip(t *testing.T) {
	hash := common.BytesToHash([]byte("bytes"))
	msgs := []Message{
		NewPingMessage(7),
		NewStatusRequest(2, "v", hash, types.Address{}),
		NewNewBlockHashMessage(hash, 11),
	}

	for _, msg := range msgs {
		data, err := EncodeToBytes(msg)
		if err != nil {
			t.Fatalf("EncodeToBytes(%v): %v", msg.Type(), err)
		}
		decoded, err := DecodeFromBytes(data)
		if err != nil {
			t.Fatalf("DecodeFromBytes(%v): %v", msg.Type(), err)
		}
		if decoded.Type() != msg.Type() {
			t.Fatalf("decoded type %v, want %v", decoded.Type(), msg.Type())
		}
	}
}

func TestDecodeFromBytesTooShort(t *testing.T) {
	if _, err := DecodeFromBytes([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected error for short data")
	}
}

func TestDecodeFromBytesInvalidLength(t *testing.T) {
	data := make([]byte, MessageHeaderSize+2)
	binary.BigEndian.PutUint32(data[:4], 1000)
	if _, err := DecodeFromBytes(data); err == nil {
		t.Fatal("expected error for invalid embedded length")
	}
}

func TestDecodeFromBytesUnknownType(t *testing.T) {
	payload := []byte("{}")
	data := make([]byte, MessageHeaderSize+len(payload))
	binary.BigEndian.PutUint32(data[:4], uint32(len(payload)+1))
	data[4] = 250
	copy(data[5:], payload)

	if _, err := DecodeFromBytes(data); err == nil {
		t.Fatal("expected error for unknown message type")
	}
}

func TestConsensusMessageTypeMapping(t *testing.T) {
	msg := NewConsensusMessage(message.MType(2), nil, "p", nil)
	if msg.Type() != MessageType(MsgTypePrePrepare+2) {
		t.Fatalf("consensus type mapping broken: %v", msg.Type())
	}
}

func TestAllProtocolsUnique(t *testing.T) {
	seen := make(map[string]bool)
	for _, p := range AllProtocols() {
		if seen[string(p)] {
			t.Fatalf("duplicate protocol ID: %s", p)
		}
		seen[string(p)] = true
	}
	if len(seen) != 9 {
		t.Fatalf("expected 9 protocols, got %d", len(seen))
	}
}
