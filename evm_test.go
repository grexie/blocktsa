package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/ethconfig"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/ethereum/go-ethereum/node"
)

func TestLocalLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	k, e := crypto.GenerateKey()
	must(t, e)
	a := crypto.PubkeyToAddress(k.PublicKey)
	l, e := net.Listen("tcp", "127.0.0.1:0")
	must(t, e)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	sim := simulated.NewBackend(types.GenesisAlloc{a: {Balance: new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)}}, func(n *node.Config, _ *ethconfig.Config) {
		n.HTTPHost = "127.0.0.1"
		n.HTTPPort = port
		n.HTTPModules = []string{"eth", "net", "web3"}
		n.P2P.ListenAddr = "127.0.0.1:0"
	})
	defer sim.Close()
	c := defaults()
	c.ChainID = 1337
	c.Network = "local"
	c.RPC = fmt.Sprintf("http://127.0.0.1:%d", port)
	c.MaxFee = 1e16
	c.DayFee = 1e17
	c.MonthFee = 1e18
	c.DB = filepath.Join(t.TempDir(), "state.db")
	ch := Chain{cfg: c, key: k, address: a}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				sim.Commit()
			}
		}
	}()
	addr, e := ch.deploy(ctx)
	close(stop)
	<-done
	must(t, e)
	c.Contract = addr.Hex()
	ch.cfg = c
	s, e := openStore(c)
	must(t, e)
	web := httptest.NewServer(handler(s))
	c.Service = web.URL
	dir := t.TempDir()
	doc := filepath.Join(dir, "sample")
	must(t, os.WriteFile(doc, []byte("BlockTSA lifecycle\n"), 0600))
	h, e := document(strings.NewReader("BlockTSA lifecycle\n"), "sha512", nil)
	must(t, e)
	must(t, fetch(ctx, c, "POST", "/submit/"+external(h), new(strings.Builder)))
	web.Close()
	must(t, s.db.Close())
	s, e = openStore(c)
	must(t, e)
	defer s.db.Close()
	st, e := s.Status(h)
	must(t, e)
	if st.State != "pending" {
		t.Fatal(st)
	}
	now := nextBatch(time.Now())
	must(t, s.Batch(now))
	ms, e := s.Page(0, 1)
	must(t, e)
	if len(ms) != 1 {
		t.Fatal(ms)
	}
	id := ms[0].ID
	ec, e := ethclient.Dial(c.RPC)
	must(t, e)
	defer ec.Close()
	// Identify the local creation transaction and verify it through the reporting path.
	head, err := ec.BlockNumber(ctx)
	must(t, err)
	for height := uint64(1); height <= head && ch.cfg.DeploymentTx == ""; height++ {
		block, err := ec.BlockByNumber(ctx, new(big.Int).SetUint64(height))
		must(t, err)
		for _, tx := range block.Transactions() {
			if tx.To() == nil {
				ch.cfg.DeploymentTx = tx.Hash().Hex()
				break
			}
		}
	}
	creation, err := ch.deploymentCost(ctx, ec)
	must(t, err)
	if creation == nil || creation.Kind != "deployment" || creation.Wei == "0" || creation.Transaction != ch.cfg.DeploymentTx {
		t.Fatal(creation)
	}

	// Forward the first broadcast, then lose the RPC acknowledgement.
	unreliable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var call struct{ Method string }
		if err = json.Unmarshal(body, &call); err != nil {
			t.Error(err)
			return
		}
		res, err := http.Post(c.RPC, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		if call.Method == "eth_sendRawTransaction" {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.Copy(w, res.Body)
	}))
	bad, err := ethclient.Dial(unreliable.URL)
	must(t, err)
	if err = ch.step(ctx, bad, s, id, now); err == nil {
		t.Fatal("expected ambiguous broadcast")
	}
	bad.Close()
	unreliable.Close()
	persisted, _, err := s.loadJob(id)
	must(t, err)
	must(t, s.db.Close())
	s, err = openStore(c)
	must(t, err)
	defer s.db.Close()
	sim.Rollback()
	must(t, ch.step(ctx, ec, s, id, now))
	j, m, e := s.loadJob(id)
	must(t, e)
	if len(j.Signed) == 0 || !bytes.Equal(j.Signed, persisted.Signed) || len(j.Hashes) != 1 || m.Status != "broadcast" {
		t.Fatal(m)
	}
	// Simulate ambiguous acknowledgement with the saved envelope, then a same-nonce fee bump.
	sim.Rollback()
	must(t, ch.step(ctx, ec, s, id, now.Add(3*time.Minute)))
	j2, _, e := s.loadJob(id)
	must(t, e)
	if len(j2.Hashes) != 2 || j2.Nonce != j.Nonce {
		t.Fatal("replacement changed nonce or missing envelope")
	}
	parent, e := ec.HeaderByNumber(ctx, nil)
	must(t, e)
	sim.Commit()
	must(t, ch.step(ctx, ec, s, id, now.Add(4*time.Minute)))
	st, e = s.Status(h)
	must(t, e)
	if st.Batches[0].Timestamp == nil {
		t.Fatal("missing block time")
	}
	if !st.Batches[0].Finalized {
		must(t, sim.Fork(parent.Hash()))
		sim.Rollback()
		sim.Commit()
		sim.Commit()
		must(t, ch.step(ctx, ec, s, id, now.Add(5*time.Minute)))
	}
	for i := 0; i < 80; i++ {
		sim.Commit()
	}
	st, e = s.Status(h)
	must(t, e)
	if !st.Batches[0].Finalized {
		must(t, ch.step(ctx, ec, s, id, now.Add(6*time.Minute)))
	}
	st, e = s.Status(h)
	must(t, e)
	if st.State != "finalized" { // Orphaned transaction may first need a rebroadcast.
		for i := 0; i < 80; i++ {
			sim.Commit()
		}
		must(t, ch.step(ctx, ec, s, id, now.Add(7*time.Minute)))
		st, e = s.Status(h)
		must(t, e)
	}
	if st.State != "finalized" {
		t.Fatal(st)
	}
	m = st.Batches[0]
	web = httptest.NewServer(handler(s))
	defer web.Close()
	c.Service = web.URL
	var data strings.Builder
	must(t, fetch(ctx, c, "GET", "/"+external(h)+"/proof", &data))
	p, e := decodeProof([]byte(data.String()))
	must(t, e)
	proofFile := filepath.Join(dir, "saved.txt")
	f, e := os.Create(proofFile)
	must(t, e)
	must(t, writeProof(f, p))
	must(t, f.Close())
	must(t, fileCommand(ctx, c, []string{"verify", doc, "--proof", proofFile}))
	if _, e = inspect(ctx, ec, common.HexToAddress(c.Contract), make([]byte, 64), common.HexToHash(m.Transaction), p.LogIndex); e == nil {
		t.Fatal("accepted wrong root")
	}
	wrongIndex := *p.LogIndex + 1
	root, e := parseHash(m.MerkleRoot)
	must(t, e)
	if _, e = inspect(ctx, ec, common.HexToAddress(c.Contract), root, common.HexToHash(m.Transaction), &wrongIndex); e == nil {
		t.Fatal("accepted wrong log index")
	}
	_, fresh, e := s.Submit(h, "local", now.Add(time.Hour))
	must(t, e)
	if fresh {
		t.Fatal("duplicate accepted")
	}
	_, fresh, e = s.Submit(h, "local", now.Add(48*time.Hour))
	must(t, e)
	if !fresh {
		t.Fatal("resubmission refused")
	}
	must(t, s.Prune(m.Expires.Add(-time.Nanosecond)))
	before, e := s.Status(h)
	must(t, e)
	if len(before.Batches) != 1 {
		t.Fatal("premature retention expiry")
	}
	must(t, s.Prune(m.Expires.Add(time.Second)))
	st, e = s.Status(h)
	must(t, e)
	if st.State != "pending" || len(st.Batches) != 0 {
		t.Fatal(st)
	}
	// A different finalized transaction consumes the reserved nonce. Reconcile before signing again.
	later := nextBatch(now.Add(48 * time.Hour))
	must(t, s.Batch(later))
	batch, e := s.Page(0, 1)
	must(t, e)
	id = batch[0].ID
	must(t, ch.step(ctx, ec, s, id, later))
	conflict, _, e := s.loadJob(id)
	must(t, e)
	sim.Rollback()
	alternate, e := ch.sign(ctx, ec, conflict.Nonce, &a, nil, nil)
	must(t, e)
	must(t, ec.SendTransaction(ctx, alternate))
	for i := 0; i < 80; i++ {
		sim.Commit()
	}
	var reset Job
	for i := 0; i < 40; i++ {
		must(t, ch.step(ctx, ec, s, id, later.Add(time.Minute)))
		reset, _, e = s.loadJob(id)
		must(t, e)
		if len(reset.Signed) == 0 {
			break
		}
	}
	if len(reset.Signed) != 0 || reset.Reserve != 0 {
		t.Fatal("nonce conflict was not reconciled")
	}
	must(t, ch.step(ctx, ec, s, id, later.Add(2*time.Minute)))
	next, _, e := s.loadJob(id)
	must(t, e)
	if next.Nonce != conflict.Nonce+1 {
		t.Fatal("nonce recovery")
	}
	t.Logf("canonical proof on local chain 1337, block %d, %d bytes, cost %s wei", m.BlockNumber, len(data.String()), m.Cost)
}
