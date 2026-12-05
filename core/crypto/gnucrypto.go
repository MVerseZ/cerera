package crypto

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"math/big"

	"github.com/cerera/core/address"
	"github.com/cerera/core/common"
	"github.com/tyler-smith/go-bip32"
	"github.com/tyler-smith/go-bip39"
	"golang.org/x/crypto/blake2b"
)

var (
	ErrInvalidMsgLen       = errors.New("invalid message length, need 32 bytes")
	ErrInvalidSignatureLen = errors.New("invalid signature length")
	ErrInvalidKey          = errors.New("invalid private key")
	ErrInvalidPubkey       = errors.New("invalid public key")
	ErrSignFailed          = errors.New("signing failed")
	ErrVerifyFailed        = errors.New("signature verification failed")
	ErrInvalidMnemonic     = errors.New("invalid mnemonic phrase")
)

// accountKDFDomain tags BIP39 seed material when deriving Cerera ML-DSA account keys.
const accountKDFDomain = "cerera-account-pq-v1"

// chainParameters is the ML-DSA parameter set (FIPS 204) used for account keys.
var chainParameters = mldsa.MLDSA44()

// SignatureLength is the byte length of an ML-DSA-44 signature.
var SignatureLength = chainParameters.SignatureSize()

// ChainParameters returns the ML-DSA parameter set used for account keys
// (exported for the types package).
func ChainParameters() mldsa.Parameters { return chainParameters }

// as keccak
type INRI interface {
	hash.Hash
}

func NewINRISeq() INRI {
	state, _ := blake2b.New512(nil)
	return state.(INRI)
}

func INRISeq(data ...[]byte) []byte {
	d := NewINRISeq()

	for _, b := range data {
		d.Write(b)
	}
	return d.Sum(nil)
}

func INRISeqHash(data ...[]byte) (h common.Hash) {
	d := NewINRISeq()

	for _, b := range data {
		d.Write(b)
	}

	return common.BytesToHash(d.Sum(h[:]))
}

// FromMLDSAPub returns the FIPS 204 encoding of the public key.
func FromMLDSAPub(pub *mldsa.PublicKey) []byte {
	if pub == nil {
		return nil
	}
	return pub.Bytes()
}

func PubkeyToAddress(pubKey *mldsa.PublicKey) address.Address {
	hash := blake2b.Sum256(pubKey.Bytes())
	return address.BytesToAddress(hash[12:32])
}

func PrivKeyToAddress(p *mldsa.PrivateKey) address.Address {
	return PubkeyToAddress(p.PublicKey())
}

// Sign signs msg with the ML-DSA private key and returns the signature.
// ML-DSA signs the message directly; callers that need a fixed-size digest
// should hash it beforehand.
func Sign(msg []byte, privKey *mldsa.PrivateKey) ([]byte, error) {
	sig, err := privKey.Sign(rand.Reader, msg, &mldsa.Options{})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSignFailed, err)
	}
	return sig, nil
}

// VerifySignature reports whether sig is a valid ML-DSA signature of msg
// under pubKey.
func VerifySignature(pubKey *mldsa.PublicKey, msg, sig []byte) bool {
	return mldsa.Verify(pubKey, msg, sig, &mldsa.Options{}) == nil
}

// Base58Encode encodes a byte slice to a base58 string
func Base58Encode(input []byte) string {
	alphabet := "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

	// Encoding as big-endian integers
	x := new(big.Int).SetBytes(input)

	// Encoding base58
	output := ""
	radix := big.NewInt(int64(len(alphabet)))
	zero := big.NewInt(0)
	for x.Cmp(zero) > 0 {
		mod := new(big.Int)
		x.DivMod(x, radix, mod)
		output = string(alphabet[mod.Int64()]) + output
	}

	// Encoding leading zeros
	for _, b := range input {
		if b != 0 {
			break
		}
		output = string(alphabet[0]) + output
	}

	return output
}

// GenerateKey generates a new ML-DSA account key.
func GenerateKey() (*mldsa.PrivateKey, error) {
	return mldsa.GenerateKey(chainParameters)
}

func checkSignature(sig []byte) error {
	if len(sig) != SignatureLength {
		return ErrInvalidSignatureLen
	}
	return nil
}

// PublicKeyFromString parses a hex-encoded ML-DSA public key.
func PublicKeyFromString(s string) (*mldsa.PublicKey, error) {
	decoded, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}

	publicKey, err := mldsa.NewPublicKey(chainParameters, decoded)
	if err != nil {
		return nil, fmt.Errorf("invalid encoding: %w", err)
	}
	return publicKey, nil
}

// EncodePublicKeyToString returns the hex-encoded ML-DSA public key.
func EncodePublicKeyToString(publicKey *mldsa.PublicKey) string {
	return hex.EncodeToString(publicKey.Bytes())
}

func PublicKeyToString(publicKey *mldsa.PublicKey) (string, error) {
	if publicKey == nil {
		return "", ErrInvalidPubkey
	}
	return hex.EncodeToString(publicKey.Bytes()), nil
}

// GenerateAccount generates a new ML-DSA account key.
func GenerateAccount() (*mldsa.PrivateKey, error) {
	return mldsa.GenerateKey(chainParameters)
}

func EncodeKeys(privateKey *mldsa.PrivateKey) (string, string) {
	pkcs8Encoded, _ := x509.MarshalPKCS8PrivateKey(privateKey)
	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Encoded})

	pkixEncodedPub, _ := x509.MarshalPKIXPublicKey(privateKey.PublicKey())
	pemEncodedPub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixEncodedPub})

	return string(pemEncoded), string(pemEncodedPub)
}

func EncodePrivateKeyToToString(pk *mldsa.PrivateKey) string {
	pkcs8Encoded, _ := x509.MarshalPKCS8PrivateKey(pk)
	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Encoded})

	return string(pemEncoded)
}

func EncodePrivateKeyToByte(pk *mldsa.PrivateKey) []byte {
	pkcs8Encoded, _ := x509.MarshalPKCS8PrivateKey(pk)
	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8Encoded})
	return pemEncoded
}

func DecodeBytesToPrivateKey(data []byte) (*mldsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("failed to decode PEM block containing private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	privateKey, ok := key.(*mldsa.PrivateKey)
	if !ok {
		return nil, ErrInvalidKey
	}
	return privateKey, nil
}

func EncodePublicKeyToByte(pub *mldsa.PublicKey) []byte {
	pkixEncoded, _ := x509.MarshalPKIXPublicKey(pub)
	pemEncoded := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixEncoded})
	return pemEncoded
}

func DecodeByteToPublicKey(data []byte) (*mldsa.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, fmt.Errorf("failed to decode PEM block containing public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	mldsaPub, ok := key.(*mldsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not an ML-DSA public key")
	}
	return mldsaPub, nil
}

func DecodePrivKey(pemEncoded string) (*mldsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemEncoded))
	if block == nil {
		return nil, errors.New("cannot decode pem")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	privateKey, ok := key.(*mldsa.PrivateKey)
	if !ok {
		return nil, ErrInvalidKey
	}

	return privateKey, nil
}

func DecodePrivateAndPublicKey(pemEncoded string, pemEncodedPub string) (*mldsa.PrivateKey, *mldsa.PublicKey, error) {
	privateKey, err := DecodePrivKey(pemEncoded)
	if err != nil {
		return nil, nil, err
	}

	publicKey, err := DecodeByteToPublicKey([]byte(pemEncodedPub))
	if err != nil {
		return nil, nil, err
	}

	return privateKey, publicKey, nil
}

func Xor(privateKey *mldsa.PrivateKey, masterKey *bip32.Key) []byte {
	privateKeyBytes := EncodePrivateKeyToByte(privateKey)
	masterKeyBytes, _ := masterKey.Serialize()
	xorLen := len(privateKeyBytes)
	if len(masterKeyBytes) > xorLen {
		xorLen = len(masterKeyBytes)
	}
	if len(privateKeyBytes) < xorLen {
		privateKeyBytes = append(privateKeyBytes, make([]byte, xorLen-len(privateKeyBytes))...)
	}
	if len(masterKeyBytes) < xorLen {
		masterKeyBytes = append(masterKeyBytes, make([]byte, xorLen-len(masterKeyBytes))...)
	}
	xorResult := make([]byte, xorLen)
	for i := range xorLen {
		xorResult[i] = privateKeyBytes[i] ^ masterKeyBytes[i]
	}
	return xorResult
}

func RXor(masterKey *bip32.Key, data []byte) []byte {
	masterKeyBytes, _ := masterKey.Serialize()
	xorLen := len(data)
	if len(masterKeyBytes) > xorLen {
		xorLen = len(masterKeyBytes)
	}
	if len(masterKeyBytes) < xorLen {
		masterKeyBytes = append(masterKeyBytes, make([]byte, xorLen-len(masterKeyBytes))...)
	}
	restoredPrivateKey := make([]byte, xorLen)
	for i := range xorLen {
		restoredPrivateKey[i] = data[i] ^ masterKeyBytes[i]
	}
	return restoredPrivateKey
}

func GenerateMasterKey(pass string) (*bip32.Key, string, error) {
	entropy, _ := bip39.NewEntropy(256)
	mnemonic, _ := bip39.NewMnemonic(entropy)
	seed := bip39.NewSeed(mnemonic, pass)
	masterKey, _ := bip32.NewMasterKey(seed)
	return masterKey, mnemonic, nil
}

// NewWalletMnemonic returns a new BIP39 mnemonic (24 words, 256-bit entropy).
func NewWalletMnemonic() (string, error) {
	entropy, err := bip39.NewEntropy(256)
	if err != nil {
		return "", fmt.Errorf("failed to generate entropy for mnemonic: %w", err)
	}
	mnemonic, err := bip39.NewMnemonic(entropy)
	if err != nil {
		return "", fmt.Errorf("failed to generate mnemonic: %w", err)
	}
	return mnemonic, nil
}

// PrivateKeyFromMnemonic derives the Cerera account signing key from a BIP39 phrase and passphrase.
// The BIP39 seed is stretched with BLAKE2b-512 over a domain tag and the first
// 32 bytes become the ML-DSA key seed, making derivation deterministic.
func PrivateKeyFromMnemonic(mnemonic, passphrase string) (*mldsa.PrivateKey, error) {
	if !bip39.IsMnemonicValid(mnemonic) {
		return nil, ErrInvalidMnemonic
	}
	seed := bip39.NewSeed(mnemonic, passphrase)

	h, err := blake2b.New512(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create kdf: %w", err)
	}
	if _, err = h.Write([]byte(accountKDFDomain)); err != nil {
		return nil, err
	}
	if _, err = h.Write(seed); err != nil {
		return nil, err
	}
	digest := h.Sum(nil)

	priv, err := mldsa.NewPrivateKey(chainParameters, digest[:32])
	if err != nil {
		return nil, fmt.Errorf("failed to derive account key from mnemonic seed: %w", err)
	}
	return priv, nil
}
