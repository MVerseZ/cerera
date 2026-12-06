package types

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/cerera/core/address"
)

func TestSignedTxJSONRoundtripFixed(t *testing.T) {
	priv, err := GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	tx := NewTransaction(0, address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"), big.NewInt(100), 21000, big.NewInt(1), []byte{0x1})
	signed, err := SignTx(tx, NewSimpleSigner(big.NewInt(25331)), priv)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(signed)
	if err != nil {
		t.Fatal(err)
	}
	var back GTransaction
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !back.IsSigned() {
		t.Fatal("decoded tx must be signed")
	}
	if back.Type() != LegacyTxType {
		t.Fatalf("type = %d, want LegacyTxType", back.Type())
	}
	if back.Hash() != signed.Hash() {
		t.Fatalf("hash mismatch: %s != %s", back.Hash().Hex(), signed.Hash().Hex())
	}
	signer := NewSimpleSigner(big.NewInt(25331))
	from, err := Sender(signer, &back)
	if err != nil {
		t.Fatalf("Sender (signature verify): %v", err)
	}
	wantFrom, err := Sender(signer, signed)
	if err != nil {
		t.Fatal(err)
	}
	if from != wantFrom {
		t.Fatalf("sender mismatch: %s != %s", from.Hex(), wantFrom.Hex())
	}
}
