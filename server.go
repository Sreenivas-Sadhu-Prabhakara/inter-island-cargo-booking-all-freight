package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/inter-island-cargo-booking-all-freight/internal/cargo"
)

const maxBodyBytes = 1 << 20

// Server wires the local interface and the JSON API over one Store. All of it
// is same-origin on the loopback address; there is no outbound request.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock the time is read from at the
// moment of each request, never cached.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/log", s.handleLog)
	s.mux.HandleFunc("GET /api/bookings.csv", s.handleCSV)
	s.mux.HandleFunc("POST /api/sheet", s.handleSheet)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A web page on another site must not write to this book: a cross-site
	// form or no-cors fetch carries a foreign Origin, or cannot send JSON.
	if r.Method == http.MethodPost {
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			writeError(w, http.StatusForbidden, fmt.Errorf("refused: the request came from another site (%s)", o))
			return
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeError(w, http.StatusUnsupportedMediaType, fmt.Errorf("refused: send JSON"))
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// health is reported with every answer: a broken chain or a replay error is
// shown beside the figures, never hidden behind an empty book.
type health struct {
	Chain       cargo.ChainCheck `json:"chain"`
	ReplayError string           `json:"replayError"`
}

func (s *Server) replayed() (*cargo.State, health) {
	var st *cargo.State
	var h health
	s.store.Read(func(l *cargo.Log) {
		h.Chain = cargo.VerifyChain(l.Entries)
		var err error
		st, err = l.Replay()
		if err != nil {
			h.ReplayError = err.Error()
		}
	})
	return st, h
}

type rateView struct {
	*cargo.RateState
	UsedBy []string `json:"usedBy"`
}

type shipmentView struct {
	*cargo.Shipment
	Flags []cargo.Flag `json:"flags"`
}

type sheetLine struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type stateResponse struct {
	Today     string         `json:"today"`
	Now       string         `json:"now"`
	DataFile  string         `json:"dataFile"`
	Health    health         `json:"health"`
	Lines     []cargo.Named  `json:"lines"`
	Ports     []cargo.Named  `json:"ports"`
	Rates     []rateView     `json:"rates"`
	Shipments []shipmentView `json:"shipments"`
	Classes   []string       `json:"classes"`
	SheetKeys []sheetLine    `json:"sheetKeys"`
	Entries   int            `json:"entries"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	now := s.now().In(cargo.Manila)
	st, h := s.replayed()
	out := stateResponse{Today: now.Format("2006-01-02"), Now: now.Format("2006-01-02T15:04"), DataFile: s.store.Path(), Health: h,
		Lines: append([]cargo.Named{}, st.Lines...), Ports: append([]cargo.Named{}, st.Ports...),
		Rates: []rateView{}, Shipments: []shipmentView{}, Classes: []string{}, SheetKeys: []sheetLine{}}
	seen := map[string]bool{}
	addClass := func(c string) {
		if k := cargo.NormKey(c); k != "" && !seen[k] {
			seen[k] = true
			out.Classes = append(out.Classes, c)
		}
	}
	for _, r := range st.Rates {
		out.Rates = append(out.Rates, rateView{RateState: r, UsedBy: append([]string{}, st.QuotesUsing(r.ID)...)})
		if r.SupersededBy == "" {
			addClass(r.Class)
		}
	}
	for _, sh := range st.Shipments {
		out.Shipments = append(out.Shipments, shipmentView{Shipment: sh, Flags: append([]cargo.Flag{}, st.Flags(sh, now)...)})
		addClass(sh.Booking.Class)
	}
	sort.Strings(out.Classes)
	for _, k := range cargo.SheetKeys() {
		out.SheetKeys = append(out.SheetKeys, sheetLine{Key: k, Label: cargo.LineLabel(k)})
	}
	s.store.Read(func(l *cargo.Log) { out.Entries = len(l.Entries) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	var entries []cargo.Entry
	s.store.Read(func(l *cargo.Log) { entries = append([]cargo.Entry{}, l.Entries...) })
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "chain": cargo.VerifyChain(entries)})
}

// handleCSV refuses an export from a book that fails its checks: a file that
// looks like a clean register must not leave the machine from a damaged one.
func (s *Server) handleCSV(w http.ResponseWriter, r *http.Request) {
	st, h := s.replayed()
	switch {
	case !h.Chain.OK:
		writeError(w, http.StatusConflict, fmt.Errorf("not exported: the book fails its integrity check (%s)", h.Chain.Reason))
		return
	case h.ReplayError != "":
		writeError(w, http.StatusConflict, fmt.Errorf("not exported: the book does not replay cleanly (%s)", h.ReplayError))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="inter-island-bookings.csv"`)
	_ = st.WriteBookingsCSV(w, s.now())
}

// ---------- requests: amounts arrive as typed and are parsed here, strictly ----------

type choiceRequest struct {
	How    string `json:"how"`
	Amount string `json:"amount"`
	Note   string `json:"note"`
}

func parseChoices(in map[string]choiceRequest) (map[string]cargo.Choice, error) {
	out := map[string]cargo.Choice{}
	for k, c := range in {
		ch := cargo.Choice{How: strings.TrimSpace(c.How), Note: strings.TrimSpace(c.Note)}
		if ch.How == "card" {
			ch.How = ""
		}
		if ch.How == "amount" {
			a, err := cargo.ParsePesos(c.Amount, cargo.LineLabel(k)+" amount")
			if err != nil {
				return nil, err
			}
			ch.AmountC = a
		}
		if ch.How == "" && ch.Note == "" {
			continue
		}
		out[k] = ch
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

type bookingRequest struct {
	Line      string `json:"line"`
	Vessel    string `json:"vessel"`
	Voyage    string `json:"voyage"`
	From      string `json:"from"`
	To        string `json:"to"`
	Cutoff    string `json:"cutoff"`
	ETD       string `json:"etd"`
	ETA       string `json:"eta"`
	Shipper   string `json:"shipper"`
	Consignee string `json:"consignee"`
	Goods     string `json:"goods"`
	Class     string `json:"class"`
	Count     int    `json:"count"`
	Weight    string `json:"weight"`
	Volume    string `json:"volume"`
}

// optQty reads an optional weight or volume: blank is "not given" (zero),
// which the cost sheet treats as missing for any rate that needs it.
func optQty(raw, what string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, nil
	}
	if strings.HasPrefix(what, "volume") {
		return cargo.ParseCbm(raw, what)
	}
	return cargo.ParseKg(raw, what)
}

func (b *bookingRequest) parse() (*cargo.Booking, error) {
	weight, err := optQty(b.Weight, "weight (kg)")
	if err != nil {
		return nil, err
	}
	volume, err := optQty(b.Volume, "volume (cbm)")
	if err != nil {
		return nil, err
	}
	return &cargo.Booking{Line: b.Line, Vessel: b.Vessel, Voyage: b.Voyage, From: b.From, To: b.To, Cutoff: b.Cutoff, ETD: b.ETD, ETA: b.ETA,
		Shipper: b.Shipper, Consignee: b.Consignee, Goods: b.Goods, Class: b.Class, Count: b.Count, WeightG: weight, VolumeL: volume}, nil
}

type rateRequest struct {
	Charge    string `json:"charge"`
	Line      string `json:"line"`
	From      string `json:"from"`
	To        string `json:"to"`
	Port      string `json:"port"`
	Class     string `json:"class"`
	Basis     string `json:"basis"`
	Rate      string `json:"rate"`
	Min       string `json:"min"`
	Effective string `json:"effective"`
	Source    string `json:"source"`
	Checked   bool   `json:"checked"`
	VAT       string `json:"vat"`
}

func (r *rateRequest) parse() (*cargo.Rate, error) {
	rate, err := cargo.ParsePesos(r.Rate, "rate")
	if err != nil {
		return nil, err
	}
	var min int64
	if strings.TrimSpace(r.Min) != "" {
		if min, err = cargo.ParsePesos(r.Min, "minimum charge"); err != nil {
			return nil, err
		}
	}
	return &cargo.Rate{Charge: r.Charge, Line: r.Line, From: r.From, To: r.To, Port: r.Port, Class: r.Class, Basis: r.Basis,
		RateC: rate, MinC: min, Effective: strings.TrimSpace(r.Effective), Source: r.Source, Checked: r.Checked, VAT: r.VAT}, nil
}

type sheetRequest struct {
	Booking  string                   `json:"booking"`
	Shipment *bookingRequest          `json:"shipment"`
	Choices  map[string]choiceRequest `json:"choices"`
}

func (s *Server) handleSheet(w http.ResponseWriter, r *http.Request) {
	var in sheetRequest
	if !decode(w, r, &in) {
		return
	}
	choices, err := parseChoices(in.Choices)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := cargo.CheckChoices(choices); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	st, h := s.replayed()
	var input cargo.SheetInput
	var saved *cargo.SavedQuote
	switch {
	case in.Booking != "":
		sh, ok := st.Shipment(in.Booking)
		if !ok {
			writeError(w, http.StatusNotFound, fmt.Errorf("booking %q is not on the book", in.Booking))
			return
		}
		input, saved = sh.Input(choices), sh.Quote
	case in.Shipment != nil:
		b, err := in.Shipment.parse()
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		input = cargo.SheetInput{Line: b.Line, From: b.From, To: b.To, Class: b.Class, Count: b.Count, WeightG: b.WeightG, VolumeL: b.VolumeL,
			ETD: strings.TrimSpace(b.ETD), ETA: strings.TrimSpace(b.ETA), Choices: choices}
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("choose a booking, or describe the shipment"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sheet": st.ComputeSheet(input), "saved": saved, "health": h})
}

type entryRequest struct {
	Kind     string                   `json:"kind"`
	On       string                   `json:"on"`
	Ref      string                   `json:"ref"`
	Name     string                   `json:"name"`
	Rate     *rateRequest             `json:"rate"`
	Booking  *bookingRequest          `json:"booking"`
	Voyage   *cargo.Voyage            `json:"voyage"`
	Choices  map[string]choiceRequest `json:"choices"`
	BL       string                   `json:"bl"`
	Time     string                   `json:"time"`
	Receiver string                   `json:"receiver"`
	Note     string                   `json:"note"`
}

func (in entryRequest) toEntry() (cargo.Entry, error) {
	e := cargo.Entry{Kind: strings.TrimSpace(in.Kind), On: strings.TrimSpace(in.On), Ref: strings.TrimSpace(in.Ref), Voyage: in.Voyage,
		BL: in.BL, Time: strings.TrimSpace(in.Time), Receiver: in.Receiver, Note: strings.TrimSpace(in.Note)}
	if e.Kind == cargo.KindLine || e.Kind == cargo.KindPort {
		e.Named = &cargo.Named{Name: in.Name}
	}
	var err error
	if in.Rate != nil {
		if e.Rate, err = in.Rate.parse(); err != nil {
			return e, err
		}
	}
	if in.Booking != nil {
		if e.Booking, err = in.Booking.parse(); err != nil {
			return e, err
		}
	}
	if e.Choices, err = parseChoices(in.Choices); err != nil {
		return e, err
	}
	return e, nil
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in entryRequest
	if !decode(w, r, &in) {
		return
	}
	e, err := in.toEntry()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.store.Append(e, s.now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
