package main

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	bolt "go.etcd.io/bbolt"
)

func amount(b *bolt.Bucket, k string) *big.Int {
	n := new(big.Int)
	if raw := b.Get([]byte(k)); raw != nil {
		if _, ok := n.SetString(string(raw), 10); !ok {
			panic("corrupt expenditure counter")
		}
	}
	return n
}
func changeAmount(b *bolt.Bucket, k string, delta *big.Int) error {
	v := amount(b, k)
	v.Add(v, delta)
	if v.Sign() < 0 {
		return errors.New("negative expenditure counter")
	}
	return b.Put([]byte(k), []byte(v.String()))
}
func (s *Store) loadJob(id uint64) (j Job, m MerkleBatch, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		if e := getJSON(bucket(t, "jobs"), u64(id), &j); e != nil {
			return e
		}
		return getJSON(bucket(t, "batches"), u64(id), &m)
	})
	return
}
func saveJob(t *bolt.Tx, j Job, m MerkleBatch, when time.Time) error {
	if e := bucket(t, "due").Delete(pair(uint64(j.Due), m.ID)); e != nil {
		return e
	}
	j.Due = when.UnixNano()
	if e := bucket(t, "due").Put(pair(uint64(j.Due), m.ID), []byte{}); e != nil {
		return e
	}
	if e := putJSON(bucket(t, "jobs"), u64(m.ID), j); e != nil {
		return e
	}
	return putJSON(bucket(t, "batches"), u64(m.ID), m)
}
func (s *Store) due(now time.Time) (id uint64, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		k, _ := bucket(t, "due").Cursor().First()
		if k != nil && num(k[:8]) <= uint64(now.UnixNano()) {
			id = num(k[8:])
		}
		return nil
	})
	return
}
func clearInclusion(m *MerkleBatch) {
	m.Timestamp = nil
	m.BlockNumber = 0
	m.BlockHash = ""
	m.LogIndex = nil
	m.Cost = ""
	m.Finalized = false
}
func (s *Store) updateBatch(fn func(*bolt.Tx) error) error {
	return s.db.Update(func(t *bolt.Tx) error {
		t.OnCommit(s.feed.notify)
		return fn(t)
	})
}
func (s *Store) record(j Job, m MerkleBatch, when time.Time) error {
	return s.updateBatch(func(t *bolt.Tx) error { return saveJob(t, j, m, when) })
}
func (s *Store) retry(id uint64, now time.Time) error {
	j, m, e := s.loadJob(id)
	if e != nil {
		return e
	}
	j.Attempts++
	if m.Status != "included" && m.Status != "safe" {
		m.Status = "retrying"
	}
	delay := time.Second << min(j.Attempts, 8)
	return s.record(j, m, now.Add(delay))
}
func (s *Store) reserve(t *bolt.Tx, j *Job, now time.Time) error {
	b := bucket(t, "costs")
	reserved := amount(b, "reserved")
	reserved.Add(reserved, big.NewInt(s.c.MaxFee))
	for _, p := range []struct {
		layout string
		limit  int64
	}{{"2006-01-02", s.c.DayFee}, {"2006-01", s.c.MonthFee}} {
		total := amount(b, now.UTC().Format(p.layout))
		if total.Add(total, reserved).Cmp(big.NewInt(p.limit)) > 0 {
			return errors.New("expenditure budget reached")
		}
	}
	j.Reserve = s.c.MaxFee
	return b.Put([]byte("reserved"), []byte(reserved.String()))
}
func (s *Store) settle(j Job, m MerkleBatch, ev Evidence, cost *big.Int, now time.Time) error {
	return s.updateBatch(func(t *bolt.Tx) error {
		stamp := time.Unix(int64(ev.Header.Time), 0).UTC()
		b := bucket(t, "costs")
		if e := setIncludedCost(t, &j, m.ID, nil); e != nil {
			return e
		}
		if e := updatePeriodCosts(b, "", stamp, cost); e != nil {
			return e
		}
		if e := changeAmount(b, "reserved", big.NewInt(-j.Reserve)); e != nil {
			return e
		}
		recent := bucket(t, "recent")
		seq, e := recent.NextSequence()
		if e != nil {
			return e
		}
		if e = putJSON(recent, u64(seq), receiptCost{Transaction: ev.Receipt.TxHash.Hex(), Timestamp: stamp, Wei: cost.String(), Finalized: true}); e != nil {
			return e
		}
		if seq > 32 {
			if e = recent.Delete(u64(seq - 32)); e != nil {
				return e
			}
		}
		if ev.Receipt.Status != 1 {
			clearInclusion(&m)
			m.Transaction = ""
			m.Status = "retrying"
			return saveJob(t, Job{Due: j.Due, Observed: j.Observed}, m, now.Add(time.Minute))
		}
		if !j.Observed {
			if e = add(t, "anchored", 1); e != nil {
				return e
			}
		}
		m.Finalized = true
		m.Status = "finalized"
		m.Cost = cost.String()
		exp := now.UTC().AddDate(0, 0, s.c.RetentionDays)
		m.Expires = &exp
		for _, op := range []error{putJSON(bucket(t, "batches"), u64(m.ID), m), bucket(t, "expiry").Put(pair(uint64(exp.UnixNano()), m.ID), []byte{}), bucket(t, "jobs").Delete(u64(m.ID)), bucket(t, "due").Delete(pair(uint64(j.Due), m.ID)), add(t, "finalized", 1)} {
			if op != nil {
				return op
			}
		}
		return nil
	})
}

// Locate the canonical consumer of a nonce only after finalized state proves it was consumed.
func consumerAt(ctx context.Context, c *ethclient.Client, addr common.Address, n, height uint64) (*types.Transaction, error) {
	// A rollup block may contain deposit transaction types unknown to upstream geth.
	var block struct {
		Transactions []struct {
			Nonce hexutil.Uint64
			From  common.Address
			Hash  common.Hash
		}
	}
	if e := c.Client().CallContext(ctx, &block, "eth_getBlockByNumber", hexutil.EncodeUint64(height), true); e != nil {
		return nil, e
	}
	for _, entry := range block.Transactions {
		if uint64(entry.Nonce) != n || entry.From != addr {
			continue
		}
		tx, pending, e := c.TransactionByHash(ctx, entry.Hash)
		if e != nil {
			return nil, e
		}
		if pending || tx.Nonce() != n || tx.Hash() != entry.Hash {
			continue
		}
		sender, e := types.Sender(types.LatestSignerForChainID(tx.ChainId()), tx)
		if e == nil && sender == addr {
			return tx, nil
		}
	}
	return nil, nil
}
func (ch *Chain) step(ctx context.Context, c *ethclient.Client, s *Store, id uint64, now time.Time) error {
	j, m, e := s.loadJob(id)
	if e != nil {
		return e
	}
	d, e := parseHash(m.MerkleRoot)
	if e != nil {
		return e
	}
	addr, e := contractAddr(ch.cfg)
	if e != nil {
		return e
	}
	if m.ChainID != ch.cfg.ChainID || m.Contract != "" && !strings.EqualFold(m.Contract, addr.Hex()) {
		return errors.New("outbox network identity mismatch")
	}
	m.Contract = addr.Hex()
	for i := len(j.Hashes) - 1; i >= 0; i-- {
		ev, e := inspect(ctx, c, addr, d, common.HexToHash(j.Hashes[i]), nil)
		if errors.Is(e, ethereum.NotFound) {
			continue
		}
		if e != nil {
			return e
		}
		if ev.Receipt.Status == 1 {
			ts := time.Unix(int64(ev.Header.Time), 0).UTC()
			m.Timestamp = &ts
			m.Transaction = ev.Receipt.TxHash.Hex()
			m.LogIndex = &ev.Log.Index
			m.BlockNumber = ev.Header.Number.Uint64()
			m.BlockHash = ev.Header.Hash().Hex()
			m.Status = ev.State
		} else {
			clearInclusion(&m)
			m.Status = "retrying"
			m.Transaction = ev.Receipt.TxHash.Hex()
		}
		fee := j.IncludedFee
		if fee == nil || fee.Transaction != ev.Receipt.TxHash.Hex() || fee.BlockHash != ev.Receipt.BlockHash.Hex() {
			value, err := observedCost(ctx, c, ev.Receipt)
			if err != nil {
				return err
			}
			fee = &includedCost{receiptCost: receiptCost{Transaction: ev.Receipt.TxHash.Hex(), Timestamp: time.Unix(int64(ev.Header.Time), 0).UTC(), Wei: value.String()}, BlockHash: ev.Receipt.BlockHash.Hex()}
		}
		m.Cost = fee.Wei
		if ev.State == "finalized" {
			value, ok := new(big.Int).SetString(fee.Wei, 10)
			if !ok || value.Sign() < 0 {
				return errors.New("invalid receipt cost")
			}
			return s.settle(j, m, ev, value, now)
		}
		j.Attempts = 0
		return s.updateBatch(func(t *bolt.Tx) error {
			if e := setIncludedCost(t, &j, m.ID, fee); e != nil {
				return e
			}
			if ev.Receipt.Status == 1 && !j.Observed {
				if e := add(t, "anchored", 1); e != nil {
					return e
				}
				j.Observed = true
			}
			return saveJob(t, j, m, now.Add(8*time.Second))
		})
	}
	if m.Timestamp != nil || j.IncludedFee != nil {
		clearInclusion(&m)
		m.Status = "broadcast"
		return s.updateBatch(func(t *bolt.Tx) error {
			if err := setIncludedCost(t, &j, m.ID, nil); err != nil {
				return err
			}
			return saveJob(t, j, m, now)
		})
	}
	var signed *types.Transaction
	if len(j.Signed) > 0 {
		signed = new(types.Transaction)
		if e = signed.UnmarshalBinary(j.Signed); e != nil {
			return e
		}
		final, e := c.HeaderByNumber(ctx, big.NewInt(int64(rpc.FinalizedBlockNumber)))
		if e == nil {
			n, e := c.NonceAt(ctx, ch.address, final.Number)
			if e != nil {
				return e
			}
			if n > j.Nonce {
				var other *types.Transaction
				for i := 0; i < 8 && j.ScanFrom <= final.Number.Uint64(); i++ {
					other, e = consumerAt(ctx, c, ch.address, j.Nonce, j.ScanFrom)
					if e != nil {
						return e
					}
					if other != nil {
						break
					}
					j.ScanFrom++
				}
				if other == nil {
					return s.record(j, m, now.Add(time.Second))
				}
				for _, old := range j.Hashes {
					if old == other.Hash().Hex() {
						return errors.New("canonical transaction receipt unavailable")
					}
				}
				if other.To() != nil && *other.To() == addr && string(other.Data()) == string(stampData(d)) {
					j.Hashes = append(j.Hashes, other.Hash().Hex())
					return s.record(j, m, now)
				}
				return s.updateBatch(func(t *bolt.Tx) error {
					if e := changeAmount(bucket(t, "costs"), "reserved", big.NewInt(-j.Reserve)); e != nil {
						return e
					}
					m.Status = "retrying"
					m.Transaction = ""
					return saveJob(t, Job{Due: j.Due, Observed: j.Observed}, m, now)
				})
			}
		}
	}
	if signed == nil || now.Sub(j.LastSigned) >= 2*time.Minute && len(j.Hashes) < 24 {
		if e = checkCode(ctx, c, addr, nil); e != nil {
			return e
		}
		n := j.Nonce
		fresh := signed == nil
		if fresh {
			base, err := c.HeaderByNumber(ctx, big.NewInt(int64(rpc.FinalizedBlockNumber)))
			if err == nil {
				j.ScanFrom = base.Number.Uint64()
			}
			n, e = c.PendingNonceAt(ctx, ch.address)
			if e != nil {
				return e
			}
			e = s.db.View(func(t *bolt.Tx) error { n = max(n, num(bucket(t, "settings").Get([]byte("next-nonce")))); return nil })
			if e != nil {
				return e
			}
		}
		signer := *ch
		if !fresh {
			signer.cfg.MaxFee = min(signer.cfg.MaxFee, j.Reserve)
		}
		candidate, signErr := signer.sign(ctx, c, n, &addr, stampData(d), signed)
		if signErr != nil && fresh {
			return signErr
		}
		if signErr == nil {
			signed = candidate
			raw, e := signed.MarshalBinary()
			if e != nil {
				return e
			}
			j.Signed = raw
			j.Nonce = n
			j.Hashes = append(j.Hashes, signed.Hash().Hex())
			j.LastSigned = now
			m.Transaction = signed.Hash().Hex()
			e = s.updateBatch(func(t *bolt.Tx) error {
				if fresh {
					if e := s.reserve(t, &j, now); e != nil {
						return e
					}
					if e := bucket(t, "settings").Put([]byte("next-nonce"), u64(n+1)); e != nil {
						return e
					}
				}
				return saveJob(t, j, m, now)
			})
			if e != nil {
				return e
			}
			j.Due = now.UnixNano()
		}
	}
	if e = c.SendTransaction(ctx, signed); e != nil && !strings.Contains(strings.ToLower(e.Error()), "already known") {
		return e
	}
	m.Status = "broadcast"
	j.Attempts = 0
	return s.record(j, m, now.Add(8*time.Second))
}
func (ch *Chain) work(ctx context.Context, s *Store, now time.Time) error {
	id, e := s.due(now)
	if e != nil || id == 0 {
		return e
	}
	e = ch.with(ctx, func(ctx context.Context, c *ethclient.Client) error { return ch.step(ctx, c, s, id, now) })
	if e != nil {
		if re := s.retry(id, now); re != nil {
			return fmt.Errorf("outbox update: %w", re)
		}
	}
	return e
}
func compact(path, dest string) error {
	src, e := bolt.Open(path, 0600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if e != nil {
		return e
	}
	defer src.Close()
	return compactInto(src, dest)
}
