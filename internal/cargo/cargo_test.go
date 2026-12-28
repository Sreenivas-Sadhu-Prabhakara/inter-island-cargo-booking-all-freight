package cargo

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// now is a fixed moment, 10:00 on 20 December 2026 in Manila.
var now = time.Date(2026, 12, 20, 10, 0, 0, 0, Manila)

type book struct {
	t *testing.T
	l *Log
}

func newBook(t *testing.T) *book {
	b := &book{t: t, l: &Log{}}
	b.add(Entry{Kind: KindLine, On: "2026-12-01", Named: &Named{Name: "Example Lines"}})
	b.add(Entry{Kind: KindPort, On: "2026-12-01", Named: &Named{Name: "Manila North Port"}})
	b.add(Entry{Kind: KindPort, On: "2026-12-01", Named: &Named{Name: "Cebu"}})
	return b
}

func (b *book) add(e Entry) Entry {
	b.t.Helper()
	out, err := b.l.Append(e, now)
	if err != nil {
		b.t.Fatalf("append %s: %v", e.Kind, err)
	}
	return out
}

func (b *book) refuse(e Entry, want string) {
	b.t.Helper()
	n := len(b.l.Entries)
	_, err := b.l.Append(e, now)
	if err == nil || !strings.Contains(err.Error(), want) {
		b.t.Fatalf("append %s: got %v, want an error containing %q", e.Kind, err, want)
	}
	if len(b.l.Entries) != n {
		b.t.Fatal("a refused entry changed the log")
	}
}

func (b *book) state() *State {
	b.t.Helper()
	st, err := b.l.Replay()
	if err != nil {
		b.t.Fatal(err)
	}
	return st
}

func portRate(charge, port, class, basis string, rateC int64, eff string, checked bool) *Rate {
	return &Rate{Charge: charge, Port: port, Class: class, Basis: basis, RateC: rateC, Effective: eff, Source: "test", Checked: checked, VAT: VATIncluded}
}

func freightRate(class, basis string, rateC int64, eff string) *Rate {
	return &Rate{Charge: ChargeFreight, Line: "L1", From: "P1", To: "P2", Class: class, Basis: basis, RateC: rateC, Effective: eff,
		Source: "line's quote", Checked: true, VAT: VATIncluded}
}

// fullCard prices all nine lines for "20ft loaded" between P1 and P2.
func (b *book) fullCard() {
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("20ft loaded", BasisUnit, 25_000_00, "2026-01-01")})
	for _, p := range []string{"P1", "P2"} {
		b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeArrastre, p, "20ft loaded", BasisUnit, 1_758_00, "2026-07-01", true)})
		b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeWharfage, p, "20ft loaded", BasisUnit, 500_00, "2026-01-01", true)})
		b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeStevedoring, p, "20ft loaded", BasisUnit, 573_00, "2026-07-01", true)})
		b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeTrucking, p, "20ft loaded", BasisShipment, 8_000_00, "2026-01-01", true)})
	}
}

func input(class string, count int, etd, eta string) SheetInput {
	return SheetInput{Line: "L1", From: "P1", To: "P2", Class: class, Count: count, ETD: etd, ETA: eta}
}

func comp(t *testing.T, sh Sheet, key string) Component {
	t.Helper()
	for _, c := range sh.Components {
		if c.Key == key {
			return c
		}
	}
	t.Fatalf("no line %s", key)
	return Component{}
}

// ---- 1. A charge left off must never read as zero ----

func TestFullSheetAddsAllNineLines(t *testing.T) {
	b := newBook(t)
	b.fullCard()
	sh := b.state().ComputeSheet(input("20FT-Loaded", 2, "2026-12-22", "2026-12-24"))
	// By hand: freight 2 × 25,000 = 50,000; each end 2 × 1,758 + 2 × 500 + 2 × 573 + 8,000 = 13,662; total 77,324.
	if !sh.Complete || sh.Draft || sh.TotalC != 77_324_00 || sh.PerPieceC != 38_662_00 {
		t.Fatalf("got complete=%v draft=%v total=%s per piece=%s, missing %v", sh.Complete, sh.Draft, FormatPesos(sh.TotalC), FormatPesos(sh.PerPieceC), sh.Missing)
	}
}

func TestMissingChargeMakesTheSheetIncomplete(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("pallet", BasisUnit, 3_000_00, "2026-01-01")})
	sh := b.state().ComputeSheet(input("pallet", 1, "2026-12-22", "2026-12-24"))
	if sh.Complete || sh.TotalC != 3_000_00 || len(sh.Missing) != 8 || sh.PerPieceC != 0 {
		t.Fatalf("got complete=%v total=%d missing=%v per piece=%d", sh.Complete, sh.TotalC, sh.Missing, sh.PerPieceC)
	}
	if c := comp(t, sh, "destination-wharfage"); c.How != "missing" || !strings.Contains(c.Problem, "no wharfage at Cebu rate") {
		t.Fatalf("destination wharfage: %+v", c)
	}
	// Marking every other line not charged, with a reason, completes it.
	ch := map[string]Choice{}
	for _, k := range SheetKeys()[1:] {
		ch[k] = Choice{How: "none", Note: "door-to-door rate includes it"}
	}
	in := input("pallet", 1, "2026-12-22", "2026-12-24")
	in.Choices = ch
	if sh := b.state().ComputeSheet(in); !sh.Complete || sh.TotalC != 3_000_00 {
		t.Fatalf("with exclusions: %+v", sh)
	}
	if err := CheckChoices(map[string]Choice{"origin-wharfage": {How: "none"}}); err == nil {
		t.Fatal("a line marked not charged with no reason was accepted")
	}
	if err := CheckChoices(map[string]Choice{"origin-trucking": {How: "amount", AmountC: 0, Note: "x"}}); err == nil {
		t.Fatal("a zero one-off amount was accepted")
	}
	if err := CheckChoices(map[string]Choice{"customs": {How: "none", Note: "x"}}); err == nil {
		t.Fatal("an unknown line was accepted")
	}
}

func TestZeroRateRefused(t *testing.T) {
	b := newBook(t)
	b.refuse(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeWharfage, "P1", "box", BasisUnit, 0, "2026-01-01", false)}, "more than zero")
}

// ---- 2. A rate is read at the right date, and an unchecked one stamps DRAFT ----

func TestRateReadAtItsEffectiveDateAndEnd(t *testing.T) {
	b := newBook(t)
	// Destination arrastre goes up on 1 July; the old rate is still on the card.
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeArrastre, "P2", "box", BasisUnit, 100_00, "2026-01-01", true)})
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeArrastre, "P2", "box", BasisUnit, 120_00, "2026-07-01", true)})
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeArrastre, "P1", "box", BasisUnit, 90_00, "2026-07-01", false)})
	st := b.state()
	// Sails 30 June, arrives 2 July: the destination is charged at the new rate, the origin has no rate yet.
	sh := st.ComputeSheet(input("box", 1, "2026-06-30", "2026-07-02"))
	if c := comp(t, sh, "destination-arrastre"); c.AmountC != 120_00 || c.RateID != "R0002" || c.On != "2026-07-02" {
		t.Fatalf("destination arrastre: %+v", c)
	}
	if c := comp(t, sh, "origin-arrastre"); c.How != "missing" || !strings.Contains(c.Problem, "R0003 from 2026-07-01, which starts after this date") {
		t.Fatalf("origin arrastre: %+v", c)
	}
	sh = st.ComputeSheet(input("box", 1, "2026-06-28", "2026-06-30"))
	if c := comp(t, sh, "destination-arrastre"); c.AmountC != 100_00 {
		t.Fatalf("before the step: %+v", c)
	}
	sh = st.ComputeSheet(input("box", 1, "2026-07-10", "2026-07-12"))
	if c := comp(t, sh, "origin-arrastre"); c.How != "card" || c.Checked || !sh.Draft {
		t.Fatalf("an unchecked rate must stamp the sheet DRAFT: %+v draft=%v", c, sh.Draft)
	}
	b.refuse(Entry{Kind: KindConfirm, On: "2026-12-02", Ref: "R0003"}, "what you checked it against")
	b.add(Entry{Kind: KindConfirm, On: "2026-12-02", Ref: "R0003", Note: "port's posted tariff, Dec 2026"})
	if sh := b.state().ComputeSheet(input("box", 1, "2026-07-10", "2026-07-12")); sh.Draft {
		t.Fatal("a confirmed rate still stamps DRAFT")
	}
	b.refuse(Entry{Kind: KindConfirm, On: "2026-12-02", Ref: "R0003", Note: "again"}, "already marked checked")
}

func TestWithdrawnRateStopsApplying(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, 500_00, "2026-01-01")})
	b.refuse(Entry{Kind: KindWithdraw, On: "2025-12-31", Ref: "R0001", Note: "x"}, "cannot come before it")
	// A withdrawal may be dated ahead: the line announced it.
	b.add(Entry{Kind: KindWithdraw, On: "2027-01-01", Ref: "R0001", Note: "line stops the route"})
	st := b.state()
	if c := comp(t, st.ComputeSheet(input("box", 1, "2026-12-31", "2027-01-02")), "freight"); c.AmountC != 500_00 {
		t.Fatalf("before withdrawal: %+v", c)
	}
	if c := comp(t, st.ComputeSheet(input("box", 1, "2027-01-01", "2027-01-02")), "freight"); c.How != "missing" || !strings.Contains(c.Problem, "withdrawn from 2027-01-01") {
		t.Fatalf("after withdrawal: %+v", c)
	}
}

func TestTwoLiveRatesForTheSameDateAreRefusedNotGuessed(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeWharfage, "P1", "box", BasisUnit, 10_00, "2026-01-01", true)})
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeWharfage, "P1", "Box", BasisUnit, 12_00, "2026-01-01", true)})
	c := comp(t, b.state().ComputeSheet(input("box", 1, "2026-12-22", "2026-12-24")), "origin-wharfage")
	if c.How != "missing" || !strings.Contains(c.Problem, "R0001, R0002") {
		t.Fatalf("got %+v", c)
	}
}

// ---- 3. The quantity basis, the minimum and the rounding ----

func TestBases(t *testing.T) {
	cases := []struct {
		name    string
		rate    Rate
		in      SheetInput
		want    int64
		flag    string
		problem string
	}{
		{"per piece", Rate{Basis: BasisUnit, RateC: 1_758_00}, SheetInput{Count: 3}, 5_274_00, "", ""},
		{"per kg rounds half up", Rate{Basis: BasisKg, RateC: 4_55}, SheetInput{Count: 1, WeightG: 1_250_500}, 5_689_78, "", ""}, // 1250.5 × 4.55 = 5689.775
		{"per cbm", Rate{Basis: BasisCbm, RateC: 1_200_00}, SheetInput{Count: 1, VolumeL: 3_400}, 4_080_00, "", ""},
		{"W/M by measure", Rate{Basis: BasisRT, RateC: 1_000_00}, SheetInput{Count: 1, WeightG: 1_250_000, VolumeL: 3_400}, 3_400_00, "", ""},
		{"W/M by weight", Rate{Basis: BasisRT, RateC: 1_000_00}, SheetInput{Count: 1, WeightG: 5_000_000, VolumeL: 3_400}, 5_000_00, "", ""},
		{"minimum charge", Rate{Basis: BasisKg, RateC: 10_00, MinC: 500_00}, SheetInput{Count: 1, WeightG: 20_000}, 500_00, "minimum charge applied: the arithmetic gives ₱200.00", ""},
		{"rounds to nothing", Rate{Basis: BasisKg, RateC: 1}, SheetInput{Count: 1, WeightG: 400}, 0, "rounds to ₱0.00", ""},
		{"per shipment", Rate{Basis: BasisShipment, RateC: 8_000_00}, SheetInput{Count: 7}, 8_000_00, "", ""},
		{"no weight is a problem, not zero", Rate{Basis: BasisKg, RateC: 4_00}, SheetInput{Count: 1}, 0, "", "no weight"},
		{"W/M needs both", Rate{Basis: BasisRT, RateC: 4_00}, SheetInput{Count: 1, WeightG: 1000}, 0, "", "needs both"},
		{"huge does not overflow", Rate{Basis: BasisKg, RateC: 999_999_999_999_99}, SheetInput{Count: 1, WeightG: 999_999_999_999_999}, 0, "", "too large"},
	}
	for _, c := range cases {
		amount, qty, flags, problem := price(c.rate, c.in)
		if c.problem != "" {
			if !strings.Contains(problem, c.problem) {
				t.Errorf("%s: problem %q, want %q", c.name, problem, c.problem)
			}
			continue
		}
		if problem != "" || amount != c.want || qty == "" {
			t.Errorf("%s: got %d (%q, %q), want %d", c.name, amount, qty, problem, c.want)
		}
		if c.flag != "" && !strings.Contains(strings.Join(flags, "|"), c.flag) {
			t.Errorf("%s: flags %v, want %q", c.name, flags, c.flag)
		}
	}
}

func TestClassListedWhenItDoesNotMatch(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ChargeWharfage, "P1", "20ft loaded", BasisUnit, 10_00, "2026-01-01", true)})
	c := comp(t, b.state().ComputeSheet(input("20ft", 1, "2026-12-22", "2026-12-24")), "origin-wharfage")
	if !strings.Contains(c.Problem, `the card has it for: 20ft loaded`) {
		t.Fatalf("got %q", c.Problem)
	}
}

// ---- 4. Cutoff and arrival read against the time now, in Manila ----

func book1(b *book, cutoff, etd, eta string) {
	b.add(Entry{Kind: KindBook, On: "2026-12-15", Booking: &Booking{Line: "L1", Vessel: "MV Example", Voyage: "V12", From: "P1", To: "P2",
		Cutoff: cutoff, ETD: etd, ETA: eta, Shipper: "Shipper Co", Consignee: "Consignee Co", Class: "20ft loaded", Count: 2}})
}

func flagText(st *State, id string, at time.Time) string {
	s, _ := st.Shipment(id)
	var parts []string
	for _, f := range st.Flags(s, at) {
		parts = append(parts, f.Level+": "+f.Text)
	}
	return strings.Join(parts, " | ")
}

func TestCutoffFlags(t *testing.T) {
	b := newBook(t)
	book1(b, "2026-12-20T17:00", "2026-12-21", "2026-12-23")
	st := b.state()
	if f := flagText(st, "B0001", now); !strings.Contains(f, "amber: Cutoff 2026-12-20 17:00 is in 7h 00m") {
		t.Fatalf("7 h before: %s", f)
	}
	// 09:30 UTC is 17:30 in Manila: past the cutoff, whatever zone the clock reports in.
	late := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	if f := flagText(st, "B0001", late); !strings.Contains(f, "red: Cutoff 2026-12-20 17:00 has passed") {
		t.Fatalf("after cutoff: %s", f)
	}
	if f := flagText(st, "B0001", time.Date(2026, 12, 18, 10, 0, 0, 0, Manila)); strings.Contains(f, "Cutoff") {
		t.Fatalf("two days ahead should be quiet: %s", f)
	}
}

func TestReceivedLateAndArrivalOverdue(t *testing.T) {
	b := newBook(t)
	book1(b, "2026-12-16T17:00", "2026-12-17", "2026-12-18")
	b.refuse(Entry{Kind: KindSailed, On: "2026-12-17", Ref: "B0001"}, "not the next step")
	b.add(Entry{Kind: KindReceived, On: "2026-12-16", Ref: "B0001", Time: "18:30"})
	if f := flagText(b.state(), "B0001", now); !strings.Contains(f, "after the cutoff") || !strings.Contains(f, "Sailing date 2026-12-17 has passed") {
		t.Fatalf("got %s", f)
	}
	b.refuse(Entry{Kind: KindArrived, On: "2026-12-17", Ref: "B0001"}, "not the next step")
	b.add(Entry{Kind: KindSailed, On: "2026-12-17", Ref: "B0001"})
	if f := flagText(b.state(), "B0001", now); !strings.Contains(f, "red: Arrival date 2026-12-18 has passed") || !strings.Contains(f, "No bill of lading") {
		t.Fatalf("got %s", f)
	}
	b.refuse(Entry{Kind: KindArrived, On: "2026-12-16", Ref: "B0001"}, "before the last thing recorded")
	b.add(Entry{Kind: KindArrived, On: "2026-12-19", Ref: "B0001"})
	if f := flagText(b.state(), "B0001", now); !strings.Contains(f, "since 2026-12-19 (1 day(s)), not yet picked up") {
		t.Fatalf("got %s", f)
	}
	b.refuse(Entry{Kind: KindPickedUp, On: "2026-12-20", Ref: "B0001"}, "who took the cargo")
	b.add(Entry{Kind: KindPickedUp, On: "2026-12-20", Ref: "B0001", Receiver: "J. Cruz"})
	b.refuse(Entry{Kind: KindPickedUp, On: "2026-12-21", Ref: "B0001", Receiver: "x"}, "after today")
	if s, _ := b.state().Shipment("B0001"); s.Status != StatusPickedUp {
		t.Fatal(s.Status)
	}
}

func TestRollMovesTheCutoff(t *testing.T) {
	b := newBook(t)
	book1(b, "2026-12-19T17:00", "2026-12-20", "2026-12-22")
	if f := flagText(b.state(), "B0001", now); !strings.Contains(f, "has passed") {
		t.Fatal(f)
	}
	b.refuse(Entry{Kind: KindRoll, On: "2026-12-20", Ref: "B0001", Voyage: &Voyage{Vessel: "MV Example", Cutoff: "2026-12-23T17:00", ETD: "2026-12-24", ETA: "2026-12-26"}}, "why it was moved")
	b.add(Entry{Kind: KindRoll, On: "2026-12-20", Ref: "B0001", Note: "shut out", Voyage: &Voyage{Vessel: "MV Example", Voyage: "V13", Cutoff: "2026-12-23T17:00", ETD: "2026-12-24", ETA: "2026-12-26"}})
	st := b.state()
	if f := flagText(st, "B0001", now); strings.Contains(f, "Cutoff") {
		t.Fatalf("after roll: %s", f)
	}
	if s, _ := st.Shipment("B0001"); s.Rolled != 1 || s.Booking.Voyage != "V13" || s.Original.Voyage != "V12" {
		t.Fatalf("%+v", s)
	}
	b.refuse(Entry{Kind: KindReceived, On: "2026-12-20", Ref: "B0001", Time: "11:00"}, "later than now")
}

// ---- 5. A saved cost sheet does not silently outlive a change ----

func TestSavedSheetFlagsARateCorrection(t *testing.T) {
	b := newBook(t)
	b.fullCard()
	book1(b, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	q := b.add(Entry{Kind: KindQuote, On: "2026-12-16", Ref: "B0001", Sheet: &Sheet{TotalC: 1}}) // a client-sent sheet is ignored
	if q.Sheet.TotalC != 77_324_00 {
		t.Fatalf("saved %d", q.Sheet.TotalC)
	}
	st := b.state()
	if got := st.QuotesUsing("R0003"); len(got) != 1 || got[0] != "B0001" {
		t.Fatalf("quotes using R0003: %v", got)
	}
	if f := flagText(st, "B0001", now); strings.Contains(f, "rate card now") {
		t.Fatalf("fresh sheet flagged: %s", f)
	}
	// Origin wharfage was really ₱650 a box.
	fixed := portRate(ChargeWharfage, "P1", "20ft loaded", BasisUnit, 650_00, "2026-01-01", true)
	b.refuse(Entry{Kind: KindRateFix, On: "2026-12-17", Ref: "R0003", Rate: fixed}, "what was wrong")
	b.refuse(Entry{Kind: KindRateFix, On: "2026-12-17", Ref: "R0003", Note: "x", Rate: portRate(ChargeArrastre, "P1", "20ft loaded", BasisUnit, 1, "2026-01-01", true)}, "keeps the charge")
	b.add(Entry{Kind: KindRateFix, On: "2026-12-17", Ref: "R0003", Note: "typed 500 for 650", Rate: fixed})
	b.refuse(Entry{Kind: KindRateFix, On: "2026-12-17", Ref: "R0003", Note: "again", Rate: fixed}, "already corrected by R0010")
	st = b.state()
	f := flagText(st, "B0001", now)
	if !strings.Contains(f, "now gives ₱77,624.00, not the saved ₱77,324.00") || !strings.Contains(f, "Wharfage at origin: saved ₱1,000.00 (R0003), now ₱1,300.00 (R0010)") {
		t.Fatalf("got %s", f)
	}
	// A cargo correction also shows up.
	nb := *mustShip(t, st, "B0001")
	nb.Booking.Count = 3
	b.add(Entry{Kind: KindCorrect, On: "2026-12-18", Ref: "B0001", Note: "three boxes, not two", Booking: &nb.Booking})
	s := mustShip(t, b.state(), "B0001")
	if !s.Corrected || s.Original.Count != 2 || !strings.Contains(s.History[len(s.History)-1].Text, `pieces "2" → "3"`) {
		t.Fatalf("%+v", s.History)
	}
}

func mustShip(t *testing.T, st *State, id string) *Shipment {
	t.Helper()
	s, ok := st.Shipment(id)
	if !ok {
		t.Fatal(id)
	}
	return s
}

func TestLateCorrectionGivesTheSameSheetAsOneInOrder(t *testing.T) {
	// In order: the right rate, then the booking.
	a := newBook(t)
	a.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, 600_00, "2026-01-01")})
	book1(a, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	// Late: a wrong rate, the booking, then the correction.
	z := newBook(t)
	z.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, 60_00, "2026-01-01")})
	book1(z, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	z.add(Entry{Kind: KindRateFix, On: "2026-12-19", Ref: "R0001", Note: "missing zero", Rate: freightRate("box", BasisUnit, 600_00, "2026-01-01")})
	sa := a.state().ComputeSheet(input("box", 4, "2026-12-22", "2026-12-24"))
	sz := z.state().ComputeSheet(input("box", 4, "2026-12-22", "2026-12-24"))
	if sa.TotalC != 2_400_00 || sz.TotalC != sa.TotalC {
		t.Fatalf("in order %d, late %d", sa.TotalC, sz.TotalC)
	}
}

// ---- 6. One thing typed two ways, and numbers typed with commas ----

func TestLookAlikeNamesAndBLs(t *testing.T) {
	b := newBook(t)
	b.refuse(Entry{Kind: KindLine, On: "2026-12-01", Named: &Named{Name: "example-lines"}}, `already on the book as L1 "Example Lines"`)
	b.refuse(Entry{Kind: KindPort, On: "2026-12-01", Named: &Named{Name: " CEBU. "}}, "already on the book as P2")
	book1(b, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	book1(b, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	b.add(Entry{Kind: KindBL, On: "2026-12-16", Ref: "B0001", BL: "MNL-0042"})
	b.refuse(Entry{Kind: KindBL, On: "2026-12-16", Ref: "B0002", BL: "mnl 0042"}, `already on B0001 as "MNL-0042"`)
	b.refuse(Entry{Kind: KindBL, On: "2026-12-16", Ref: "B0001", BL: "MNL-0043"}, "why the BL number changes")
	b.add(Entry{Kind: KindBL, On: "2026-12-16", Ref: "B0001", BL: "MNL-0043", Note: "line reissued"})
	if s := mustShip(t, b.state(), "B0001"); s.BL != "MNL-0043" || !strings.Contains(s.History[len(s.History)-1].Text, "corrected from MNL-0042") {
		t.Fatalf("%+v", s)
	}
}

func TestParsePesos(t *testing.T) {
	good := map[string]int64{"1,758": 1_758_00, "₱ 3,516.50": 3_516_50, "PHP 702": 702_00, "1,000,000": 1_000_000_00, "1,00,000": 100_000_00, "0.5": 50, "573": 573_00}
	for in, want := range good {
		if got, err := ParsePesos(in, "x"); err != nil || got != want {
			t.Errorf("%q: got %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"1,5", "80,50", "1,00,00", "12,34", "1.5,0", "1.234", "-5", "", "1.", "abc", "1..2"} {
		if got, err := ParsePesos(in, "x"); err == nil {
			t.Errorf("%q accepted as %d", in, got)
		}
	}
	if g, err := ParseKg("1,250.5", "w"); err != nil || g != 1_250_500 {
		t.Errorf("kg: %d %v", g, err)
	}
	if l, err := ParseCbm("3.4", "v"); err != nil || l != 3_400 {
		t.Errorf("cbm: %d %v", l, err)
	}
}

// ---- the book itself ----

func TestChainNamesTheEntryThatWasChanged(t *testing.T) {
	b := newBook(t)
	b.fullCard()
	raw, _ := json.Marshal(b.l)
	raw = bytes.Replace(raw, []byte(`"rateC":50000`), []byte(`"rateC":5000`), 1)
	var tampered Log
	if err := json.Unmarshal(raw, &tampered); err != nil {
		t.Fatal(err)
	}
	c := VerifyChain(tampered.Entries)
	if c.OK || c.BreakAt != 5 || !strings.Contains(c.Reason, "entry 6 has been changed") {
		t.Fatalf("got %+v", c)
	}
	if _, err := tampered.Append(Entry{Kind: KindLine, On: "2026-12-01", Named: &Named{Name: "Other"}}, now); err == nil {
		t.Fatal("a broken book accepted a new entry")
	}
	if b.l.Entries[0].V != EntryVersion {
		t.Fatal("no version tag")
	}
	cut := Log{Entries: append([]Entry{}, b.l.Entries[:2]...)}
	cut.Entries = append(cut.Entries, b.l.Entries[3:]...)
	if c := VerifyChain(cut.Entries); c.OK || c.BreakAt != 2 {
		t.Fatalf("removed entry: %+v", c)
	}
}

func TestBookingRules(t *testing.T) {
	b := newBook(t)
	good := Booking{Line: "L1", Vessel: "MV X", From: "P1", To: "P2", Cutoff: "2026-12-21T17:00", ETD: "2026-12-22", ETA: "2026-12-24",
		Shipper: "S", Consignee: "C", Class: "box", Count: 1}
	for want, mut := range map[string]func(*Booking){
		"same":                 func(x *Booking) { x.To = "P1" },
		"after the sailing":    func(x *Booking) { x.Cutoff = "2026-12-23T08:00" },
		"before the sailing":   func(x *Booking) { x.ETA = "2026-12-21" },
		"not a date and time":  func(x *Booking) { x.Cutoff = "2026-12-21" },
		"between 1 and":        func(x *Booking) { x.Count = 0 },
		"the consignee":        func(x *Booking) { x.Consignee = " " },
		"shipping line from":   func(x *Booking) { x.Line = "L9" },
		"cannot be negative":   func(x *Booking) { x.WeightG = -1 },
		"the cargo class is r": func(x *Booking) { x.Class = "" },
	} {
		bk := good
		mut(&bk)
		b.refuse(Entry{Kind: KindBook, On: "2026-12-15", Booking: &bk}, want)
	}
	b.refuse(Entry{Kind: KindBook, On: "2026-12-21", Booking: &good}, "after today")
	b.add(Entry{Kind: KindBook, On: "2026-12-15", Booking: &good})
	moved := good
	moved.To = "P1"
	b.refuse(Entry{Kind: KindCorrect, On: "2026-12-16", Ref: "B0001", Note: "x", Booking: &moved}, "cannot change the line or the route")
	b.refuse(Entry{Kind: KindCorrect, On: "2026-12-16", Ref: "B0001", Note: "x", Booking: &good}, "nothing is different")
	b.refuse(Entry{Kind: KindCancel, On: "2026-12-16", Ref: "B0001"}, "why it was cancelled")
	b.add(Entry{Kind: KindCancel, On: "2026-12-16", Ref: "B0001", Note: "customer withdrew"})
	b.refuse(Entry{Kind: KindReceived, On: "2026-12-16", Ref: "B0001", Time: "09:00"}, "is cancelled")
	if f := flagText(b.state(), "B0001", now); f != "" {
		t.Fatalf("cancelled booking flagged: %s", f)
	}
}

func TestBookingsCSVIsMarkedAndSafe(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindBook, On: "2026-12-15", Booking: &Booking{Line: "L1", Vessel: "MV X", From: "P1", To: "P2", Cutoff: "2026-12-21T17:00",
		ETD: "2026-12-22", ETA: "2026-12-24", Shipper: "=HYPERLINK(1)", Consignee: "C", Class: "box", Count: 1, WeightG: 1500}})
	var buf bytes.Buffer
	if err := b.state().WriteBookingsCSV(&buf, now); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, layoutNotice) || !strings.Contains(out, "'=HYPERLINK(1)") || !strings.Contains(out, "1.500") || !strings.Contains(out, "No cost sheet saved") {
		t.Fatal(out)
	}
}

// ---- Found in review ----

// Withdrawing the rate that replaced an older one must leave the line unpriced,
// not quietly bring back the older, lower figure.
func TestWithdrawingANewerRateDoesNotBringBackTheOlder(t *testing.T) {
	b := newBook(t)
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, 1_000_00, "2026-01-01")})
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, 1_200_00, "2026-07-01")})
	b.add(Entry{Kind: KindWithdraw, On: "2026-12-01", Ref: "R0002", Note: "line stopped quoting it"})
	st := b.state()
	if c := comp(t, st.ComputeSheet(input("box", 2, "2026-06-30", "2026-07-01")), "freight"); c.RateID != "R0001" || c.AmountC != 2_000_00 {
		t.Fatalf("before the step: %+v", c)
	}
	if c := comp(t, st.ComputeSheet(input("box", 2, "2026-11-30", "2026-12-01")), "freight"); c.RateID != "R0002" || c.AmountC != 2_400_00 {
		t.Fatalf("before the withdrawal: %+v", c)
	}
	c := comp(t, st.ComputeSheet(input("box", 2, "2026-12-10", "2026-12-11")), "freight")
	if c.How != "missing" || c.AmountC != 0 || !strings.Contains(c.Problem, "R0002 withdrawn from 2026-12-01") || !strings.Contains(c.Problem, "R0001 replaced by R0002 from 2026-07-01") {
		t.Fatalf("after the withdrawal the January rate came back: %+v", c)
	}
	// An increase withdrawn on the day it was to start never applied: the old rate stands.
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("pallet", BasisUnit, 500_00, "2026-01-01")})
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("pallet", BasisUnit, 600_00, "2026-12-15")})
	b.add(Entry{Kind: KindWithdraw, On: "2026-12-15", Ref: "R0004", Note: "increase called off"})
	if c := comp(t, b.state().ComputeSheet(input("pallet", 1, "2026-12-20", "2026-12-21")), "freight"); c.RateID != "R0003" || c.AmountC != 500_00 {
		t.Fatalf("a called-off increase: %+v", c)
	}
}

// Nine huge lines must not wrap the total round to a negative "complete" figure.
func TestTotalTooLargeIsNotPriced(t *testing.T) {
	b := newBook(t)
	const huge = 99_999_999_999_999 // ₱999,999,999,999.99, the largest rate the parser takes
	b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: freightRate("box", BasisUnit, huge, "2026-01-01")})
	for _, p := range []string{"P1", "P2"} {
		for _, ch := range []string{ChargeArrastre, ChargeWharfage, ChargeStevedoring, ChargeTrucking} {
			b.add(Entry{Kind: KindRate, On: "2026-12-01", Rate: portRate(ch, p, "box", BasisUnit, huge, "2026-01-01", true)})
		}
	}
	sh := b.state().ComputeSheet(input("box", 10_300, "2026-12-22", "2026-12-24"))
	if sh.TotalC < 0 || sh.Complete || len(sh.Missing) == 0 || !strings.Contains(comp(t, sh, "destination-trucking").Problem, "too large") {
		t.Fatalf("total %d complete %v missing %v", sh.TotalC, sh.Complete, sh.Missing)
	}
}

// When a correction leaves the sheet unpriced, the flag must not quote the
// partial sum as what the card "now gives".
func TestFlagSaysIncompleteNotAPartialTotal(t *testing.T) {
	b := newBook(t)
	b.fullCard()
	book1(b, "2026-12-21T17:00", "2026-12-22", "2026-12-24")
	b.add(Entry{Kind: KindQuote, On: "2026-12-16", Ref: "B0001"})
	nb := *mustShip(t, b.state(), "B0001")
	nb.Booking.Class = "crate"
	b.add(Entry{Kind: KindCorrect, On: "2026-12-18", Ref: "B0001", Note: "crates, not containers", Booking: &nb.Booking})
	f := flagText(b.state(), "B0001", now)
	if !strings.Contains(f, "now gives an INCOMPLETE sheet (₱0.00 so far), not the saved ₱77,324.00") {
		t.Fatalf("got %s", f)
	}
}
