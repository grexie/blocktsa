package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestServerRenderedPagesAndPagination(t *testing.T) {
	s := testStore(t)
	digest := "0x" + strings.Repeat("a", 128)
	txID := "0x" + strings.Repeat("b", 64)
	now := time.Now().UTC()
	must(t, s.db.Update(func(tx *bolt.Tx) error {
		// Non-contiguous IDs model records already removed by retention.
		for id := uint64(2); id <= 90; id += 2 {
			m := Manifest{ID: id, Digest: digest, ChainID: 8453, Transaction: txID, Timestamp: &now, URL: "/" + digest + "/manifest"}
			if err := putJSON(bucket(tx, "meta"), u64(id), m); err != nil {
				return err
			}
		}
		return putJSON(bucket(tx, "settings"), []byte(deploymentFeeKey), receiptCost{Kind: "deployment", Transaction: txID, Timestamp: now, Wei: "1100059431518", Finalized: true})
	}))
	h := handler(s)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	first := get("/explorer")
	for _, want := range []string{"<dt>SHA512</dt>", "Manifest 90<", "Manifest 52<", "/explorer?before=52", "0xAAAAAA...AAAAAA", "https://basescan.org/tx/" + txID, "/" + digest + "/manifest"} {
		if !strings.Contains(first, want) {
			t.Fatal(want)
		}
	}
	for _, page := range []struct {
		path, previous, next string
		count                int
	}{
		{"/explorer", "", "/explorer?before=52", 20}, {"/explorer?before=52", "/explorer", "/explorer?before=12", 20}, {"/explorer?before=12", "/explorer?before=52", "", 5},
	} {
		body := get(page.path)
		if strings.Count(body, "class=\"manifest-card\"") != page.count {
			t.Fatal(page.path)
		}
		for rel, link := range map[string]string{"prev": page.previous, "next": page.next} {
			attr := fmt.Sprintf("rel=\"%s\" href=\"%s\"", rel, link)
			if link != "" && !strings.Contains(body, attr) || link == "" && strings.Contains(body, fmt.Sprintf("rel=\"%s\"", rel)) {
				t.Fatal(page.path, attr)
			}
		}
	}
	stats := get("/statistics")
	for _, want := range []string{"0.000001100", "Contract deployment", "ETH", "0xBBBBBB...BBBBBB", "https://basescan.org/tx/" + txID} {
		if !strings.Contains(stats, want) {
			t.Fatal(want)
		}
	}
}
