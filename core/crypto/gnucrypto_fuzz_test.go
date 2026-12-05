package crypto

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

// FuzzINRISeq tests the INRISeq function with fuzzing
func FuzzINRISeq(f *testing.F) {
	f.Add([]byte("test1"), []byte("test2"))
	f.Add([]byte(""), []byte("hello"))
	f.Add([]byte("a"), []byte("b"))
	f.Add([]byte(strings.Repeat("x", 100)), []byte(strings.Repeat("y", 50)))

	f.Fuzz(func(t *testing.T, data1, data2 []byte) {
		result := INRISeq(data1, data2)
		if len(result) != 64 {
			t.Errorf("INRISeq should return 64 bytes, got %d", len(result))
		}

		// Test idempotency principle - same input should produce same output
		result2 := INRISeq(data1, data2)
		if !bytes.Equal(result, result2) {
			t.Errorf("INRISeq should be deterministic")
		}
	})
}

// FuzzINRISeqHash tests the INRISeqHash function with fuzzing
func FuzzINRISeqHash(f *testing.F) {
	f.Add([]byte("test1"), []byte("test2"))
	f.Add([]byte(""), []byte("hello"))
	f.Add([]byte(strings.Repeat("x", 100)), []byte(strings.Repeat("y", 50)))

	f.Fuzz(func(t *testing.T, data1, data2 []byte) {
		result := INRISeqHash(data1, data2)
		if result == [32]byte{} {
			t.Errorf("INRISeqHash should return non-empty hash")
		}

		// Test idempotency principle
		result2 := INRISeqHash(data1, data2)
		if result != result2 {
			t.Errorf("INRISeqHash should be deterministic")
		}
	})
}

// FuzzBase58Encode tests the Base58Encode function with fuzzing
func FuzzBase58Encode(f *testing.F) {
	f.Add([]byte("test"))
	f.Add([]byte(""))
	f.Add([]byte{0, 0, 0})
	f.Add([]byte(strings.Repeat("x", 100)))

	f.Fuzz(func(t *testing.T, data []byte) {
		result := Base58Encode(data)
		if result == "" && len(data) > 0 {
			t.Errorf("Base58Encode should return non-empty string for non-empty input")
		}

		// Base58 encoded string should only contain valid characters
		validChars := "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
		for _, c := range result {
			if !strings.ContainsRune(validChars, c) {
				t.Errorf("Base58Encode contains invalid character: %c", c)
			}
		}
	})
}

// FuzzPublicKeyFromString tests PublicKeyFromString with arbitrary hex input.
// Inputs that parse must round-trip back to the same bytes.
func FuzzPublicKeyFromString(f *testing.F) {
	key1, _ := GenerateKey()
	f.Add(hex.EncodeToString(key1.PublicKey().Bytes()))

	key2, _ := GenerateKey()
	f.Add(hex.EncodeToString(key2.PublicKey().Bytes()))

	f.Add("deadbeef")
	f.Add("")

	f.Fuzz(func(t *testing.T, s string) {
		pub, err := PublicKeyFromString(s)
		if err != nil {
			return // invalid encodings are expected to be rejected
		}
		if !bytes.Equal(pub.Bytes(), FromMLDSAPub(pub)) {
			t.Errorf("parsed public key should round-trip through FromMLDSAPub")
		}
	})
}

// FuzzSignVerify tests that Sign/VerifySignature agree on arbitrary messages
func FuzzSignVerify(f *testing.F) {
	key, err := GenerateKey()
	if err != nil {
		f.Fatalf("Failed to generate key: %v", err)
	}

	f.Add([]byte("test message"))
	f.Add([]byte(""))
	f.Add([]byte(strings.Repeat("x", 1024)))

	f.Fuzz(func(t *testing.T, msg []byte) {
		sig, err := Sign(msg, key)
		if err != nil {
			t.Fatalf("Sign failed: %v", err)
		}
		if len(sig) != SignatureLength {
			t.Fatalf("signature should be %d bytes, got %d", SignatureLength, len(sig))
		}
		if !VerifySignature(key.PublicKey(), msg, sig) {
			t.Errorf("VerifySignature should accept a valid signature")
		}

		// A signature must not verify under a different public key
		other, err := GenerateKey()
		if err != nil {
			t.Fatalf("Failed to generate key: %v", err)
		}
		if VerifySignature(other.PublicKey(), msg, sig) {
			t.Errorf("VerifySignature should reject a signature under a different key")
		}
	})
}
