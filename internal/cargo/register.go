package cargo

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"
)

// Manila is Philippine Standard Time. The Philippines keeps no daylight
// saving, so a fixed offset is exact and needs no time-zone database.
var Manila = time.FixedZone("PHT", 8*60*60)

const (
	dateLayout     = "2006-01-02"
	dateTimeLayout = "2006-01-02T15:04"
)

// Log is the whole book: the entries, in the order they were written. It is
// the only thing saved to disk.
type Log struct {
	Entries []Entry `json:"entries"`
}

// Status of a shipment, derived from the log.
const (
	StatusBooked    = "booked"    // space booked, cargo not yet at the pier
	StatusReceived  = "received"  // at the pier or the line's warehouse
	StatusSailed    = "sailed"    // on board, at sea
	StatusArrived   = "arrived"   // discharged, waiting for the consignee
	StatusPickedUp  = "pickedup"  // the consignee has it
	StatusCancelled = "cancelled" // called off
)

// RateState is a rate-card row as the log now says it stands.
type RateState struct {
	Rate
	EnteredOn     string `json:"enteredOn"`
	Supersedes    string `json:"supersedes"`    // the row this one corrects
	SupersededBy  string `json:"supersededBy"`  // the row that corrects this one
	FixNote       string `json:"fixNote"`       // why it was corrected
	WithdrawnFrom string `json:"withdrawnFrom"` // the date from which it no longer applies
	WithdrawNote  string `json:"withdrawNote"`
	ConfirmedOn   string `json:"confirmedOn"`
	ConfirmNote   string `json:"confirmNote"`
}

// History is one visible event in a shipment's life.
type History struct {
	Seq  int    `json:"seq"`
	Kind string `json:"kind"`
	On   string `json:"on"`
	Text string `json:"text"`
}

// SavedQuote is a cost sheet as it was saved against a booking.
type SavedQuote struct {
	Seq     int               `json:"seq"`
	On      string            `json:"on"`
	Choices map[string]Choice `json:"choices"`
	Sheet   Sheet             `json:"sheet"`
}

// Shipment is one booking as the log now says it stands.
type Shipment struct {
	ID           string      `json:"id"`
	Booking      Booking     `json:"booking"`
	Original     Booking     `json:"original"`
	BookedOn     string      `json:"bookedOn"`
	RecordedAt   string      `json:"recordedAt"`
	Status       string      `json:"status"`
	BL           string      `json:"bl"`
	ReceivedOn   string      `json:"receivedOn"`
	ReceivedAt   string      `json:"receivedAt"` // date and time, Philippine time
	ReceivedLate bool        `json:"receivedLate"`
	SailedOn     string      `json:"sailedOn"`
	ArrivedOn    string      `json:"arrivedOn"`
	PickedUpOn   string      `json:"pickedUpOn"`
	Receiver     string      `json:"receiver"`
	CancelledOn  string      `json:"cancelledOn"`
	Corrected    bool        `json:"corrected"`
	Rolled       int         `json:"rolled"`
	History      []History   `json:"history"`
	Quote        *SavedQuote `json:"quote"`
	lastOn       string
}

// Input is what a shipment's cost sheet is computed from.
func (s *Shipment) Input(choices map[string]Choice) SheetInput {
	b := s.Booking
	return SheetInput{Line: b.Line, From: b.From, To: b.To, Class: b.Class, Count: b.Count, WeightG: b.WeightG, VolumeL: b.VolumeL,
		ETD: b.ETD, ETA: b.ETA, Choices: choices}
}

// State is the book replayed.
type State struct {
	Lines     []Named
	Ports     []Named
	Rates     []*RateState
	Shipments []*Shipment
	rates     map[string]*RateState
	ships     map[string]*Shipment
}

func newState() *State {
	return &State{rates: map[string]*RateState{}, ships: map[string]*Shipment{}}
}

// Line returns a shipping line by ID.
func (st *State) Line(id string) (Named, bool) { return find(st.Lines, id) }

// Port returns a port by ID.
func (st *State) Port(id string) (Named, bool) { return find(st.Ports, id) }

// RateByID returns a rate-card row by ID.
func (st *State) RateByID(id string) (*RateState, bool) { r, ok := st.rates[id]; return r, ok }

// Shipment returns a booking by ID.
func (st *State) Shipment(id string) (*Shipment, bool) { s, ok := st.ships[id]; return s, ok }

func find(list []Named, id string) (Named, bool) {
	for _, n := range list {
		if n.ID == id {
			return n, true
		}
	}
	return Named{}, false
}

// Replay applies every entry in the order it was written, checking each one
// against the rules again. A log edited into something the rules would never
// have accepted fails here, at the entry that breaks them.
func (l *Log) Replay() (*State, error) {
	st := newState()
	for i := range l.Entries {
		if err := st.apply(&l.Entries[i]); err != nil {
			return st, fmt.Errorf("entry %d (%s): %w", i+1, l.Entries[i].Kind, err)
		}
	}
	return st, nil
}

// Append checks a new entry against the book as it stands and the time now,
// and only then adds it, numbered, timestamped and chained. On error the log
// is unchanged.
func (l *Log) Append(in Entry, now time.Time) (Entry, error) {
	if check := VerifyChain(l.Entries); !check.OK {
		return Entry{}, fmt.Errorf("the book fails its integrity check (%s); nothing more can be added until the file is restored from a backup", check.Reason)
	}
	st, err := l.Replay()
	if err != nil {
		return Entry{}, fmt.Errorf("the book does not replay cleanly (%v); nothing more can be added until the file is restored from a backup", err)
	}
	now = now.In(Manila)
	today := now.Format(dateLayout)
	e := in
	// The entry owns its parts: nothing the caller keeps a pointer to can change it afterwards.
	e.Named, e.Rate, e.Booking, e.Voyage = clone(in.Named), clone(in.Rate), clone(in.Booking), clone(in.Voyage)
	e.Choices = maps.Clone(in.Choices)
	if e.Kind == KindWithdraw {
		// A line may announce today that a rate stops at the end of the month.
		if _, err := parseDate(e.On, "withdrawal date"); err != nil {
			return Entry{}, err
		}
	} else if err := checkPast(e.On, today); err != nil {
		return Entry{}, err
	}
	if e.Kind == KindReceived && e.On == today && clockRE.MatchString(e.Time) && e.Time > now.Format("15:04") {
		return Entry{}, fmt.Errorf("time %s today is later than now (%s, Philippine time)", e.Time, now.Format("15:04"))
	}
	e.V = EntryVersion
	e.Seq = len(l.Entries) + 1
	e.RecordedAt = now.Format(time.RFC3339)
	e.Prev = ""
	if n := len(l.Entries); n > 0 {
		e.Prev = l.Entries[n-1].Hash
	}
	e.Hash = ""
	e.Sheet = nil
	// Numbers are allocated here, never typed, so they cannot collide.
	switch e.Kind {
	case KindLine:
		if e.Named != nil {
			e.Named.ID = fmt.Sprintf("L%d", len(st.Lines)+1)
		}
	case KindPort:
		if e.Named != nil {
			e.Named.ID = fmt.Sprintf("P%d", len(st.Ports)+1)
		}
	case KindRate, KindRateFix:
		if e.Rate != nil {
			e.Rate.ID = fmt.Sprintf("R%04d", len(st.Rates)+1)
		}
	case KindBook:
		e.Ref = fmt.Sprintf("B%04d", len(st.Shipments)+1)
	case KindQuote:
		// The sheet is the tool's own arithmetic, never what a client sends.
		if s, ok := st.Shipment(e.Ref); ok {
			if err := CheckChoices(e.Choices); err != nil {
				return Entry{}, err
			}
			sheet := st.ComputeSheet(s.Input(e.Choices))
			e.Sheet = &sheet
		}
	}
	if err := st.apply(&e); err != nil {
		return Entry{}, err
	}
	hash, err := hashOf(e)
	if err != nil {
		return Entry{}, err
	}
	e.Hash = hash
	l.Entries = append(l.Entries, e)
	return e, nil
}

func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}

func parseDate(s, what string) (time.Time, error) {
	t, err := time.ParseInLocation(dateLayout, strings.TrimSpace(s), Manila)
	if err != nil {
		return t, fmt.Errorf("%s %q is not a date (YYYY-MM-DD)", what, s)
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return t, fmt.Errorf("%s %s is outside the years this tool keeps", what, s)
	}
	return t, nil
}

func checkPast(on, today string) error {
	if _, err := parseDate(on, "date"); err != nil {
		return err
	}
	if on > today {
		return fmt.Errorf("date %s is after today, %s: record an event once it has happened", on, today)
	}
	return nil
}

var (
	clockRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	maxText = 200
)

func needText(s, what string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%s is required", what)
	}
	if len(s) > maxText {
		return "", fmt.Errorf("%s is longer than %d characters", what, maxText)
	}
	return s, nil
}

func optText(s, what string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > maxText {
		return "", fmt.Errorf("%s is longer than %d characters", what, maxText)
	}
	return s, nil
}

// CheckChoices refuses a cost-sheet choice that would hide a charge without saying why.
func CheckChoices(ch map[string]Choice) error {
	for k, c := range ch {
		if !knownKey(k) {
			return fmt.Errorf("%q is not a line of the cost sheet", k)
		}
		switch c.How {
		case "", "card":
			if c.AmountC != 0 {
				return fmt.Errorf("%s: an amount is given but the line is set to come from the card", LineLabel(k))
			}
		case "amount":
			if c.AmountC <= 0 {
				return fmt.Errorf("%s: a one-off amount must be more than zero; if nothing is charged, mark it not charged", LineLabel(k))
			}
			if strings.TrimSpace(c.Note) == "" {
				return fmt.Errorf("%s: say who quoted the one-off amount", LineLabel(k))
			}
		case "none":
			if strings.TrimSpace(c.Note) == "" {
				return fmt.Errorf("%s: say why it is not charged on this shipment", LineLabel(k))
			}
		default:
			return fmt.Errorf("%s: %q is not a way to price a line", LineLabel(k), c.How)
		}
		if len(c.Note) > maxText {
			return fmt.Errorf("%s: the note is longer than %d characters", LineLabel(k), maxText)
		}
	}
	return nil
}

// ---------- applying entries ----------

func (st *State) apply(e *Entry) error {
	switch e.Kind {
	case KindLine, KindPort:
		return st.applyNamed(e)
	case KindRate, KindRateFix:
		return st.applyRate(e)
	case KindConfirm, KindWithdraw:
		return st.applyRateNote(e)
	case KindBook:
		return st.applyBook(e)
	}
	s, ok := st.ships[e.Ref]
	if !ok {
		return fmt.Errorf("booking %q is not on the book", e.Ref)
	}
	if e.On < s.lastOn {
		return fmt.Errorf("%s is dated %s, before the last thing recorded on %s (%s)", e.Kind, e.On, s.ID, s.lastOn)
	}
	var err error
	switch e.Kind {
	case KindCorrect:
		err = st.applyCorrect(e, s)
	case KindQuote:
		err = st.applyQuote(e, s)
	case KindBL:
		err = st.applyBL(e, s)
	case KindReceived, KindRoll, KindSailed, KindArrived, KindPickedUp, KindCancel:
		err = st.applyMove(e, s)
	default:
		err = fmt.Errorf("%q is not a kind of entry this tool knows", e.Kind)
	}
	if err == nil {
		s.lastOn = e.On
	}
	return err
}

func (st *State) applyNamed(e *Entry) error {
	if e.Named == nil {
		return errors.New("a name is required")
	}
	name, err := needText(e.Named.Name, "the name")
	if err != nil {
		return err
	}
	list, word, prefix := &st.Lines, "shipping line", "L"
	if e.Kind == KindPort {
		list, word, prefix = &st.Ports, "port", "P"
	}
	if want := fmt.Sprintf("%s%d", prefix, len(*list)+1); e.Named.ID != want {
		return fmt.Errorf("%s number %q is out of sequence (expected %s)", word, e.Named.ID, want)
	}
	if NormKey(name) == "" {
		return fmt.Errorf("the %s name needs a letter or a digit", word)
	}
	for _, n := range *list {
		if NormKey(n.Name) == NormKey(name) {
			return fmt.Errorf("%q is already on the book as %s %q: case, spaces and punctuation do not make a different %s", name, n.ID, n.Name, word)
		}
	}
	e.Named.Name = name
	*list = append(*list, *e.Named)
	return nil
}

func (st *State) applyRate(e *Entry) error {
	r := e.Rate
	if r == nil {
		return errors.New("the rate is missing")
	}
	if want := fmt.Sprintf("R%04d", len(st.Rates)+1); r.ID != want {
		return fmt.Errorf("rate number %q is out of sequence (expected %s)", r.ID, want)
	}
	if err := st.checkRate(r); err != nil {
		return err
	}
	rs := &RateState{Rate: *r, EnteredOn: e.On}
	if e.Kind == KindRateFix {
		old, ok := st.rates[e.Ref]
		if !ok {
			return fmt.Errorf("rate %q is not on the card", e.Ref)
		}
		if old.SupersededBy != "" {
			return fmt.Errorf("rate %s was already corrected by %s: correct that one instead", old.ID, old.SupersededBy)
		}
		if old.WithdrawnFrom != "" {
			return fmt.Errorf("rate %s is withdrawn from %s: add a new rate instead of correcting it", old.ID, old.WithdrawnFrom)
		}
		if old.Charge != r.Charge {
			return fmt.Errorf("a correction keeps the charge (%s); to price a different charge add a new rate", old.Charge)
		}
		note, err := needText(e.Note, "what was wrong with the rate")
		if err != nil {
			return err
		}
		old.SupersededBy, rs.Supersedes, rs.FixNote = r.ID, old.ID, note
	} else if e.Ref != "" {
		return errors.New("a new rate does not act on another one: use a correction")
	}
	st.Rates = append(st.Rates, rs)
	st.rates[r.ID] = rs
	return nil
}

func (st *State) checkRate(r *Rate) error {
	switch r.Charge {
	case ChargeFreight:
		if _, ok := st.Line(r.Line); !ok {
			return errors.New("a freight rate needs a shipping line from the book")
		}
		if _, ok := st.Port(r.From); !ok {
			return errors.New("a freight rate needs a port of loading from the book")
		}
		if _, ok := st.Port(r.To); !ok {
			return errors.New("a freight rate needs a port of discharge from the book")
		}
		if r.From == r.To {
			return errors.New("the ports of loading and discharge are the same")
		}
		if r.Port != "" {
			return errors.New("a freight rate is for a route, not one port")
		}
	case ChargeArrastre, ChargeWharfage, ChargeStevedoring, ChargeTrucking:
		if _, ok := st.Port(r.Port); !ok {
			return fmt.Errorf("a %s rate needs a port from the book", r.Charge)
		}
		if r.Line != "" || r.From != "" || r.To != "" {
			return fmt.Errorf("a %s rate belongs to a port, not a line or route", r.Charge)
		}
	default:
		return fmt.Errorf("%q is not a charge this tool prices", r.Charge)
	}
	switch r.Basis {
	case BasisUnit, BasisKg, BasisCbm, BasisRT, BasisShipment:
	default:
		return fmt.Errorf("%q is not a basis this tool knows", r.Basis)
	}
	switch r.VAT {
	case VATIncluded, VATExcluded, VATUnknown:
	default:
		return errors.New("say whether VAT is included, excluded or not stated")
	}
	var err error
	if r.Class, err = needText(r.Class, "the cargo class"); err != nil {
		return err
	}
	if NormKey(r.Class) == "" {
		return errors.New("the cargo class needs a letter or a digit")
	}
	if r.Source, err = needText(r.Source, "where the figure came from"); err != nil {
		return err
	}
	if r.RateC <= 0 {
		return errors.New("a rate must be more than zero; if a charge is not made, mark it not charged on the cost sheet")
	}
	if r.MinC < 0 {
		return errors.New("a minimum charge cannot be negative")
	}
	if _, err := parseDate(r.Effective, "effective date"); err != nil {
		return err
	}
	return nil
}

func (st *State) applyRateNote(e *Entry) error {
	r, ok := st.rates[e.Ref]
	if !ok {
		return fmt.Errorf("rate %q is not on the card", e.Ref)
	}
	if r.SupersededBy != "" {
		return fmt.Errorf("rate %s was corrected by %s: act on that one instead", r.ID, r.SupersededBy)
	}
	if r.WithdrawnFrom != "" {
		return fmt.Errorf("rate %s is already withdrawn from %s", r.ID, r.WithdrawnFrom)
	}
	if e.Kind == KindConfirm {
		if r.Checked {
			return fmt.Errorf("rate %s is already marked checked", r.ID)
		}
		note, err := needText(e.Note, "what you checked it against (the line's or port's own tariff and its date)")
		if err != nil {
			return err
		}
		r.Checked, r.ConfirmedOn, r.ConfirmNote = true, e.On, note
		return nil
	}
	if _, err := parseDate(e.On, "withdrawal date"); err != nil {
		return err
	}
	if e.On < r.Effective {
		return fmt.Errorf("rate %s starts on %s; a withdrawal cannot come before it. If it was typed in error, correct it", r.ID, r.Effective)
	}
	note, err := needText(e.Note, "why the rate stops")
	if err != nil {
		return err
	}
	r.WithdrawnFrom, r.WithdrawNote = e.On, note
	return nil
}

func (st *State) checkBooking(b *Booking) error {
	if _, ok := st.Line(b.Line); !ok {
		return errors.New("choose the shipping line from the book")
	}
	if _, ok := st.Port(b.From); !ok {
		return errors.New("choose the port of loading from the book")
	}
	if _, ok := st.Port(b.To); !ok {
		return errors.New("choose the port of discharge from the book")
	}
	if b.From == b.To {
		return errors.New("the ports of loading and discharge are the same")
	}
	var err error
	if b.Vessel, err = needText(b.Vessel, "the vessel"); err != nil {
		return err
	}
	if b.Voyage, err = optText(b.Voyage, "the voyage number"); err != nil {
		return err
	}
	if err := checkVoyageDates(b.Cutoff, b.ETD, b.ETA); err != nil {
		return err
	}
	if b.Shipper, err = needText(b.Shipper, "the shipper"); err != nil {
		return err
	}
	if b.Consignee, err = needText(b.Consignee, "the consignee"); err != nil {
		return err
	}
	if b.Goods, err = optText(b.Goods, "the description of goods"); err != nil {
		return err
	}
	if b.Class, err = needText(b.Class, "the cargo class"); err != nil {
		return err
	}
	if b.Count < 1 || b.Count > 100000 {
		return errors.New("the count of pieces must be between 1 and 100,000")
	}
	if b.WeightG < 0 || b.VolumeL < 0 {
		return errors.New("weight and volume cannot be negative")
	}
	return nil
}

func checkVoyageDates(cutoff, etd, eta string) error {
	c, err := time.ParseInLocation(dateTimeLayout, strings.TrimSpace(cutoff), Manila)
	if err != nil {
		return fmt.Errorf("cutoff %q is not a date and time (YYYY-MM-DDTHH:MM)", cutoff)
	}
	d, err := parseDate(etd, "sailing date (ETD)")
	if err != nil {
		return err
	}
	a, err := parseDate(eta, "arrival date (ETA)")
	if err != nil {
		return err
	}
	if c.Format(dateLayout) > d.Format(dateLayout) {
		return fmt.Errorf("the cutoff %s is after the sailing date %s", cutoff, etd)
	}
	if a.Before(d) {
		return fmt.Errorf("the arrival date %s is before the sailing date %s", eta, etd)
	}
	return nil
}

func (st *State) applyBook(e *Entry) error {
	if e.Booking == nil {
		return errors.New("the booking is missing")
	}
	if want := fmt.Sprintf("B%04d", len(st.Shipments)+1); e.Ref != want {
		return fmt.Errorf("booking number %q is out of sequence (expected %s)", e.Ref, want)
	}
	b := e.Booking
	if err := st.checkBooking(b); err != nil {
		return err
	}
	s := &Shipment{ID: e.Ref, Booking: *b, Original: *b, BookedOn: e.On, RecordedAt: e.RecordedAt, Status: StatusBooked,
		History: []History{}, lastOn: e.On}
	s.History = append(s.History, History{Seq: e.Seq, Kind: e.Kind, On: e.On, Text: "Booked on " + st.voyageText(b.Vessel, b.Voyage, b.Cutoff)})
	st.Shipments = append(st.Shipments, s)
	st.ships[s.ID] = s
	return nil
}

func (st *State) voyageText(vessel, voyage, cutoff string) string {
	t := vessel
	if voyage != "" {
		t += " voyage " + voyage
	}
	return t + ", cutoff " + strings.Replace(cutoff, "T", " ", 1)
}

func (st *State) applyCorrect(e *Entry, s *Shipment) error {
	if s.Status == StatusCancelled || s.Status == StatusPickedUp {
		return fmt.Errorf("%s is %s; it cannot be corrected now", s.ID, s.Status)
	}
	if e.Booking == nil {
		return errors.New("the corrected particulars are missing")
	}
	n, cur := *e.Booking, s.Booking
	if n.Line != cur.Line || n.From != cur.From || n.To != cur.To {
		return errors.New("a correction cannot change the line or the route: cancel and book again")
	}
	if n.Vessel != cur.Vessel || n.Voyage != cur.Voyage || n.Cutoff != cur.Cutoff || n.ETD != cur.ETD || n.ETA != cur.ETA {
		return errors.New("a correction cannot change the voyage: record a roll-over instead")
	}
	if err := st.checkBooking(&n); err != nil {
		return err
	}
	note, err := needText(e.Note, "what was wrong")
	if err != nil {
		return err
	}
	var changed []string
	add := func(name, was, now string) {
		if was != now {
			changed = append(changed, fmt.Sprintf("%s %q → %q", name, was, now))
		}
	}
	add("shipper", cur.Shipper, n.Shipper)
	add("consignee", cur.Consignee, n.Consignee)
	add("goods", cur.Goods, n.Goods)
	add("cargo class", cur.Class, n.Class)
	add("pieces", fmt.Sprint(cur.Count), fmt.Sprint(n.Count))
	add("weight", FormatKg(cur.WeightG), FormatKg(n.WeightG))
	add("volume", FormatCbm(cur.VolumeL), FormatCbm(n.VolumeL))
	if len(changed) == 0 {
		return errors.New("nothing is different from the booking as it stands")
	}
	s.Booking, s.Corrected = n, true
	s.History = append(s.History, History{Seq: e.Seq, Kind: e.Kind, On: e.On, Text: "Corrected: " + strings.Join(changed, "; ") + ". Reason: " + note})
	return nil
}

func (st *State) applyQuote(e *Entry, s *Shipment) error {
	if s.Status == StatusCancelled {
		return fmt.Errorf("%s is cancelled", s.ID)
	}
	if e.Sheet == nil {
		return errors.New("the saved cost sheet is missing")
	}
	if err := CheckChoices(e.Choices); err != nil {
		return err
	}
	s.Quote = &SavedQuote{Seq: e.Seq, On: e.On, Choices: e.Choices, Sheet: *e.Sheet}
	state := "complete"
	if !e.Sheet.Complete {
		state = "INCOMPLETE"
	} else if e.Sheet.Draft {
		state = "DRAFT, uses unchecked rates"
	}
	s.History = append(s.History, History{Seq: e.Seq, Kind: e.Kind, On: e.On, Text: fmt.Sprintf("Cost sheet saved: %s (%s)", FormatPesos(e.Sheet.TotalC), state)})
	return nil
}

func (st *State) applyBL(e *Entry, s *Shipment) error {
	if s.Status == StatusCancelled {
		return fmt.Errorf("%s is cancelled", s.ID)
	}
	bl, err := needText(e.BL, "the bill of lading number")
	if err != nil {
		return err
	}
	if NormKey(bl) == "" {
		return errors.New("the bill of lading number needs a letter or a digit")
	}
	for _, o := range st.Shipments {
		if o.ID != s.ID && o.Booking.Line == s.Booking.Line && o.BL != "" && NormKey(o.BL) == NormKey(bl) {
			return fmt.Errorf("BL %q is already on %s as %q: one bill of lading, one shipment", bl, o.ID, o.BL)
		}
	}
	text := "BL number " + bl
	if s.BL != "" {
		if NormKey(s.BL) == NormKey(bl) {
			return fmt.Errorf("%s already carries BL %q", s.ID, s.BL)
		}
		note, err := needText(e.Note, "why the BL number changes")
		if err != nil {
			return err
		}
		text = fmt.Sprintf("BL number corrected from %s to %s. Reason: %s", s.BL, bl, note)
	}
	s.BL = bl
	s.History = append(s.History, History{Seq: e.Seq, Kind: e.Kind, On: e.On, Text: text})
	return nil
}

func (st *State) applyMove(e *Entry, s *Shipment) error {
	need := map[string][]string{
		KindReceived: {StatusBooked},
		KindRoll:     {StatusBooked, StatusReceived},
		KindSailed:   {StatusReceived},
		KindArrived:  {StatusSailed},
		KindPickedUp: {StatusArrived},
		KindCancel:   {StatusBooked, StatusReceived},
	}[e.Kind]
	allowed := false
	for _, x := range need {
		allowed = allowed || s.Status == x
	}
	if !allowed {
		return fmt.Errorf("%s is %s; %s is not the next step (it needs %s)", s.ID, s.Status, e.Kind, strings.Join(need, " or "))
	}
	h := History{Seq: e.Seq, Kind: e.Kind, On: e.On}
	switch e.Kind {
	case KindReceived:
		if !clockRE.MatchString(e.Time) {
			return fmt.Errorf("time %q is not a time (HH:MM, Philippine time)", e.Time)
		}
		s.Status, s.ReceivedOn, s.ReceivedAt = StatusReceived, e.On, e.On+"T"+e.Time
		s.ReceivedLate = s.ReceivedAt > s.Booking.Cutoff
		h.Text = "Received at the pier " + e.On + " " + e.Time
		if s.ReceivedLate {
			h.Text += ", after the cutoff " + strings.Replace(s.Booking.Cutoff, "T", " ", 1)
		}
	case KindRoll:
		v := e.Voyage
		if v == nil {
			return errors.New("the new voyage is missing")
		}
		var err error
		if v.Vessel, err = needText(v.Vessel, "the vessel"); err != nil {
			return err
		}
		if v.Voyage, err = optText(v.Voyage, "the voyage number"); err != nil {
			return err
		}
		if err := checkVoyageDates(v.Cutoff, v.ETD, v.ETA); err != nil {
			return err
		}
		b := s.Booking
		if v.Vessel == b.Vessel && v.Voyage == b.Voyage && v.Cutoff == b.Cutoff && v.ETD == b.ETD && v.ETA == b.ETA {
			return errors.New("the new voyage is the same as the current one")
		}
		note, err := needText(e.Note, "why it was moved")
		if err != nil {
			return err
		}
		h.Text = fmt.Sprintf("Moved from %s to %s. Reason: %s", st.voyageText(b.Vessel, b.Voyage, b.Cutoff), st.voyageText(v.Vessel, v.Voyage, v.Cutoff), note)
		s.Booking.Vessel, s.Booking.Voyage, s.Booking.Cutoff, s.Booking.ETD, s.Booking.ETA = v.Vessel, v.Voyage, v.Cutoff, v.ETD, v.ETA
		s.Rolled++
		if s.Status == StatusReceived {
			// Lateness is judged against the voyage the cargo now waits for.
			s.ReceivedLate = s.ReceivedAt > s.Booking.Cutoff
		}
	case KindSailed:
		s.Status, s.SailedOn, h.Text = StatusSailed, e.On, "Sailed "+e.On
	case KindArrived:
		s.Status, s.ArrivedOn, h.Text = StatusArrived, e.On, "Arrived, ready for the consignee, "+e.On
	case KindPickedUp:
		who, err := needText(e.Receiver, "who took the cargo")
		if err != nil {
			return err
		}
		s.Status, s.PickedUpOn, s.Receiver, h.Text = StatusPickedUp, e.On, who, "Picked up by "+who+" on "+e.On
	case KindCancel:
		note, err := needText(e.Note, "why it was cancelled")
		if err != nil {
			return err
		}
		s.Status, s.CancelledOn, h.Text = StatusCancelled, e.On, "Cancelled. Reason: "+note
	}
	if e.Note != "" && e.Kind != KindRoll && e.Kind != KindCancel {
		h.Text += ". Note: " + strings.TrimSpace(e.Note)
	}
	s.History = append(s.History, h)
	return nil
}

// QuotesUsing lists the bookings whose saved cost sheet used a rate, so a
// correction or withdrawal names them before it is saved.
func (st *State) QuotesUsing(rateID string) []string {
	var out []string
	for _, s := range st.Shipments {
		if s.Quote == nil || s.Status == StatusCancelled {
			continue
		}
		for _, c := range s.Quote.Sheet.Components {
			if c.RateID == rateID && c.How == "card" {
				out = append(out, s.ID)
				break
			}
		}
	}
	return out
}
