package types

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"sync/atomic"
	"time"

	"github.com/cerera/core/common"
	"golang.org/x/crypto/blake2b"
)

var (
	ErrInvalidCurveSig      = errors.New("invalid transaction v, r, s values")
	ErrUnexpectedProtection = errors.New("transaction type does not supported EIP-155 protected signatures")
	ErrInvalidTxType        = errors.New("transaction type not valid in this context")
	ErrTxTypeNotSupported   = errors.New("transaction type not supported")
	ErrGasFeeCapTooLow      = errors.New("fee cap less than base fee")
)

// Transaction types.
const (
	UnknownTxType = iota
	FeeTxType
	AppTxType
	ApiTxtype
	LegacyTxType
	CoinbaseTxType
	FaucetTxType
)

type TxStatus byte

type GTransactionType struct {
	Typ   uint8
	Wrapp byte
}

type TxData interface {
	txType() byte
	copy() TxData

	// chainID() *big.Int
	data() []byte
	gas() uint64
	gasPrice() *big.Int
	value() *big.Int
	nonce() uint64
	setNonce(nonce uint64)
	to() *Address

	dna() []byte
	time() time.Time

	rawSignatureValues() (r, s, v *big.Int)
	setSignatureValues(chainID, r, s, v *big.Int)

	getPayload() []byte
}

type txJSON struct {
	Data    *Bytes    `json:"input,omitempty"`
	Message *Bytes    `json:"message,omitempty"`
	Payload *Bytes    `json:"payload,omitempty"`
	Type    Uint64    `json:"type,omitempty"`
	To      *Address  `json:"to,omitempty"`
	Time    time.Time `json:"time,omitempty"`
	// Common transaction fields:
	Dna      *Bytes  `json:"dna,omitempty"`
	GasPrice *Big    `json:"gasPrice,omitempty"`
	Gas      *Uint64 `json:"gas,omitempty"`
	Nonce    *Uint64 `json:"nonce,omitempty"`
	Value    *Big    `json:"value,omitempty"`
	V        *Big    `json:"v"`
	R        *Big    `json:"r"`
	S        *Big    `json:"s"`
	// Only used for encoding:
	Hash common.Hash `json:"hash"`
}

type GTransaction struct {
	inner TxData
	dna   DNA
	time  time.Time

	// caches
	hash atomic.Value
	size atomic.Value
	from atomic.Value
}

// Content represents the data that is stored and verified by the tree. A type that
// implements this interface can be used as an item in the tree.
type Content interface {
	CalculateHash() ([]byte, error)
	Equals(other Content) (bool, error)
}

type DNA interface {
}

type TxByNonce GTransactions

func (s TxByNonce) Len() int           { return len(s) }
func (s TxByNonce) Less(i, j int) bool { return s[i].Nonce() < s[j].Nonce() }
func (s TxByNonce) Swap(i, j int)      { s[i], s[j] = s[j], s[i] }

func (tx *GTransaction) Cost() *big.Int {
	gasAsInt := new(big.Int).SetUint64(tx.Gas())
	total := new(big.Int).Mul(tx.GasPrice(), gasAsInt)
	return total
}

func NewTx(inner TxData) *GTransaction {
	tx := new(GTransaction)
	tx.setDecoded(inner.copy(), 0)
	return tx
}

func CreateTransaction(nonce uint64, addressTo Address, count float64, gas uint64, message string) (*GTransaction, error) {
	var tx = NewTransaction(
		nonce,
		addressTo,
		common.FloatToBigInt(count),
		gas,
		big.NewInt(0),
		[]byte(message),
	)
	return tx, nil
}

func CreateUnbroadcastTransaction(nonce uint64, addressTo Address, count float64, gas uint64, gasPrice *big.Int, message string) (*GTransaction, error) {
	var tx = NewTransaction(
		nonce,
		addressTo,
		common.FloatToBigInt(count),
		gas,
		gasPrice,
		[]byte(message),
	)
	return tx, nil
}

// CreateUnbroadcastTransactionDust creates a transaction using exact dust amount (1 CER = 1,000,000 DUST).
func CreateUnbroadcastTransactionDust(nonce uint64, addressTo Address, amountDust *big.Int, gas uint64, gasPrice *big.Int, message string) (*GTransaction, error) {
	var tx = NewTransaction(
		nonce,
		addressTo,
		new(big.Int).Set(amountDust),
		gas,
		gasPrice,
		[]byte(message),
	)
	return tx, nil
}

// CreateUnbroadcastTransactionWei is an alias for CreateUnbroadcastTransactionDust kept for backward compatibility.
func CreateUnbroadcastTransactionWei(nonce uint64, addressTo Address, amountDust *big.Int, gas uint64, gasPrice *big.Int, message string) (*GTransaction, error) {
	return CreateUnbroadcastTransactionDust(nonce, addressTo, amountDust, gas, gasPrice, message)
}

// WithSignature returns a new transaction with the given signature.
func (tx *GTransaction) WithSignature(signer Signer, sig []byte) (*GTransaction, error) {
	// fmt.Printf("try tx with siugnature: %x\r\n", sig)
	// fmt.Printf("with signarute tx contains %v\r\n", tx.from.Load())
	r, s, v, err := signer.SignatureValues(tx, sig)
	if err != nil {
		return nil, ErrInvalidCurveSig
	}
	cpy := tx.inner.copy()
	cpy.setSignatureValues(signer.ChainID(), r, s, v)
	var sigTx = &GTransaction{inner: cpy, time: tx.time}
	if fr := tx.from.Load(); fr != nil {
		sigTx.from.Store(fr)
	}
	// fmt.Printf("after all tx from contains %v\r\n", sigTx.from.Load())
	return sigTx, nil
}

func (tx *GTransaction) RawSignatureValues() (R, S, V *big.Int) {
	cpy := tx.inner.copy()
	return cpy.rawSignatureValues()
}

func (tx *GTransaction) Hash() common.Hash {
	if hash := tx.hash.Load(); hash != nil {
		return hash.(common.Hash)
	}

	var h common.Hash
	if tx.Type() == LegacyTxType {
		h = crvTxHash(tx.inner)
	}
	if tx.Type() == CoinbaseTxType {
		h = crvTxHash(tx.inner)
	}
	if tx.Type() == FaucetTxType {
		h = crvTxHash(tx.inner)
	}
	tx.hash.Store(h)
	return h
}

func (tx GTransaction) CalculateHash() ([]byte, error) {
	if hash := tx.hash.Load(); hash != nil {
		return hash.(common.Hash).Bytes(), nil
	}

	var h common.Hash
	if tx.Type() == LegacyTxType {
		h = crvTxHash(tx.inner)
	}
	if tx.Type() == CoinbaseTxType {
		h = crvTxHash(tx.inner)
	}
	if tx.Type() == FaucetTxType {
		h = crvTxHash(tx.inner)
	}
	tx.hash.Store(h)
	return h.Bytes(), nil
}

func (tx GTransaction) CompareHash(other GTransaction) (bool, error) {
	return tx.Hash().Compare(other.Hash()) == 0, nil
}

func (tx GTransaction) Equals(other Content) (bool, error) {
	otherTxHash, err := other.(GTransaction).CalculateHash()
	if err != nil {
		return false, errors.New("value is not of type Transaction")
	}
	return tx.Hash() == common.BytesToHash(otherTxHash), nil
}

func (tx *GTransaction) Type() uint8 {
	return tx.inner.txType()
}

func (tx *GTransaction) Nonce() uint64 {
	return tx.inner.nonce()
}

func (tx *GTransaction) Gas() uint64 {
	return tx.inner.gas()
}

func (tx *GTransaction) GasPrice() *big.Int {
	return new(big.Int).Set(tx.inner.gasPrice())
}

func (tx *GTransaction) Value() *big.Int {
	return new(big.Int).Set(tx.inner.value())
}

func (tx *GTransaction) Data() []byte { return tx.inner.data() }

func (tx *GTransaction) Dna() []byte { return tx.inner.dna() }

func (tx *GTransaction) Size() uint64 {
	if size, ok := tx.size.Load().(uint64); ok {
		return size
	}

	// Calculate size of inner transaction data
	innerData := tx.inner.data()
	innerSize := uint64(len(innerData))

	// Calculate size of DNA data
	dnaData := tx.inner.dna()
	dnaSize := uint64(len(dnaData))

	// Calculate size of time field
	timeBytes, err := tx.time.MarshalBinary()
	if err != nil {
		return 0
	}
	timeSize := uint64(len(timeBytes))

	// Calculate size of signature fields
	r, s, v := tx.RawSignatureValues()
	sigSize := uint64(0)
	if r != nil {
		sigSize += uint64(len(r.Bytes()))
	}
	if s != nil {
		sigSize += uint64(len(s.Bytes()))
	}
	if v != nil {
		sigSize += uint64(len(v.Bytes()))
	}

	// Calculate size of other fields
	toSize := uint64(0)
	if tx.To() != nil {
		toSize = uint64(len(tx.To().Bytes()))
	}

	// Calculate size of value and gas price
	valueSize := uint64(0)
	if tx.Value() != nil {
		valueSize = uint64(len(tx.Value().Bytes()))
	}
	gasPriceSize := uint64(0)
	if tx.GasPrice() != nil {
		gasPriceSize = uint64(len(tx.GasPrice().Bytes()))
	}

	// Calculate size of nonce and gas
	nonceSize := uint64(8) // uint64 is always 8 bytes
	gasSize := uint64(8)   // uint64 is always 8 bytes

	// Calculate total size
	totalSize := innerSize + dnaSize + timeSize + sigSize + toSize + valueSize + gasPriceSize + nonceSize + gasSize

	// Cache the result
	tx.size.Store(totalSize)

	return totalSize
}

func (tx *GTransaction) To() *Address {
	return copyAddressPtr(tx.inner.to())
}

func (tx *GTransaction) setDecoded(inner TxData, size uint64) {
	tx.dna = inner.dna()
	tx.time = inner.time()
	tx.inner = inner
	tx.hash.Store(tx.Hash())

	// Always recalculate size to ensure consistency
	tx.size.Store(tx.Size())
}

func (tx *GTransaction) SetTime(t time.Time) {
	tx.time = t
}

func (tx *GTransaction) GetTime() time.Time {
	return tx.time
}

func (tx *GTransaction) From() Address {
	if sc := tx.from.Load(); sc != nil {
		sigCache := sc.(sigCache)
		return sigCache.from
	} else {
		return Address{0x0}
	}
}

func (tx *GTransaction) SetFrom(addr Address) {
	tx.from.Store(sigCache{from: addr})
}

func (tx *GTransaction) UpdateDna(dna []byte) {
	if len(dna) < 128 {
		tx.dna = dna
	}
}

func (tx *GTransaction) IsSigned() bool {
	if tx == nil || tx.inner == nil {
		return false
	}
	r, s, v := tx.inner.rawSignatureValues()
	return r != nil && s != nil && v != nil && r.Sign() > 0 && s.Sign() > 0 && v.Sign() > 0
}

type GTransactions []*GTransaction

func (gtxs *GTransactions) Size() int {
	return len(*gtxs)
}

func writeLengthPrefixed(hw hash.Hash, b []byte) {
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], uint32(len(b)))
	_, _ = hw.Write(lb[:])
	_, _ = hw.Write(b)
}

func writeBigInt(hw hash.Hash, v *big.Int) {
	if v == nil {
		_, _ = hw.Write([]byte{0, 0, 0, 0})
		return
	}
	sign := byte(0)
	if v.Sign() > 0 {
		sign = 1
	} else if v.Sign() < 0 {
		sign = 2
	}
	writeLengthPrefixed(hw, append([]byte{sign}, v.Bytes()...))
}

func crvTxHash(t TxData) (h common.Hash) {
	hw, _ := blake2b.New256(nil)
	var u64 [8]byte
	binary.BigEndian.PutUint64(u64[:], t.gas())
	_, _ = hw.Write(t.data())
	_, _ = hw.Write(t.dna())
	writeBigInt(hw, t.value())
	binary.BigEndian.PutUint64(u64[:], t.nonce())
	_, _ = hw.Write(u64[:])

	toAddr := t.to()
	if toAddr == nil {
		emptyAddr := Address{}
		_, _ = hw.Write(emptyAddr[:])
	} else {
		_, _ = hw.Write(toAddr[:])
	}

	writeBigInt(hw, t.gasPrice())
	binary.BigEndian.PutUint64(u64[:], t.gas())
	_, _ = hw.Write(u64[:])

	dateBytes, _ := t.time().UTC().MarshalBinary()
	_, _ = hw.Write(dateBytes)
	h.SetBytes(hw.Sum(nil))
	return h
}

// canonicalSignHash builds an unambiguous digest binding chain ID, type, nonce,
// fee, recipient, value, payload, and timestamp for transaction signatures.
func canonicalSignHash(chainID *big.Int, t TxData) (h common.Hash) {
	hw, _ := blake2b.New256(nil)
	_, _ = hw.Write([]byte("cerera-tx-sig-v1"))
	writeBigInt(hw, chainID)
	_, _ = hw.Write([]byte{t.txType()})
	var u64 [8]byte
	binary.BigEndian.PutUint64(u64[:], t.nonce())
	_, _ = hw.Write(u64[:])
	binary.BigEndian.PutUint64(u64[:], t.gas())
	_, _ = hw.Write(u64[:])
	writeBigInt(hw, t.gasPrice())
	var to [32]byte
	if addr := t.to(); addr != nil {
		copy(to[:], addr[:])
	}
	_, _ = hw.Write(to[:])
	writeBigInt(hw, t.value())
	writeLengthPrefixed(hw, t.data())
	writeLengthPrefixed(hw, t.dna())
	dateBytes, _ := t.time().UTC().MarshalBinary()
	writeLengthPrefixed(hw, dateBytes)
	h.SetBytes(hw.Sum(nil))
	return h
}

// ///////////////////////////
// ////Fee shit
// //////////////////////////

func (tx *GTransaction) ComparePrice(other *GTransaction) int {
	return tx.inner.gasPrice().Cmp(other.inner.gasPrice())
}

func (tx *GTransaction) Bytes() []byte {
	bytes, err := tx.MarshalJSON()
	if err != nil {
		fmt.Printf("err while tx marhsal: %s\r\n", err)
	}
	return bytes
}

// //////////////////////////////////////////////////////////
// Update nonce to block nonce
// //////////////////////////////////////////////////////////
func (tx *GTransaction) UpdateNonce(nonce uint64) {
	tx.inner.setNonce(nonce)
}
