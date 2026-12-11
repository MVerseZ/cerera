package types

import (
	"crypto/mldsa"
	"errors"
	"fmt"
	"math/big"

	"github.com/cerera/core/common"
	"github.com/cerera/core/crypto"
)

var (
	ErrInvalidSig = errors.New("invalid signature")
	ErrBadKey     = errors.New("bad key")
)

type sigCache struct {
	signer Signer
	from   Address
}

// Sign подписывает сообщение ключом ML-DSA и возвращает подпись.
// Подпись не содержит recovery-данных: публичный ключ передаётся отдельно
// (в транзакции он хранится рядом с подписью, см. SignatureValues).
func Sign(msg []byte, privKey *mldsa.PrivateKey) ([]byte, error) {
	return crypto.Sign(msg, privKey)
}

// encodeSignaturePayload упаковывает подпись и публичный ключ в один блоб:
// signature (SignatureLength) || pubkey (PublicKeySize).
func encodeSignaturePayload(sig []byte, pub *mldsa.PublicKey) []byte {
	payload := make([]byte, 0, len(sig)+crypto.ChainParameters().PublicKeySize())
	payload = append(payload, sig...)
	payload = append(payload, pub.Bytes()...)
	return payload
}

// decodeSignaturePayload разбирает блоб, собранный encodeSignaturePayload.
func decodeSignaturePayload(payload []byte) (sig, pubKey []byte, err error) {
	sigLen := crypto.SignatureLength
	pubLen := crypto.ChainParameters().PublicKeySize()
	if len(payload) != sigLen+pubLen {
		return nil, nil, crypto.ErrInvalidSignatureLen
	}
	return payload[:sigLen], payload[sigLen:], nil
}

// leftPad дополняет байтовое представление big.Int слева нулями до size байт.
// Нужно из-за round-trip подписи через big.Int (ведущие нулевые байты теряются).
func leftPad(b []byte, size int) ([]byte, error) {
	if len(b) > size {
		return nil, ErrInvalidSig
	}
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out, nil
}

// signatureValuesFromFields извлекает подпись и публичный ключ из R,S,V полей транзакции.
// Раскладка: R = подпись, S = публичный ключ, V = маркер подписи (>0).
func signatureValuesFromFields(r, s, v *big.Int) (sig, pubKey []byte, err error) {
	if r == nil || s == nil || v == nil {
		return nil, nil, ErrInvalidSig
	}
	if r.Sign() <= 0 || s.Sign() <= 0 || v.Sign() <= 0 {
		return nil, nil, ErrInvalidSig
	}
	sig, err = leftPad(r.Bytes(), crypto.SignatureLength)
	if err != nil {
		return nil, nil, err
	}
	pubKey, err = leftPad(s.Bytes(), crypto.ChainParameters().PublicKeySize())
	if err != nil {
		return nil, nil, err
	}
	return sig, pubKey, nil
}

// verifyAndRecoverAddress проверяет ML-DSA подпись digest и возвращает адрес отправителя.
func verifyAndRecoverAddress(digest []byte, sig, pubKeyBytes []byte) (Address, error) {
	pubKey, err := mldsa.NewPublicKey(crypto.ChainParameters(), pubKeyBytes)
	if err != nil {
		return Address{}, fmt.Errorf("%w: %v", ErrInvalidSig, err)
	}
	if !crypto.VerifySignature(pubKey, digest, sig) {
		return Address{}, ErrInvalidSig
	}
	return crypto.PubkeyToAddress(pubKey), nil
}

// SignTx подписывает транзакцию
func SignTx(tx *GTransaction, s Signer, prv *mldsa.PrivateKey) (*GTransaction, error) {
	h := s.Hash(tx)
	sig, err := Sign(h.Bytes(), prv)
	if err != nil {
		return nil, ErrBadKey
	}

	from := crypto.PrivKeyToAddress(prv)
	tx.from.Store(sigCache{
		signer: s,
		from:   from,
	})

	signTx, errSign := tx.WithSignature(s, encodeSignaturePayload(sig, prv.PublicKey()))
	if errSign != nil {
		return nil, fmt.Errorf("failed to sign tx: %w", errSign)
	}

	return signTx, nil
}

// Sender возвращает отправителя транзакции
func Sender(signer Signer, tx *GTransaction) (Address, error) {
	if sc := tx.from.Load(); sc != nil {
		sigCache := sc.(sigCache)
		if sigCache.signer != nil && sigCache.signer.Equal(signer) {
			return sigCache.from, nil
		}
	}

	r, s, v := tx.RawSignatureValues()
	sig, pubKey, err := signatureValuesFromFields(r, s, v)
	if err != nil {
		return Address{}, err
	}

	addr, err := verifyAndRecoverAddress(signer.Hash(tx).Bytes(), sig, pubKey)
	if err != nil {
		return Address{}, err
	}

	tx.from.Store(sigCache{signer: signer, from: addr})
	return addr, nil
}

// SimpleSigner - простой подписыватель
type SimpleSigner struct {
	chainId, chainIdMul *big.Int
}

func NewSimpleSigner(chainId *big.Int) Signer {
	if chainId == nil {
		chainId = new(big.Int)
	}
	return SimpleSigner{
		chainId:    chainId,
		chainIdMul: new(big.Int).Mul(chainId, big.NewInt(2)),
	}
}

func (ss SimpleSigner) ChainID() *big.Int {
	return ss.chainId
}

func (s1 SimpleSigner) Equal(s2 Signer) bool {
	ss, ok := s2.(SimpleSigner)
	return ok && ss.chainId.Cmp(s1.chainId) == 0
}

func (fs SimpleSigner) Hash(tx *GTransaction) common.Hash {
	return canonicalSignHash(fs.chainId, tx.inner)
}

func (fs SimpleSigner) Sender(tx *GTransaction) (Address, error) {
	if tx.Type() != LegacyTxType {
		return Address{}, ErrTxTypeNotSupported
	}

	r, s, v := tx.RawSignatureValues()
	sig, pubKey, err := signatureValuesFromFields(r, s, v)
	if err != nil {
		return Address{}, err
	}

	return verifyAndRecoverAddress(fs.Hash(tx).Bytes(), sig, pubKey)
}

// SignatureValues раскладывает блоб подписи (signature || pubkey) по полям R,S,V:
// R = подпись, S = публичный ключ, V = 1 (маркер подписанной транзакции).
func (fs SimpleSigner) SignatureValues(tx *GTransaction, sig []byte) (R, S, V *big.Int, err error) {
	sigBytes, pubBytes, err := decodeSignaturePayload(sig)
	if err != nil {
		return nil, nil, nil, err
	}
	R = new(big.Int).SetBytes(sigBytes)
	S = new(big.Int).SetBytes(pubBytes)
	V = big.NewInt(1)
	return R, S, V, nil
}

func (fs SimpleSigner) SignTransaction(tx *GTransaction, k *mldsa.PrivateKey) (common.Hash, error) {
	sTx, err := SignTx(tx, fs, k)
	if err != nil {
		return common.EmptyHash(), err
	}
	return sTx.Hash(), nil
}

// VerifySignature проверяет ML-DSA подпись сообщения
func VerifySignature(pubKey *mldsa.PublicKey, msg []byte, sig []byte) bool {
	return crypto.VerifySignature(pubKey, msg, sig)
}
