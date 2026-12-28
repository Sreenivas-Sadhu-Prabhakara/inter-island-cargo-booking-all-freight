package cargo

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

// Component is one line of a cost sheet.
type Component struct {
	Key       string   `json:"key"`
	Charge    string   `json:"charge"`
	End       string   `json:"end"`  // "origin", "destination", or "" for freight
	Port      string   `json:"port"` // the port the charge is paid at, "" for freight
	On        string   `json:"on"`   // the date the rate is read at
	How       string   `json:"how"`  // card, amount, none or missing
	RateID    string   `json:"rateId,omitempty"`
	Basis     string   `json:"basis,omitempty"`
	RateC     int64    `json:"rateC,omitempty"`
	MinC      int64    `json:"minC,omitempty"`
	Effective string   `json:"effective,omitempty"`
	Source    string   `json:"source,omitempty"`
	Checked   bool     `json:"checked"`
	VAT       string   `json:"vat,omitempty"`
	Qty       string   `json:"qty,omitempty"` // the arithmetic, in words
	AmountC   int64    `json:"amountC"`
	Note      string   `json:"note,omitempty"`
	Problem   string   `json:"problem,omitempty"` // why it could not be priced
	Flags     []string `json:"flags,omitempty"`
}

// Sheet is the all-in cost of one shipment: freight plus arrastre, wharfage,
// stevedoring and trucking at both ends. It is complete only when every one of
// the nine lines is priced or marked not charged by the operator.
type Sheet struct {
	Line       string      `json:"line"`
	From       string      `json:"from"`
	To         string      `json:"to"`
	Class      string      `json:"class"`
	Count      int         `json:"count"`
	WeightG    int64       `json:"weightG"`
	VolumeL    int64       `json:"volumeL"`
	ETD        string      `json:"etd"`
	ETA        string      `json:"eta"`
	Components []Component `json:"components"`
	TotalC     int64       `json:"totalC"`
	Complete   bool        `json:"complete"`
	Draft      bool        `json:"draft"` // a card rate is not yet checked against the issuer's tariff
	Missing    []string    `json:"missing"`
	Notes      []string    `json:"notes"`
	PerPieceC  int64       `json:"perPieceC"` // total / count, only when complete
}

// SheetInput is a shipment to price, booked or not.
type SheetInput struct {
	Line, From, To, Class string
	Count                 int
	WeightG, VolumeL      int64
	ETD, ETA              string
	Choices               map[string]Choice
}

// sheetLine is one of the nine required lines of a cost sheet.
type sheetLine struct{ key, charge, end string }

var sheetLines = []sheetLine{
	{"freight", ChargeFreight, ""},
	{"origin-arrastre", ChargeArrastre, "origin"},
	{"origin-wharfage", ChargeWharfage, "origin"},
	{"origin-stevedoring", ChargeStevedoring, "origin"},
	{"origin-trucking", ChargeTrucking, "origin"},
	{"destination-arrastre", ChargeArrastre, "destination"},
	{"destination-wharfage", ChargeWharfage, "destination"},
	{"destination-stevedoring", ChargeStevedoring, "destination"},
	{"destination-trucking", ChargeTrucking, "destination"},
}

// SheetKeys are the line keys a Choice may be given for.
func SheetKeys() []string {
	out := make([]string, len(sheetLines))
	for i, l := range sheetLines {
		out[i] = l.key
	}
	return out
}

func knownKey(k string) bool {
	for _, l := range sheetLines {
		if l.key == k {
			return true
		}
	}
	return false
}

// NormKey is how two typed names are compared: case, spaces and punctuation
// do not count, so "2GO", "2 Go" and "2-go" are one line, and "20ft loaded"
// and "20 FT - Loaded" are one cargo class.
func NormKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// price works out one rate on a shipment's quantities. A quantity the basis
// needs but the shipment does not give is a problem, never a zero.
func price(r Rate, in SheetInput) (amount int64, qty string, flags []string, problem string) {
	switch r.Basis {
	case BasisUnit:
		if in.Count < 1 {
			return 0, "", nil, "the rate is per piece but no count of pieces is given"
		}
		amount = mulDiv(r.RateC, int64(in.Count), 1)
		qty = fmt.Sprintf("%d × %s per piece", in.Count, FormatPesos(r.RateC))
	case BasisKg:
		if in.WeightG <= 0 {
			return 0, "", nil, "the rate is per kg but no weight is given"
		}
		amount = mulDiv(r.RateC, in.WeightG, 1000)
		qty = fmt.Sprintf("%s × %s per kg", FormatKg(in.WeightG), FormatPesos(r.RateC))
	case BasisCbm:
		if in.VolumeL <= 0 {
			return 0, "", nil, "the rate is per cubic metre but no volume is given"
		}
		amount = mulDiv(r.RateC, in.VolumeL, 1000)
		qty = fmt.Sprintf("%s × %s per cbm", FormatCbm(in.VolumeL), FormatPesos(r.RateC))
	case BasisRT:
		if in.WeightG <= 0 || in.VolumeL <= 0 {
			return 0, "", nil, "the rate is per revenue ton (weight or measure, whichever is greater), so it needs both the weight and the volume"
		}
		// In millionths of a revenue ton: a gram is a millionth of a metric
		// ton, a litre is a thousandth of a cubic metre.
		byWeight, byVolume := in.WeightG, in.VolumeL*1000
		rt, by := byWeight, "weight"
		if byVolume > byWeight {
			rt, by = byVolume, "measure"
		}
		amount = mulDiv(r.RateC, rt, 1_000_000)
		qty = fmt.Sprintf("W/M: %s t by weight, %s cbm by measure, charged by %s: %s RT × %s per RT",
			fixed6(in.WeightG), fixed3(in.VolumeL), by, fixed6(rt), FormatPesos(r.RateC))
	case BasisShipment:
		amount = r.RateC
		qty = fmt.Sprintf("%s per shipment", FormatPesos(r.RateC))
	default:
		return 0, "", nil, fmt.Sprintf("basis %q is not one this tool knows", r.Basis)
	}
	if amount < 0 {
		return 0, "", nil, "the amount is too large for this tool"
	}
	if amount == 0 {
		flags = append(flags, "the arithmetic rounds to ₱0.00 at the nearest centavo; check the rate and the basis")
	}
	if r.MinC > 0 && amount < r.MinC {
		flags = append(flags, fmt.Sprintf("minimum charge applied: the arithmetic gives %s", FormatPesos(amount)))
		amount = r.MinC
	}
	return amount, qty, flags, ""
}

func fixed6(n int64) string {
	whole := group3(fmt.Sprint(n / 1_000_000))
	frac := strings.TrimRight(fmt.Sprintf("%06d", n%1_000_000), "0")
	if frac == "" {
		return whole
	}
	return whole + "." + frac
}

// ComputeSheet prices a shipment against the rate card as the book now
// stands. Freight and origin charges are read at the sailing date, the
// destination charges at the arrival date, so a tariff change that falls
// between the two is applied to the end it belongs to.
func (st *State) ComputeSheet(in SheetInput) Sheet {
	sh := Sheet{Line: in.Line, From: in.From, To: in.To, Class: in.Class, Count: in.Count, WeightG: in.WeightG, VolumeL: in.VolumeL,
		ETD: in.ETD, ETA: in.ETA, Components: []Component{}, Missing: []string{}, Notes: []string{}}
	destOn := in.ETA
	if destOn == "" {
		destOn = in.ETD
		if in.ETD != "" {
			sh.Notes = append(sh.Notes, "No arrival date given: destination charges are read at the sailing date.")
		}
	}
	vat := map[string]int{}
	oneOff := 0
	for _, l := range sheetLines {
		c := Component{Key: l.key, Charge: l.charge, End: l.end, On: in.ETD}
		switch l.end {
		case "origin":
			c.Port = in.From
		case "destination":
			c.Port, c.On = in.To, destOn
		}
		choice := in.Choices[l.key]
		switch choice.How {
		case "none":
			c.How, c.Note = "none", choice.Note
		case "amount":
			c.How, c.AmountC, c.Note = "amount", choice.AmountC, choice.Note
			oneOff++
		default:
			st.priceFromCard(&c, in)
			if c.How == "card" {
				vat[c.VAT]++
				if !c.Checked {
					sh.Draft = true
				}
			}
		}
		if c.AmountC > math.MaxInt64-sh.TotalC {
			c.How, c.AmountC, c.Problem = "missing", 0, "the total is too large for this tool"
		}
		if c.How == "missing" {
			sh.Missing = append(sh.Missing, LineLabel(l.key))
		}
		sh.TotalC += c.AmountC
		sh.Components = append(sh.Components, c)
	}
	sh.Complete = len(sh.Missing) == 0
	if sh.Complete && in.Count > 0 {
		sh.PerPieceC = mulDiv(sh.TotalC, 1, int64(in.Count))
	}
	if vat[VATExcluded] > 0 {
		sh.Notes = append(sh.Notes, fmt.Sprintf("%d card line(s) exclude VAT: the total adds them as typed, without VAT.", vat[VATExcluded]))
	}
	if vat[VATUnknown] > 0 {
		sh.Notes = append(sh.Notes, fmt.Sprintf("%d card line(s) do not say whether VAT is included.", vat[VATUnknown]))
	}
	if vat[VATIncluded] > 0 && vat[VATExcluded] > 0 {
		sh.Notes = append(sh.Notes, "This sheet adds VAT-inclusive and VAT-exclusive figures together.")
	}
	if oneOff > 0 {
		sh.Notes = append(sh.Notes, fmt.Sprintf("%d line(s) are one-off amounts, added as typed.", oneOff))
	}
	return sh
}

// LineLabel names a cost-sheet line in words.
func LineLabel(key string) string {
	for _, l := range sheetLines {
		if l.key == key {
			name := strings.ToUpper(l.charge[:1]) + l.charge[1:]
			if l.end == "" {
				return name
			}
			return name + " at " + l.end
		}
	}
	return key
}

func (st *State) priceFromCard(c *Component, in SheetInput) {
	c.How = "missing"
	if c.On == "" {
		c.Problem = "no sailing date is given, so no dated rate can be read"
		return
	}
	r, problem := st.pick(c.Charge, in.Line, in.From, in.To, c.Port, in.Class, c.On)
	if r == nil {
		c.Problem = problem
		return
	}
	amount, qty, flags, problem := price(r.Rate, in)
	c.RateID, c.Basis, c.RateC, c.MinC, c.Effective, c.Source, c.Checked, c.VAT =
		r.ID, r.Basis, r.RateC, r.MinC, r.Effective, r.Source, r.Checked, r.VAT
	if problem != "" {
		c.Problem = problem
		return
	}
	c.How, c.AmountC, c.Qty, c.Flags = "card", amount, qty, flags
}

// pick finds the one live rate for a charge on a date: the latest effective
// date on or before it, not withdrawn by then. No rate, or two live rates with
// the same effective date, is a problem the operator has to see.
func (st *State) pick(charge, line, from, to, port, class, on string) (*RateState, string) {
	what := st.describe(charge, line, from, to, port)
	if what == "" {
		return nil, "the line or a port is not chosen"
	}
	cls := NormKey(class)
	var sameKey, same, cands []*RateState
	for _, r := range st.Rates {
		if r.SupersededBy != "" || r.Charge != charge {
			continue
		}
		if charge == ChargeFreight {
			if r.Line != line || r.From != from || r.To != to {
				continue
			}
		} else if r.Port != port {
			continue
		}
		sameKey = append(sameKey, r)
		if NormKey(r.Class) == cls {
			same = append(same, r)
		}
	}
	// A rate ends when a later one for the same charge, place and class takes
	// effect. Withdrawing that later one does not bring the older figure back.
	replacedBy := func(r *RateState) *RateState {
		for _, x := range same {
			if x.Effective > r.Effective && x.Effective <= on && (x.WithdrawnFrom == "" || x.WithdrawnFrom > x.Effective) {
				return x
			}
		}
		return nil
	}
	for _, r := range same {
		if r.Effective > on || (r.WithdrawnFrom != "" && on >= r.WithdrawnFrom) || replacedBy(r) != nil {
			continue
		}
		cands = append(cands, r)
	}
	if len(cands) == 0 {
		var classes, later, gone []string
		for _, r := range sameKey {
			if NormKey(r.Class) != cls {
				classes = appendOnce(classes, r.Class)
			} else if r.Effective > on {
				later = append(later, fmt.Sprintf("%s from %s", r.ID, r.Effective))
			} else if r.WithdrawnFrom != "" && on >= r.WithdrawnFrom {
				gone = append(gone, fmt.Sprintf("%s withdrawn from %s", r.ID, r.WithdrawnFrom))
			} else if x := replacedBy(r); x != nil {
				gone = append(gone, fmt.Sprintf("%s replaced by %s from %s", r.ID, x.ID, x.Effective))
			}
		}
		msg := fmt.Sprintf("no %s rate on the card for %q on %s", what, class, on)
		switch {
		case len(later) > 0:
			msg += "; the card has " + strings.Join(later, ", ") + ", which starts after this date"
		case len(gone) > 0:
			msg += "; " + strings.Join(gone, ", ")
		case len(classes) > 0:
			sort.Strings(classes)
			msg += "; the card has it for: " + strings.Join(classes, ", ")
		}
		return nil, msg
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].Effective > cands[j].Effective })
	if len(cands) > 1 && cands[0].Effective == cands[1].Effective {
		var ids []string
		for _, r := range cands {
			if r.Effective == cands[0].Effective {
				ids = append(ids, r.ID)
			}
		}
		return nil, fmt.Sprintf("the card has %d %s rates for %q effective %s (%s): correct or withdraw all but one",
			len(ids), what, class, cands[0].Effective, strings.Join(ids, ", "))
	}
	return cands[0], ""
}

func appendOnce(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func (st *State) describe(charge, line, from, to, port string) string {
	if charge == ChargeFreight {
		l, ok1 := st.Line(line)
		f, ok2 := st.Port(from)
		t, ok3 := st.Port(to)
		if !ok1 || !ok2 || !ok3 {
			return ""
		}
		return fmt.Sprintf("freight (%s, %s to %s)", l.Name, f.Name, t.Name)
	}
	p, ok := st.Port(port)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s at %s", charge, p.Name)
}

// SheetDiff lists, line by line, how a saved sheet differs from one worked out
// now. Empty means the card still gives the same figures.
func SheetDiff(saved, now Sheet) []string {
	var out []string
	for i, c := range saved.Components {
		if i >= len(now.Components) {
			break
		}
		n := now.Components[i]
		if c.How != n.How || c.AmountC != n.AmountC || c.RateID != n.RateID || c.Checked != n.Checked {
			out = append(out, fmt.Sprintf("%s: saved %s, now %s", LineLabel(c.Key), describeLine(c), describeLine(n)))
		}
	}
	return out
}

func describeLine(c Component) string {
	switch c.How {
	case "card":
		s := FormatPesos(c.AmountC) + " (" + c.RateID
		if !c.Checked {
			s += ", not checked"
		}
		return s + ")"
	case "amount":
		return FormatPesos(c.AmountC) + " typed"
	case "none":
		return "not charged"
	default:
		return "not priced"
	}
}
