package main

import (
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	bolt "go.etcd.io/bbolt"
)

func TestDisplayETH(t *testing.T) {
	for wei, want := range map[string]string{
		"0": "0.000000000", "499999999": "0.000000000", "500000000": "0.000000001",
		"1100059431518": "0.000001100", "999999999500000000": "1.000000000",
		"123456789012345678901234567890123456789": "123456789012345678901.234567890",
	} {
		n, _ := new(big.Int).SetString(wei, 10)
		if got := displayETH(n); got != want || n.String() != wei {
			t.Errorf("%s wei rendered as %s, want %s", wei, got, want)
		}
	}
}

func TestMinedSpendAcrossReorgRestartAndFinality(t *testing.T) {
	s := testStore(t)
	first := time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC)
	next := first.Add(time.Second)
	// Model an existing database with a finalized anchor and no provisional accounting.
	must(t, s.db.Update(func(tx *bolt.Tx) error {
		if err := updatePeriodCosts(bucket(tx, "costs"), "", first, big.NewInt(300000000)); err != nil {
			return err
		}
		b := bucket(tx, "recent")
		seq, err := b.NextSequence()
		if err != nil {
			return err
		}
		return putJSON(b, u64(seq), map[string]any{"transaction": "older", "timestamp": first, "costWei": "300000000"})
	}))
	deploy := receiptCost{Kind: "deployment", Transaction: "deployment", Timestamp: first, Wei: "300000000", Finalized: true}
	must(t, s.db.Update(func(tx *bolt.Tx) error { return putJSON(bucket(tx, "settings"), []byte(deploymentFeeKey), deploy) }))
	m := Manifest{ID: 1}
	j := Job{}
	hash := common.HexToHash("0xbeef")
	record := func(at time.Time, block string) {
		t.Helper()
		fee := &includedCost{receiptCost: receiptCost{Transaction: hash.Hex(), Timestamp: at, Wei: "900000000"}, BlockHash: block}
		must(t, s.updateManifest(func(tx *bolt.Tx) error {
			if err := setIncludedCost(tx, &j, m.ID, fee); err != nil {
				return err
			}
			return saveJob(tx, j, m, at)
		}))
		var err error
		j, m, err = s.loadJob(m.ID)
		must(t, err)
	}
	check := func(at time.Time, wei, eth string, count int) []receiptCost {
		t.Helper()
		stats, err := s.Stats(at)
		must(t, err)
		for _, p := range []string{"daily", "monthly", "annual"} {
			if stats[p+"Wei"] != wei || stats[p+"Eth"] != eth {
				t.Fatalf("%s = %v / %v", p, stats[p+"Wei"], stats[p+"Eth"])
			}
		}
		rows := stats["recentCosts"].([]receiptCost)
		if len(rows) != count {
			t.Fatal(rows)
		}
		return rows
	}
	record(first, "first block")
	record(first, "first block")
	check(first, "1500000000", "0.000000002", 3)
	must(t, s.db.Close())
	var err error
	s, err = openStore(s.c)
	must(t, err)
	defer s.db.Close()
	j, m, err = s.loadJob(m.ID)
	must(t, err)
	if j.IncludedFee == nil || j.IncludedFee.Wei != "900000000" {
		t.Fatal("missing persisted fee")
	}
	must(t, s.updateManifest(func(tx *bolt.Tx) error {
		if err := setIncludedCost(tx, &j, m.ID, nil); err != nil {
			return err
		}
		return saveJob(tx, j, m, next)
	}))
	check(first, "600000000", "0.000000001", 2)
	record(next, "replacement block")
	check(first, "600000000", "0.000000001", 3)
	rows := check(next, "900000000", "0.000000001", 3)
	if rows[0].Finalized || rows[0].Kind != "anchor" || rows[0].ETH != "0.000000001" {
		t.Fatal(rows)
	}
	// A reverted transaction still spends gas; the next attempt starts with a clean job.
	ev := Evidence{Header: &types.Header{Time: uint64(next.Unix())}, Receipt: &types.Receipt{TxHash: hash, Status: 0}}
	must(t, s.settle(j, m, ev, big.NewInt(900000000), next))
	rows = check(next, "900000000", "0.000000001", 3)
	if !rows[0].Finalized || rows[0].Transaction != hash.Hex() {
		t.Fatal(rows)
	}
	j, _, err = s.loadJob(m.ID)
	must(t, err)
	if j.IncludedFee != nil {
		t.Fatal("retry retained settled fee")
	}
}
