package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"
)

type Config struct {
	DeploymentTx                                                             string
	Cloudflare                                                               string
	AnchorMode                                                               string
	DB, Listen, Network, RPC, Contract, Service, Wallet, PasswordFile, Proxy string
	ChainID                                                                  int64
	PerIP, Global, Batch, Queue, IPv6Bits, RetentionDays                     int
	MaxDB, MaxFee, DayFee, MonthFee, ExtraFee                                int64
}

func defaults() Config {
	return Config{AnchorMode: "active", DB: "data/blocktsa.db", Listen: "127.0.0.1:8080", Network: "base", RPC: "https://mainnet.base.org", Service: "https://blocktsa.com", Wallet: "data/keystore", ChainID: 8453, PerIP: 1, Global: 600, Batch: 1000, Queue: 10000, IPv6Bits: 128, RetentionDays: 30, MaxDB: 4 << 30, MaxFee: 100000000000000, DayFee: 5000000000000000, MonthFee: 100000000000000000, ExtraFee: 10000000000000}
}
func configuration(args []string) (Config, []string, error) {
	c := defaults()
	f := flag.NewFlagSet("blocktsa", flag.ContinueOnError)
	f.StringVar(&c.AnchorMode, "anchor-mode", c.AnchorMode, "active or paused (queue without signing)")
	f.StringVar(&c.DB, "db", c.DB, "database path")
	f.StringVar(&c.Listen, "listen", c.Listen, "HTTP listen address")
	f.StringVar(&c.Network, "chain", c.Network, "base, base-sepolia or custom name")
	f.StringVar(&c.RPC, "rpc", c.RPC, "comma-separated HTTP RPC endpoints")
	f.StringVar(&c.DeploymentTx, "deployment-tx", "", "contract creation transaction to include in spend totals")
	f.StringVar(&c.Contract, "contract", "", "trusted deployed contract address")
	f.StringVar(&c.Service, "service", c.Service, "API base URL")
	f.StringVar(&c.Wallet, "wallet", c.Wallet, "encrypted keystore directory")
	f.StringVar(&c.PasswordFile, "password-file", "", "keystore password file")
	f.StringVar(&c.Cloudflare, "cloudflare-cidrs", "", "Cloudflare ingress CIDRs authorized for CF-Connecting-IP")
	f.StringVar(&c.Proxy, "trusted-proxies", "", "comma-separated trusted CIDRs")
	f.Int64Var(&c.ChainID, "chain-id", c.ChainID, "expected chain ID")
	f.IntVar(&c.PerIP, "per-ip", c.PerIP, "new digests per IP per UTC minute")
	f.IntVar(&c.Global, "global", c.Global, "new digests per UTC minute")
	f.IntVar(&c.Batch, "batch", c.Batch, "maximum hashes per minute")
	f.IntVar(&c.Queue, "queue", c.Queue, "pending queue capacity")
	f.IntVar(&c.IPv6Bits, "ipv6-prefix", c.IPv6Bits, "IPv6 grouping bits")
	f.IntVar(&c.RetentionDays, "retention-days", c.RetentionDays, "days after observed finality")
	f.Int64Var(&c.MaxDB, "max-db", c.MaxDB, "database admission threshold in bytes")
	f.Int64Var(&c.MaxFee, "max-fee", c.MaxFee, "per-transaction execution fee plus ancillary reserve, wei")
	f.Int64Var(&c.DayFee, "daily-fee", c.DayFee, "UTC day budget, wei")
	f.Int64Var(&c.MonthFee, "monthly-fee", c.MonthFee, "UTC month budget, wei")
	f.Int64Var(&c.ExtraFee, "extra-fee", c.ExtraFee, "ancillary network fee reserve, wei")
	cfg := os.Getenv("BLOCKTSA_CONFIG")
	if cfg != "" {
		b, e := os.ReadFile(cfg)
		if e != nil {
			return c, nil, e
		}
		m := map[string]string{}
		if e = json.Unmarshal(b, &m); e != nil {
			return c, nil, e
		}
		for k, v := range m {
			if e = f.Set(k, v); e != nil {
				return c, nil, e
			}
		}
	}
	var err error
	f.VisitAll(func(x *flag.Flag) {
		if v, ok := os.LookupEnv("BLOCKTSA_" + strings.ToUpper(strings.ReplaceAll(x.Name, "-", "_"))); ok && err == nil {
			err = f.Set(x.Name, v)
		}
	})
	if err != nil {
		return c, nil, err
	}
	// Configuration options may appear before or after positional CLI arguments.
	var rest []string
	for i := 0; i < len(args); i++ {
		s := strings.TrimLeft(args[i], "-")
		name, v, has := strings.Cut(s, "=")
		if args[i] == s || f.Lookup(name) == nil {
			rest = append(rest, args[i])
			continue
		}
		if !has {
			i++
			if i == len(args) {
				return c, nil, fmt.Errorf("missing --%s value", name)
			}
			v = args[i]
		}
		if err = f.Set(name, v); err != nil {
			return c, nil, err
		}
	}
	explicit := map[string]bool{}
	f.Visit(func(x *flag.Flag) { explicit[x.Name] = true })
	if c.Network == "base-sepolia" {
		if !explicit["chain-id"] {
			c.ChainID = 84532
		}
		if !explicit["rpc"] {
			c.RPC = "https://sepolia.base.org"
		}
	}
	if c.Network != "base" && c.Network != "base-sepolia" && (!explicit["chain-id"] || !explicit["rpc"]) {
		return c, nil, errors.New("custom network requires --chain-id and --rpc")
	}
	if (c.AnchorMode != "active" && c.AnchorMode != "paused") || c.ChainID <= 0 || c.Batch < 1 || c.Batch > 10000 || c.Queue < 1 || c.PerIP < 1 || c.Global < 1 || c.Global > 100000 || c.IPv6Bits < 1 || c.IPv6Bits > 128 || c.RetentionDays < 1 || c.RetentionDays > 36500 || c.MaxFee <= 0 || c.ExtraFee < 0 || c.ExtraFee >= c.MaxFee || c.DayFee <= 0 || c.MonthFee <= 0 || c.MaxDB < 1048576 {
		return c, nil, errors.New("configuration limit out of range")
	}
	if c.DeploymentTx != "" {
		raw, err := parseHash(c.DeploymentTx)
		if err != nil || len(raw) != 32 {
			return c, nil, errors.New("invalid deployment transaction hash")
		}
		c.DeploymentTx = external(raw)
		if _, err := contractAddr(c); err != nil {
			return c, nil, err
		}
	}
	for _, list := range []string{c.Proxy, c.Cloudflare} {
		if _, e := prefixes(list); e != nil {
			return c, nil, e
		}
	}
	return c, rest, nil
}
func nextBatch(t time.Time) time.Time { return t.UTC().Truncate(time.Minute).Add(time.Minute) }

func prefixes(list string) ([]netip.Prefix, error) {
	var values []netip.Prefix
	if list != "" {
		for _, item := range strings.Split(list, ",") {
			p, e := netip.ParsePrefix(strings.TrimSpace(item))
			if e != nil {
				return nil, e
			}
			values = append(values, p)
		}
	}
	return values, nil
}
