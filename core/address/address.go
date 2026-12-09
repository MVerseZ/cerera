package address

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"reflect"
	"strconv"

	"github.com/cerera/core/common"
	"golang.org/x/crypto/blake2b"
)

const (
	AddressLength = 32
	AddressSize   = 32
)

var (
	ErrInvalidMsgLen       = errors.New("invalid message length, need 32 bytes")
	ErrInvalidSignatureLen = errors.New("invalid signature length")
	ErrInvalidRecoveryID   = errors.New("invalid signature recovery id")
	ErrInvalidKey          = errors.New("invalid private key")
	ErrInvalidPubkey       = errors.New("invalid public key")
	ErrSignFailed          = errors.New("signing failed")
	ErrRecoverFailed       = errors.New("recovery failed")
)

type Address [AddressLength]byte

var (
	addressT   = reflect.TypeOf(Address{})
	MaxAddress = HexToAddress("0xffffffffffffffffffffffffffffffffffffffff")
)

func HexToAddress(s string) Address { return BytesToAddress(FromHex(s)) }

func BytesToAddress(b []byte) Address {
	var a Address
	a.SetBytes(b)
	return a
}

func (a *Address) SetBytes(b []byte) {
	if len(b) > len(a) {
		b = b[len(b)-AddressLength:]
	}
	copy(a[AddressLength-len(b):], b)
}

func (a Address) Bytes() []byte {
	dst := make([]byte, AddressLength)
	copy(dst, a[:])
	return dst
}

func (a *Address) checksumHex() []byte {
	buf := a.hex()

	checkHash, _ := blake2b.New512(nil)
	checkHash.Write(buf[:4])
	hash := checkHash.Sum(nil)

	for i := 4; i < len(buf); i++ {
		hashByte := hash[(i-2)/2]
		if i%2 == 0 {
			hashByte = hashByte >> 4
		} else {
			hashByte &= 0xf
		}
		if buf[i] > '9' && hashByte > 7 {
			buf[i] -= 32
		}
	}
	return trimLeadingZeroHex(buf[:])
}

// trimLeadingZeroHex shortens 0x-prefixed hex by removing leading zero nibbles.
// Zero address becomes 0x0.
func trimLeadingZeroHex(hex []byte) []byte {
	if len(hex) < 2 || hex[0] != '0' || (hex[1] != 'x' && hex[1] != 'X') {
		return hex
	}
	start := 2
	for start < len(hex) && hex[start] == '0' {
		start++
	}
	if start >= len(hex) {
		return []byte("0x0")
	}
	out := make([]byte, 2+len(hex)-start)
	out[0], out[1] = '0', 'x'
	copy(out[2:], hex[start:])
	return out
}

// type Address struct {
// 	address AddressB
// }

func EmptyAddress() Address {
	return BytesToAddress([]byte{0x0, 0x0, 0x0, 0x0, 0x0, 0x0, 0x0})
}

// FromString parses a hex address (0x-prefixed, short or padded form).
// It returns an error for any input that is not a valid address; the zero
// address is only returned together with a non-nil error.
func (a *Address) FromString(data string) (Address, error) {
	var addr Address
	if err := addr.UnmarshalText([]byte(data)); err != nil {
		return Address{}, err
	}
	return addr, nil
}

// Hex returns an compliant hex string representation of the address.
func (a Address) Hex() string {
	return string(a.checksumHex())
}

// String implements fmt.Stringer.
func (a Address) String() string {
	return a.Hex()
}

func (a Address) hex() []byte {
	start := 0
	for start < len(a)-1 && a[start] == 0 {
		start++
	}
	slice := a[start:]
	buf := make([]byte, 2+len(slice)*2)
	copy(buf[:2], "0x")
	hex.Encode(buf[2:], slice)
	return buf
}

func (a Address) IsEmpty() bool {
	bts := a.Bytes()
	var cnt = 0
	for i := 0; i < len(bts); i++ {
		if bts[i] == 0x0 {
			cnt++
		}
	}
	return cnt == len(bts)
}

// MarshalText returns the checksummed short hex form (no leading zero padding).
func (a Address) MarshalText() ([]byte, error) {
	return []byte(a.Hex()), nil
}

// UnmarshalText parses a hex address with optional leading-zero padding.
func (a *Address) UnmarshalText(input []byte) error {
	if len(input) == 0 {
		*a = Address{}
		return nil
	}
	s := string(input)
	if !common.Has0xPrefix(s) {
		return common.ErrMissingPrefix
	}
	body := s[2:]
	if len(body) == 0 {
		*a = Address{}
		return nil
	}
	if len(body) > AddressLength*2 {
		return fmt.Errorf("hex string has length %d, want at most %d for Address", len(body), AddressLength*2)
	}
	if len(body)%2 == 1 {
		body = "0" + body
	}
	if !isHex(body) {
		return common.ErrSyntax
	}
	a.SetBytes(Hex2Bytes(body))
	return nil
}

// UnmarshalJSON parses a hex address string (short or padded).
func (a *Address) UnmarshalJSON(input []byte) error {
	if len(input) < 2 || input[0] != '"' || input[len(input)-1] != '"' {
		return &json.UnmarshalTypeError{Value: "non-string", Type: addressT}
	}
	inner := input[1 : len(input)-1]
	if len(inner) == 0 {
		return &json.UnmarshalTypeError{Value: "empty hex string", Type: addressT}
	}
	return a.UnmarshalText(inner)
}

// Format implements fmt.Formatter.
// Address supports the %v, %s, %q, %x, %X and %d format verbs.
func (a Address) Format(s fmt.State, c rune) {
	switch c {
	case 'v', 's':
		s.Write(a.checksumHex())
	case 'q':
		q := []byte{'"'}
		s.Write(q)
		s.Write(a.checksumHex())
		s.Write(q)
	case 'x', 'X':
		// %x disables the checksum.
		hex := trimLeadingZeroHex(a.hex())
		if !s.Flag('#') {
			hex = hex[2:]
		}
		if c == 'X' {
			hex = bytes.ToUpper(hex)
		}
		s.Write(hex)
	case 'd':
		fmt.Fprint(s, ([len(a)]byte)(a))
	default:
		fmt.Fprintf(s, "%%!%c(address=%x)", c, a)
	}
}

func IsHexAddress(s string) bool {
	if common.Has0xPrefix(s) {
		s = s[2:]
	}
	if len(s) == 0 || len(s) > 2*AddressLength {
		return false
	}
	if len(s)%2 == 1 {
		s = "0" + s
	}
	return isHex(s)
}

func isHex(str string) bool {
	if len(str)%2 != 0 {
		return false
	}
	for _, c := range []byte(str) {
		if !isHexCharacter(c) {
			return false
		}
	}
	return true
}

func isHexCharacter(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

func FromHex(s string) []byte {
	if common.Has0xPrefix(s) {
		s = s[2:]
	}
	if len(s)%2 == 1 {
		s = "0" + s
	}
	return Hex2Bytes(s)
}

// Hex2Bytes returns the bytes represented by the hexadecimal string str.
func Hex2Bytes(str string) []byte {
	h, _ := hex.DecodeString(str)
	return h
}

func GetServiceName(srv byte) string {
	if srv == 1 {
		return "RPC_SERVICE"
	}
	if srv == 2 {
		return "TX_POOL_SERVICE"
	}
	return "UNKNOWN_SERVICE"
}

type GTransactionData interface {
	txType() byte
	copy() GTransactionData
	setSignatureValues(chainID, r, s, x, y *big.Int)
	rawSignatureValues() (r, s, x, y *big.Int)
	nonce() uint64
	gas() uint64
	gasPrice() *big.Int
	value() *big.Int
	data() []byte
	dna() []byte
	to() *Address
	from() Address
	payload() []byte
}

type BridleStatus int

func GetFloat(unk interface{}) (float64, error) {
	switch i := unk.(type) {
	case float64:
		return i, nil
	case float32:
		return float64(i), nil
	case int64:
		return float64(i), nil
	case int32:
		return float64(i), nil
	case int:
		return float64(i), nil
	case uint64:
		return float64(i), nil
	case uint32:
		return float64(i), nil
	case uint:
		return float64(i), nil
	case string:
		return strconv.ParseFloat(i, 64)
	case *big.Int:
		return common.BigIntToFloat(i), nil
	default:
		v := reflect.ValueOf(unk)
		v = reflect.Indirect(v)
		// if v.Type().ConvertibleTo(fl) {
		// 	fv := v.Convert(floatType)
		// 	return fv.Float(), nil
		// } else if v.Type().ConvertibleTo(stringType) {
		// 	sv := v.Convert(stringType)
		// 	s := sv.String()
		// 	return strconv.ParseFloat(s, 64)
		// } else {
		return math.NaN(), fmt.Errorf("can't convert %v to float64", v.Type())
		// }
	}
}

func FileExists(filename string) bool {
	_, err := os.Stat(filename)
	return !os.IsNotExist(err)
}

func IntToBytes(num int) []byte {
	bytes := make([]byte, 4) // Assuming you want a 4-byte representation for a 32-bit integer.
	binary.BigEndian.PutUint32(bytes, uint32(num))
	return bytes
}

func IsFileNotEmpty(filename string) (bool, error) {
	fileInfo, err := os.Stat(filename)
	if err != nil {
		return false, err
	}

	return fileInfo.Size() > 0, nil
}
