package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testServer struct {
	t    *testing.T
	srv  *httptest.Server
	path string
}

func newTestServer(t *testing.T) *testServer {
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	clock := func() time.Time { return time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC) } // 10:00 in Manila
	srv := httptest.NewServer(NewServer(store, ui, clock))
	t.Cleanup(srv.Close)
	return &testServer{t: t, srv: srv, path: path}
}

func (ts *testServer) post(path, body string) (int, map[string]any) {
	ts.t.Helper()
	res, err := http.Post(ts.srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		ts.t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (ts *testServer) ok(path, body string) map[string]any {
	ts.t.Helper()
	code, out := ts.post(path, body)
	if code != http.StatusOK {
		ts.t.Fatalf("%s %s: %d %v", path, body, code, out)
	}
	return out
}

func (ts *testServer) get(path string) (int, string) {
	ts.t.Helper()
	res, err := http.Get(ts.srv.URL + path)
	if err != nil {
		ts.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func (ts *testServer) setup() {
	ts.ok("/api/entry", `{"kind":"line","on":"2026-12-01","name":"Example Lines"}`)
	ts.ok("/api/entry", `{"kind":"port","on":"2026-12-01","name":"Manila North Port"}`)
	ts.ok("/api/entry", `{"kind":"port","on":"2026-12-01","name":"Cebu"}`)
}

func TestTypedAmountsAreParsedStrictly(t *testing.T) {
	ts := newTestServer(t)
	ts.setup()
	code, out := ts.post("/api/entry", `{"kind":"rate","on":"2026-12-01","rate":{"charge":"arrastre","port":"P1","class":"20ft loaded","basis":"unit","rate":"1,75,8","effective":"2026-07-01","source":"news report","vat":"unknown"}}`)
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "a comma can only separate thousands") {
		t.Fatalf("%d %v", code, out)
	}
	saved := ts.ok("/api/entry", `{"kind":"rate","on":"2026-12-01","rate":{"charge":"arrastre","port":"P1","class":"20ft loaded","basis":"unit","rate":"1,758","effective":"2026-07-01","source":"news report","vat":"unknown"}}`)
	if saved["rate"].(map[string]any)["rateC"].(float64) != 175800 {
		t.Fatalf("%v", saved)
	}
	code, out = ts.post("/api/entry", `{"kind":"line","on":"2026-12-01","name":"X","extra":1}`)
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "unknown field") {
		t.Fatalf("unknown field: %d %v", code, out)
	}
}

func TestSheetPreviewAndSavedQuote(t *testing.T) {
	ts := newTestServer(t)
	ts.setup()
	ts.ok("/api/entry", `{"kind":"rate","on":"2026-12-01","rate":{"charge":"freight","line":"L1","from":"P1","to":"P2","class":"pallet","basis":"rt","rate":"1,200","min":"1,500","effective":"2026-01-01","source":"line quote 12/2026","checked":true,"vat":"incl"}}`)
	shipment := `{"line":"L1","from":"P1","to":"P2","class":"Pallet","count":2,"weight":"800","volume":"2.5","etd":"2026-12-22","eta":"2026-12-24"}`
	out := ts.ok("/api/sheet", `{"shipment":`+shipment+`}`)
	sheet := out["sheet"].(map[string]any)
	// W/M: 0.8 t against 2.5 cbm, charged by measure: 2.5 × 1,200 = 3,000, above the 1,500 minimum.
	if sheet["totalC"].(float64) != 300000 || sheet["complete"].(bool) {
		t.Fatalf("%v", sheet)
	}
	code, bad := ts.post("/api/sheet", `{"shipment":`+shipment+`,"choices":{"origin-trucking":{"how":"none"}}}`)
	if code != http.StatusBadRequest || !strings.Contains(bad["error"].(string), "say why") {
		t.Fatalf("%d %v", code, bad)
	}
	out = ts.ok("/api/sheet", `{"shipment":`+shipment+`,"choices":{"origin-trucking":{"how":"amount","amount":"4,500","note":"trucker's quote"}}}`)
	if out["sheet"].(map[string]any)["totalC"].(float64) != 750000 {
		t.Fatalf("%v", out)
	}
	ts.ok("/api/entry", `{"kind":"book","on":"2026-12-15","booking":{"line":"L1","vessel":"MV Example","voyage":"12","from":"P1","to":"P2","cutoff":"2026-12-21T17:00","etd":"2026-12-22","eta":"2026-12-24","shipper":"S","consignee":"C","class":"pallet","count":2,"weight":"800","volume":"2.5"}}`)
	q := ts.ok("/api/entry", `{"kind":"quote","on":"2026-12-20","ref":"B0001","choices":{"origin-trucking":{"how":"amount","amount":"4500","note":"trucker's quote"}}}`)
	if q["sheet"].(map[string]any)["totalC"].(float64) != 750000 {
		t.Fatalf("%v", q)
	}
	code, body := ts.get("/api/state")
	if code != http.StatusOK || !strings.Contains(body, "Saved cost sheet is incomplete") || !strings.Contains(body, `"now":"2026-12-20T10:00"`) {
		t.Fatalf("%d %s", code, body)
	}
	code, csv := ts.get("/api/bookings.csv")
	if code != http.StatusOK || !strings.Contains(csv, "B0001") || !strings.Contains(csv, "INCOMPLETE") {
		t.Fatalf("%d %s", code, csv)
	}
}

func TestExportRefusedFromATamperedBook(t *testing.T) {
	ts := newTestServer(t)
	ts.setup()
	raw, _ := os.ReadFile(ts.path)
	tampered := strings.Replace(string(raw), "Cebu", "Cebu Baseport", 1)
	if err := os.WriteFile(ts.path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(ts.path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	srv := httptest.NewServer(NewServer(store, ui, time.Now))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/bookings.csv")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("export from a tampered book: %d", res.StatusCode)
	}
	res, _ = http.Get(srv.URL + "/api/state")
	var st struct {
		Health health `json:"health"`
	}
	_ = json.NewDecoder(res.Body).Decode(&st)
	res.Body.Close()
	if st.Health.Chain.OK || st.Health.Chain.BreakAt != 2 {
		t.Fatalf("%+v", st.Health)
	}
}

func TestInterfaceIsServed(t *testing.T) {
	ts := newTestServer(t)
	code, body := ts.get("/")
	if code != http.StatusOK || !strings.Contains(body, "Content-Security-Policy") || !strings.Contains(body, "assets/app.js") {
		t.Fatalf("%d", code)
	}
}

// A page on another site must not be able to write to the book.
func TestCrossSiteWritesRefused(t *testing.T) {
	ts := newTestServer(t)
	body := `{"kind":"line","on":"2026-12-01","name":"Evil Lines"}`
	for _, c := range []struct{ ctype, origin string }{{"text/plain", ""}, {"application/json", "https://evil.example"}} {
		req, _ := http.NewRequest(http.MethodPost, ts.srv.URL+"/api/entry", strings.NewReader(body))
		req.Header.Set("Content-Type", c.ctype)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode < 400 {
			t.Fatalf("%+v accepted: %d", c, res.StatusCode)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, ts.srv.URL+"/api/entry", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", ts.srv.URL)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("same-origin write refused: %d", res.StatusCode)
	}
}
