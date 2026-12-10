package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

const explorerPageSize = 20

type identifierView struct{ Value, Label, Short, URL string }

func pageIdentifier(value, label string, chainID int64) identifierView {
	id := identifierView{Value: value, Label: label}
	raw, err := parseHash(value)
	if err != nil {
		return id
	}
	id.Short = "0x" + strings.ToUpper(value[2:8]) + "..." + strings.ToUpper(value[len(value)-6:])
	if label == "transaction ID" && len(raw) == 32 {
		switch chainID {
		case 8453:
			id.URL = "https://basescan.org/tx/" + value
		case 84532:
			id.URL = "https://sepolia.basescan.org/tx/" + value
		}
	}
	return id
}

func pageTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

type metric struct{ Key, Label, Value string }
type statisticsView struct {
	Network string
	ChainID int64
	Metrics []metric
	Costs   []receiptCost
}

func metricText(v any) string {
	switch n := v.(type) {
	case time.Time:
		return pageTime(n)
	case string:
		return n
	case float64:
		v = int64(math.Round(n))
	}
	s := fmt.Sprint(v)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

type explorerView struct {
	Records        []MerkleBatch
	Previous, Next string
}

func explorerURL(before uint64) string {
	if before == 0 {
		return "/explorer"
	}
	return "/explorer?before=" + strconv.FormatUint(before, 10)
}

func (s *Store) viewData(v liveView) (pageData, error) {
	if v.limit == 0 {
		values, err := s.Stats(time.Now().UTC())
		if err != nil {
			return pageData{}, err
		}
		stats := statisticsView{Network: s.c.Network, ChainID: s.c.ChainID, Costs: values["recentCosts"].([]receiptCost)}
		for _, field := range [][2]string{
			{"accepted", "Accepted submissions"}, {"generated", "Generated Merkle batches"}, {"anchored", "Anchored batches"},
			{"finalized", "Finalized batches"}, {"pending", "Pending submissions"}, {"averageLeavesPerBatch", "Average leaves per batch"}, {"averageProofBytes", "Average proof path (bytes)"},
			{"databaseBytes", "Database bytes"}, {"uptimeSeconds", "Uptime (seconds)"}, {"nextBatchAt", "Next batch (UTC)"},
			{"dailyEth", "Daily spend (ETH)"}, {"monthlyEth", "Monthly spend (ETH)"}, {"annualEth", "Annual spend (ETH)"},
		} {
			stats.Metrics = append(stats.Metrics, metric{field[0], field[1], metricText(values[field[0]])})
		}
		return pageData{Title: "Service statistics · BlockTSA", Description: "Usage and transaction costs for the timestamp service.", Stream: "/stats/events?format=html", Statistics: &stats}, nil
	}
	var page explorerView
	err := s.db.View(func(t *bolt.Tx) error {
		rows, err := pageRecords(t, v.before, v.limit+1)
		if err != nil {
			return err
		}
		if len(rows) > v.limit {
			rows = rows[:v.limit]
			page.Next = explorerURL(rows[len(rows)-1].ID)
		}
		page.Records = rows
		if v.before != 0 {
			page.Previous = explorerURL(0)
			c := bucket(t, "batches").Cursor()
			k, _ := c.Seek(u64(v.before))
			for n := 0; k != nil && n < v.limit; n++ {
				k, _ = c.Next()
			}
			if k != nil {
				page.Previous = explorerURL(num(k))
			}
		}
		return nil
	})
	return pageData{Title: "Merkle batch explorer · BlockTSA", Description: "Browse retained Merkle batches and their blockchain commitments.", Stream: fmt.Sprintf("/batches/events?format=html&limit=%d&before=%d", v.limit, v.before), Explorer: &page}, err
}

func (s *Store) serveView(w http.ResponseWriter, v liveView) {
	p, err := s.viewData(v)
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	sendPage(w, renderPage(p))
}

func (s *Store) viewUpdate(v liveView) ([]byte, error) {
	p, err := s.viewData(v)
	if err != nil {
		return nil, err
	}
	sections := make(map[string]string)
	render := func(name string, data any) error {
		var body bytes.Buffer
		if err := layout.ExecuteTemplate(&body, name, data); err != nil {
			return err
		}
		sections[name] = body.String()
		return nil
	}
	if p.Statistics != nil {
		for _, field := range p.Statistics.Metrics {
			sections["metric-"+field.Key] = field.Value
		}
		err = render("fee-rows", p.Statistics)
	} else {
		err = render("explorer-values", p.Explorer)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(sections)
}
