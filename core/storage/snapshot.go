package storage

import (
	"encoding/json"
	"sort"

	"github.com/cerera/core/account"
	"github.com/cerera/core/types"
)

const baselineMetaKey = "meta:baseline"

type baselineEntry struct {
	Address string `json:"address"`
	Data    []byte `json:"data"`
}

// AccountSnapshot is a point-in-time copy of in-memory accounts for dry-run rollback.
type AccountSnapshot map[types.Address]*account.StateAccount

func cloneAccount(acc *account.StateAccount) *account.StateAccount {
	if acc == nil {
		return nil
	}
	cp := *acc
	cp.SetBalanceBI(acc.GetBalanceBI())
	return &cp
}

// SnapshotAccounts clones all accounts currently held in memory.
func (v *D5Vault) SnapshotAccounts() AccountSnapshot {
	if v == nil || v.accounts == nil {
		return nil
	}
	v.accounts.mu.RLock()
	defer v.accounts.mu.RUnlock()
	snap := make(AccountSnapshot, len(v.accounts.accounts))
	for addr, acc := range v.accounts.accounts {
		snap[addr] = cloneAccount(acc)
	}
	return snap
}

// RestoreAccounts replaces in-memory accounts from a prior snapshot (deep-cloned).
func (v *D5Vault) RestoreAccounts(snap AccountSnapshot) {
	if snap == nil || v == nil || v.accounts == nil {
		return
	}
	cloned := make(AccountSnapshot, len(snap))
	for addr, acc := range snap {
		cloned[addr] = cloneAccount(acc)
	}
	v.accounts.ReplaceAll(cloned)
}

func (v *D5Vault) persistBaseline(snap AccountSnapshot) error {
	if v.inMem || v.db == nil {
		return nil
	}
	addrs := make([]string, 0, len(snap))
	for addr := range snap {
		addrs = append(addrs, addr.Hex())
	}
	sort.Strings(addrs)
	entries := make([]baselineEntry, 0, len(addrs))
	for _, hexAddr := range addrs {
		acc := snap[types.HexToAddress(hexAddr)]
		if acc == nil {
			continue
		}
		entries = append(entries, baselineEntry{Address: hexAddr, Data: acc.Bytes()})
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	v.dbMu.Lock()
	defer v.dbMu.Unlock()
	return putAccountPayload(v.db, []byte(baselineMetaKey), raw)
}

func (v *D5Vault) loadBaseline() (AccountSnapshot, error) {
	if v.inMem || v.db == nil {
		return nil, nil
	}
	v.dbMu.RLock()
	raw, err := v.db.Get([]byte(baselineMetaKey))
	v.dbMu.RUnlock()
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	plain, err := decodeAccountPayload(raw)
	if err != nil {
		return nil, err
	}
	var entries []baselineEntry
	if err := json.Unmarshal(plain, &entries); err != nil {
		return nil, err
	}
	snap := make(AccountSnapshot, len(entries))
	for _, entry := range entries {
		if acc := types.BytesToStateAccount(entry.Data); acc != nil {
			snap[acc.Address] = acc
		}
	}
	return snap, nil
}
