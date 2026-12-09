package storage

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"

	"github.com/cerera/core/account"
	"github.com/cerera/core/crypto"
	"github.com/cerera/core/types"
	"golang.org/x/crypto/blake2b"
)

// passVerifierPrefix namespaces passphrase verifier records in the vault DB.
const passVerifierPrefix = "passv:"

// passVerifierSaltLen is the salt size for passphrase verifiers.
const passVerifierSaltLen = 16

func passVerifierKey(addr types.Address) []byte {
	return append([]byte(passVerifierPrefix), addr.Bytes()...)
}

func computePassVerifier(salt []byte, pass string) []byte {
	h, _ := blake2b.New256(salt)
	h.Write([]byte(pass))
	return h.Sum(nil)
}

// storePassVerifier records a salted passphrase verifier for the account so
// VerifyAccount can actually check credentials later.
func (v *D5Vault) storePassVerifier(addr types.Address, pass string) {
	salt := make([]byte, passVerifierSaltLen)
	if _, err := rand.Read(salt); err != nil {
		vltlogger().Errorw("Failed to generate verifier salt", "address", addr.Hex(), "err", err)
		return
	}
	verifier := append(salt, computePassVerifier(salt, pass)...)

	v.verifierMu.Lock()
	if v.passVerifiers == nil {
		v.passVerifiers = make(map[types.Address][]byte)
	}
	v.passVerifiers[addr] = verifier
	v.verifierMu.Unlock()

	if !v.inMem && v.db != nil {
		if err := v.db.Put(passVerifierKey(addr), verifier); err != nil {
			vltlogger().Errorw("Failed to persist passphrase verifier", "address", addr.Hex(), "err", err)
		}
	}
}

// loadPassVerifier returns the stored verifier for the account, or nil if none.
func (v *D5Vault) loadPassVerifier(addr types.Address) []byte {
	v.verifierMu.RLock()
	verifier := v.passVerifiers[addr]
	v.verifierMu.RUnlock()
	if verifier != nil {
		return verifier
	}
	if !v.inMem && v.db != nil {
		if b, err := v.db.Get(passVerifierKey(addr)); err == nil {
			return b
		}
	}
	return nil
}

// Create generates a new account and stores it in the vault.
func (v *D5Vault) Create(pass string) (string, string, string, *types.Address, error) {
	if pass == "" {
		return "", "", "", nil, ErrMnemonicEmpty
	}

	mnemonic, err := types.NewWalletMnemonic()
	if err != nil {
		return "", "", "", nil, fmt.Errorf("%w: %s", ErrGenerateMnemonicFailed, err.Error())
	}
	privateKey, err := types.PrivateKeyFromMnemonic(mnemonic, pass)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("%w: %s", ErrGenerateMnemonicFailed, err.Error())
	}
	pubkey := privateKey.PublicKey()
	address := types.PubkeyToAddress(pubkey)

	if existing := v.accounts.GetAccount(address); existing != nil {
		return "", "", "", nil, fmt.Errorf("%w: %s", ErrAddressAlreadyExists, address.Hex())
	}

	newAccount := &account.StateAccount{
		StateAccountData: account.StateAccountData{
			Address: address,
			Nonce:   1,
		},
		Status: 0,
	}
	newAccount.SetBalance(0.0)
	v.accounts.Append(address, newAccount)
	vaultAccountsTotal.Set(float64(v.accounts.GetCount()))

	v.markDirty(address)
	if err := v.persistAccount(address, newAccount); err != nil {
		vltlogger().Errorw("Failed to save account to vault", "address", address.Hex(), "err", err)
		return "", "", "", nil, fmt.Errorf("failed to save account to vault: %w", err)
	}
	v.storePassVerifier(address, pass)

	notifyAccountCreated(v, newAccount)
	return crypto.EncodePrivateKeyToToString(privateKey), crypto.EncodePublicKeyToString(pubkey), mnemonic, &address, nil
}

// Restore recovers an account from a mnemonic phrase.
func (v *D5Vault) Restore(mnemonic string, pass string) (types.Address, string, error) {
	if mnemonic == "" {
		return types.EmptyAddress(), "", ErrMnemonicEmpty
	}

	if !v.inMem && v.db != nil {
		if err := v.SyncFromDB(); err != nil {
			return types.EmptyAddress(), "", fmt.Errorf("failed to sync vault: %v", err)
		}
	}

	privateKey, err := types.PrivateKeyFromMnemonic(mnemonic, pass)
	if err != nil {
		if err == crypto.ErrInvalidMnemonic {
			return types.EmptyAddress(), "", fmt.Errorf("%w: %s", ErrErrorWhileRestore, err.Error())
		}
		return types.EmptyAddress(), "", fmt.Errorf("%w: %v", ErrErrorWhileRestore, err)
	}
	address := types.PubkeyToAddress(privateKey.PublicKey())
	v.storePassVerifier(address, pass)
	return address, crypto.EncodePrivateKeyToToString(privateKey), nil
}

func (v *D5Vault) VerifyAccount(addr types.Address, pass string) (types.Address, error) {
	acc := v.accounts.GetAccount(addr)
	if acc == nil {
		return types.EmptyAddress(), ErrAccountNotFound
	}
	if verifier := v.loadPassVerifier(addr); verifier != nil {
		if len(verifier) != passVerifierSaltLen+blake2b.Size256 {
			return types.EmptyAddress(), ErrWrongCredentials
		}
		salt := verifier[:passVerifierSaltLen]
		want := verifier[passVerifierSaltLen:]
		if subtle.ConstantTimeCompare(want, computePassVerifier(salt, pass)) != 1 {
			return types.EmptyAddress(), ErrWrongCredentials
		}
	}
	// Accounts without a stored verifier (synced from peers or created by
	// older versions) fall back to the existence check above.
	return acc.Address, nil
}
