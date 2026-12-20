package pool

import (
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/cerera/core/address"
	"github.com/cerera/core/common"
	"github.com/cerera/core/events"
	"github.com/cerera/core/types"
	"github.com/cerera/internal/observer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testTx1 = types.NewTransaction(
	11,
	address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
	big.NewInt(100000000),
	3333,
	big.NewInt(3333),
	[]byte{0xa, 0xb},
)
var testTx2 = types.NewTransaction(
	11,
	address.HexToAddress("0x43F119F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
	big.NewInt(30),
	1,
	big.NewInt(100),
	[]byte{0xa, 0xb},
)
var testTx3 = types.NewTransaction(
	11,
	address.HexToAddress("0x804339F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
	big.NewInt(100000000),
	1500,
	big.NewInt(10),
	[]byte{0xa, 0xb},
)
var minGas = 1000
var maxCap = 10

// func TestPoolSize(t *testing.T) {
// 	tPool, _ := InitPool(uint64(minGas), maxCap)
// 	tPool.QueueTransaction(testTx1)
// 	info := tPool.GetInfo()
// 	if len(info.Txs) != 1 {
// 		t.Errorf("Different pool size, have %d, want %d", len(info.Txs), 1)
// 	}
// }

// func TestGetTx(t *testing.T) {
// 	tPool, _ := InitPool(uint64(minGas), maxCap)
// 	tPool.AddRawTransaction(testTx2)
// 	tPool.AddRawTransaction(testTx3)
// 	info := tPool.GetInfo()
// 	if len(info.Txs) != 2 {
// 		t.Errorf("Different pool size, have %d, want %d", len(info.Txs), 3)
// 	}
// }

// func TestUtilityMethods(t *testing.T) {
// 	tPool, _ := InitPool(uint64(minGas), maxCap)
// 	if tPool.GetMinimalGasValue() != uint64(minGas) {
// 		t.Errorf("Diffenrent minimum gas value! Have %d, want %d", tPool.GetMinimalGasValue(), minGas)
// 	}
// }

// func TestPoolCapacity(t *testing.T) {
// 	tPool, _ := InitPool(uint64(minGas), maxCap)

// 	// Добавляем транзакции до достижения лимита
// 	for i := 0; i < maxCap; i++ {
// 		tx := types.NewTransaction(
// 			uint64(i),
// 			types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
// 			big.NewInt(100000000),
// 			3333,
// 			big.NewInt(3333),
// 			[]byte{0xa, 0xb},
// 		)
// 		tPool.AddTransaction(tx.From(), tx)
// 	}

// 	// Проверяем, что пул заполнен
// 	info := tPool.GetInfo()
// 	if len(info.Txs) != maxCap {
// 		t.Errorf("Expected pool size to be %d, got %d", maxCap, len(info.Txs))
// 	}

// 	// Пытаемся добавить еще одну транзакцию (должно быть отклонено)
// 	tx := types.NewTransaction(
// 		uint64(maxCap),
// 		types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
// 		big.NewInt(100000000),
// 		3333,
// 		big.NewInt(3333),
// 		[]byte{0xa, 0xb},
// 	)
// 	tPool.AddTransaction(tx.From(), tx)
// 	info = tPool.GetInfo()
// 	if len(info.Txs) != maxCap {
// 		t.Errorf("Expected pool size to remain %d, got %d", maxCap, len(info.Txs))
// 	}
// }

// func TestGasLimit(t *testing.T) {
// 	tPool, _ := InitPool(uint64(minGas), maxCap)

// 	// Добавляем транзакцию с низким газом (должна быть отклонена)
// 	tx := types.NewTransaction(
// 		11,
// 		types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
// 		big.NewInt(100000000),
// 		500, // gasLimit ниже minGas
// 		big.NewInt(3333),
// 		[]byte{0xa, 0xb},
// 	)
// 	tPool.AddTransaction(tx.From(), tx)
// 	info := tPool.GetInfo()
// 	if len(info.Txs) != 0 {
// 		t.Errorf("Expected transaction with low gas to be rejected, got %d transactions in the pool", len(info.Txs))
// 	}
// }

// TestRaceConditionAddRawTransaction tests for race conditions when adding transactions concurrently
func TestRaceConditionAddRawTransaction(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	var wg sync.WaitGroup
	numGoroutines := 50
	numTxsPerGoroutine := 10

	// Create unique transactions
	txs := make([]*types.GTransaction, numGoroutines*numTxsPerGoroutine)
	for i := 0; i < len(txs); i++ {
		txs[i] = types.NewTransaction(
			uint64(i),
			address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
			big.NewInt(100000000),
			3333,
			big.NewInt(3333),
			[]byte{byte(i)},
		)
	}

	// Add transactions concurrently
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(startIdx int) {
			defer wg.Done()
			for j := 0; j < numTxsPerGoroutine; j++ {
				idx := startIdx*numTxsPerGoroutine + j
				tPool.QueueTransaction(txs[idx])
			}
		}(i)
	}

	wg.Wait()

	// Verify no duplicates and correct count
	info := tPool.GetInfo()
	assert.LessOrEqual(t, info.Size, len(txs), "Pool size should not exceed number of unique transactions")
	assert.Greater(t, info.Size, 0, "Some transactions should be added")
}

// TestRaceConditionGetTransaction tests for race conditions when getting transactions concurrently
func TestRaceConditionGetTransaction(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	// Add some transactions
	txs := make([]*types.GTransaction, 10)
	hashes := make([]common.Hash, 10)
	for i := 0; i < 10; i++ {
		txs[i] = types.NewTransaction(
			uint64(i),
			address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
			big.NewInt(100000000),
			3333,
			big.NewInt(3333),
			[]byte{byte(i)},
		)
		hashes[i] = txs[i].Hash()
		tPool.QueueTransaction(txs[i])
	}

	var wg sync.WaitGroup
	numGoroutines := 20

	// Get transactions concurrently
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pool := tPool.(*Pool)
			for _, hash := range hashes {
				tx := pool.GetTransaction(hash)
				if tx != nil {
					assert.Equal(t, hash, tx.Hash(), "Transaction hash should match")
				}
			}
		}()
	}

	wg.Wait()
}

// TestRaceConditionUpdateTx tests for race conditions when updating transactions concurrently
func TestRaceConditionUpdateTx(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	// Add initial transaction
	tx := types.NewTransaction(
		1,
		address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100000000),
		3333,
		big.NewInt(3333),
		[]byte{0xa, 0xb},
	)
	tPool.QueueTransaction(tx)

	var wg sync.WaitGroup
	numGoroutines := 10

	// Update transaction concurrently
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(nonce uint64) {
			defer wg.Done()
			updatedTx := types.NewTransaction(
				nonce,
				address.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
				big.NewInt(100000000),
				3333,
				big.NewInt(3333),
				[]byte{0xa, 0xb},
			)
			// Use same hash as original
			pool := tPool.(*Pool)
			pool.UpdateTx(*updatedTx)
		}(uint64(i))
	}

	wg.Wait()

	// Verify transaction still exists
	pool := tPool.(*Pool)
	retrievedTx := pool.GetTransaction(tx.Hash())
	assert.NotNil(t, retrievedTx, "Transaction should still exist after updates")
}

// TestNoDuplicateInPrepared tests that transactions are not duplicated in Prepared
func TestNoDuplicateInPrepared(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	tx := types.NewTransaction(
		1,
		types.HexToAddress("0x24F369F35D4323dF9980E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100000000),
		3333,
		big.NewInt(3333),
		[]byte{0xa, 0xb},
	)

	// Add same transaction multiple times
	for i := 0; i < 5; i++ {
		tPool.QueueTransaction(tx)
	}

	// Get pool info
	info := tPool.GetInfo()
	assert.Equal(t, 1, info.Size, "Pool should contain only one unique transaction")
}

// TestInfoMemoryLeak tests that Info is properly recalculated and doesn't leak memory
func TestInfoMemoryLeak(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	// Add transactions
	for i := 0; i < 10; i++ {
		tx := types.NewTransaction(
			uint64(i),
			types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
			big.NewInt(100000000),
			3333,
			big.NewInt(3333),
			[]byte{byte(i)},
		)
		tPool.QueueTransaction(tx)
	}

	info1 := tPool.GetInfo()
	initialSize := len(info1.Hashes)

	// Remove some transactions
	for i := 0; i < 5; i++ {
		tx := types.NewTransaction(
			uint64(i),
			types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
			big.NewInt(100000000),
			3333,
			big.NewInt(3333),
			[]byte{byte(i)},
		)
		tPool.RemoveFromPool(tx.Hash())
	}

	info2 := tPool.GetInfo()
	finalSize := len(info2.Hashes)
	finalTxsCount := len(info2.Txs)

	// Info should be recalculated, not accumulated
	assert.Equal(t, finalSize, info2.Size, "Info.Hashes length should match Info.Size")
	assert.Equal(t, finalTxsCount, info2.Size, "Info.Txs length should match Info.Size")
	assert.LessOrEqual(t, finalSize, initialSize, "Info should shrink after removing transactions") // ??
}

// TestGetTransactionWithLock tests that GetTransaction works correctly with locking
func TestGetTransactionWithLock(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	tx := types.NewTransaction(
		1,
		types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100000000),
		3333,
		big.NewInt(3333),
		[]byte{0xa, 0xb},
	)

	// Add transaction
	tPool.QueueTransaction(tx)

	// Get transaction
	pool := tPool.(*Pool)
	retrievedTx := pool.GetTransaction(tx.Hash())
	require.NotNil(t, retrievedTx, "Transaction should be found")
	assert.Equal(t, tx.Hash(), retrievedTx.Hash(), "Transaction hash should match")

	// Get non-existent transaction
	nonExistentHash := common.HexToHash("0x0000000000000000000000000000000000000000000000000000000000000000")
	retrievedTx2 := pool.GetTransaction(nonExistentHash)
	assert.Nil(t, retrievedTx2, "Non-existent transaction should return nil")
}

// TestSendTransactionUpdatesMetrics tests that SendTransaction updates metrics correctly
func TestSendTransactionUpdatesMetrics(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)
	require.NotNil(t, tPool)

	tx := types.NewTransaction(
		1,
		types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100000000),
		3333,
		big.NewInt(3333),
		[]byte{0xa, 0xb},
	)

	// Send transaction
	pool := tPool.(*Pool)
	hash, err := pool.SendTransaction(*tx)
	require.NoError(t, err, "SendTransaction should succeed")
	assert.Equal(t, tx.Hash(), hash, "Returned hash should match transaction hash")

	// Verify transaction was added
	info := tPool.GetInfo()
	assert.Equal(t, 1, info.Size, "Pool should contain one transaction")
	assert.Equal(t, tx.Hash(), info.Hashes[0], "Transaction hash should be in Info.Hashes")
}

// TestTxAcceptedEvent verifies the pool publishes TxAccepted to the event bus.
func TestTxAcceptedEvent(t *testing.T) {
	tPool, err := InitPool(maxCap * 10)
	require.NoError(t, err)

	bus := observer.NewBus()
	var gotTx bool
	bus.Subscribe(observer.SubscriberFunc(func(ev events.Event) error {
		if ev.Kind == events.TxAccepted && ev.Tx != nil {
			gotTx = true
		}
		return nil
	}))

	pool := tPool.(*Pool)
	pool.SetEventPublisher(bus)

	tx := types.NewTransaction(
		1,
		types.HexToAddress("0x24F369F35D4323dF9980eDF0E1bEdb882C4705e984Bb01aceE5B80F4b6Ad1A81a976278d1245dC6863CfF8ec7F99b5B6"),
		big.NewInt(100000000),
		3333,
		big.NewInt(3333),
		[]byte{0xa, 0xb},
	)
	hash, err := pool.SendTransaction(*tx)
	require.NoError(t, err)
	assert.Equal(t, tx.Hash(), hash)
	assert.True(t, gotTx, "expected TxAccepted event")
}

// TestPerAccountLimit verifies a single sender cannot hold more than
// MaxTxPerAccount transactions in the pool.
func TestPerAccountLimit(t *testing.T) {
	tPool, err := InitPool(1024)
	require.NoError(t, err)
	p := tPool.(*Pool)

	sender := types.HexToAddress("0x1000")
	newTx := func(nonce uint64, data byte) *types.GTransaction {
		tx := types.NewTransaction(nonce, sender, big.NewInt(1), 21000, big.NewInt(1), []byte{data})
		tx.SetFrom(sender)
		return tx
	}

	var firstHash common.Hash
	for i := 0; i < MaxTxPerAccount; i++ {
		tx := newTx(uint64(i+1), byte(i))
		if i == 0 {
			firstHash = tx.Hash()
		}
		require.NoError(t, p.AddRawTransaction(tx))
	}
	assert.Equal(t, MaxTxPerAccount, p.perAddr[sender])

	// The next transaction from the same sender is rejected.
	over := newTx(MaxTxPerAccount+1, 0xff)
	err = p.AddRawTransaction(over)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too many transactions from this sender")

	// A different sender is still admitted.
	other := types.HexToAddress("0x2000")
	otherTx := types.NewTransaction(1, other, big.NewInt(1), 21000, big.NewInt(1), []byte{0x1})
	otherTx.SetFrom(other)
	require.NoError(t, p.AddRawTransaction(otherTx))

	// Removing a transaction frees the slot for the sender.
	require.NoError(t, p.RemoveFromPool(firstHash))
	assert.Equal(t, MaxTxPerAccount-1, p.perAddr[sender])
	require.NoError(t, p.AddRawTransaction(over))
	assert.Equal(t, MaxTxPerAccount, p.perAddr[sender])
}

// TestEvictExpired verifies the TTL sweep drops stale transactions, cleans
// per-account accounting, and keeps fresh transactions.
func TestEvictExpired(t *testing.T) {
	tPool, err := InitPool(64)
	require.NoError(t, err)
	p := tPool.(*Pool)

	sender := types.HexToAddress("0x3000")
	stale := types.NewTransaction(1, sender, big.NewInt(1), 21000, big.NewInt(1), []byte{0x1})
	stale.SetFrom(sender)
	fresh := types.NewTransaction(2, sender, big.NewInt(1), 21000, big.NewInt(1), []byte{0x2})
	fresh.SetFrom(sender)
	require.NoError(t, p.AddRawTransaction(stale))
	require.NoError(t, p.AddRawTransaction(fresh))

	// Age the stale entry and make the sweep eligible.
	p.mu.Lock()
	p.heapItems[stale.Hash()].addedAt = time.Now().Add(-txTTL - time.Minute)
	p.lastSweep = time.Now().Add(-sweepInterval - time.Second)
	p.mu.Unlock()

	p.evictExpired()

	assert.Nil(t, p.GetTransaction(stale.Hash()), "stale transaction must be evicted")
	assert.NotNil(t, p.GetTransaction(fresh.Hash()), "fresh transaction must stay")
	assert.Equal(t, 1, p.perAddr[sender])

	// The sweep is not eligible again yet — nothing changes.
	p.evictExpired()
	assert.NotNil(t, p.GetTransaction(fresh.Hash()))
}
