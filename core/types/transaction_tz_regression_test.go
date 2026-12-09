package types

import (
	"encoding/json"
	"math/big"
	"testing"
	"time"

	"github.com/cerera/core/address"
)

// TestSignedTxJSONRoundtripUTCLocal reproduces the CI (UTC-timezone) failure:
// a local zone with zero UTC offset used to serialize differently before and
// after a JSON roundtrip (offset 0 vs the UTC marker), changing the tx hash.
// Transaction hashes must not depend on the node's timezone.
func TestSignedTxJSONRoundtripUTCLocal(t *testing.T) {
	origLocal := time.Local
	time.Local = time.FixedZone("UTC0", 0)
	defer func() { time.Local = origLocal }()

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
	if back.Hash() != signed.Hash() {
		t.Fatalf("hash mismatch across JSON roundtrip with UTC local zone: %s != %s", back.Hash().Hex(), signed.Hash().Hex())
	}
}
