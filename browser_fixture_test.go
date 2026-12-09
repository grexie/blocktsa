package main

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/ethconfig"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/ethereum/go-ethereum/node"
)

// The browser suite owns this loopback-only process and terminates it after testing.
func TestBrowserService(t *testing.T) {
	if os.Getenv("BLOCKTSA_BROWSER_FIXTURE") != "1" {
		t.Skip("started by browser suite")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	k, e := crypto.GenerateKey()
	must(t, e)
	a := crypto.PubkeyToAddress(k.PublicKey)
	sim := simulated.NewBackend(types.GenesisAlloc{a: {Balance: new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)}}, func(n *node.Config, _ *ethconfig.Config) {
		n.HTTPHost = "127.0.0.1"
		n.HTTPPort = 18932
		n.HTTPModules = []string{"eth", "net", "web3"}
		n.HTTPCors = []string{"http://127.0.0.1:18931"}
		n.P2P.ListenAddr = "127.0.0.1:0"
	})
	defer sim.Close()
	stopMiner := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(400 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stopMiner:
				return
			case <-tick.C:
				sim.Commit()
			}
		}
	}()
	defer func() { close(stopMiner); <-done }()
	c := defaults()
	c.DB = filepath.Join(t.TempDir(), "state.db")
	c.Listen = "127.0.0.1:18931"
	c.RPC = "http://127.0.0.1:18932"
	c.ChainID = 1337
	c.Network = "local"
	c.MaxFee = 1e16
	c.DayFee = 1e17
	c.MonthFee = 1e18
	c.PerIP = 100
	// Separate simulated browser clients while exercising the normal request ceiling.
	c.Proxy = "127.0.0.1/32"
	ch := Chain{cfg: c, key: k, address: a}
	addr, e := ch.deploy(ctx)
	must(t, e)
	c.Contract = addr.Hex()
	t.Setenv("BLOCKTSA_PRIVATE_KEY", fmt.Sprintf("%x", crypto.FromECDSA(k)))
	must(t, serve(ctx, c))
}
