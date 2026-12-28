// Package cargo is an inter-island shipper's book: the shipping lines and
// ports they use, a dated rate card, every booking from the line's cutoff to
// the consignee's pickup, and the all-in cost sheet of each shipment. It is
// kept as an append-only log. Nothing in it is edited or deleted; every
// status, every live rate and every cost sheet is worked out by replaying it.
package cargo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// EntryVersion is the canonical form an entry is hashed under. If a field is
// ever added to Entry, new entries get a new tag and old entries keep hashing
// under the tag they were written with.
const EntryVersion = "iicb-entry-v1"

// Kinds of entry: the only things that can happen to the book.
const (
	KindLine     = "line"     // a shipping line is added
	KindPort     = "port"     // a port or terminal is added
	KindRate     = "rate"     // a rate-card row is added
	KindRateFix  = "ratefix"  // a rate-card row was typed wrong: a new row supersedes it entirely
	KindConfirm  = "confirm"  // the operator has checked a rate against the issuer's own current tariff
	KindWithdraw = "withdraw" // a rate stops applying from a date
	KindBook     = "book"     // a shipment is booked on a voyage
	KindCorrect  = "correct"  // a booking's parties or cargo are corrected; supersedes, never edits
	KindQuote    = "quote"    // the cost sheet of a booking is saved as it stands
	KindBL       = "bl"       // the bill of lading number the line issued
	KindReceived = "received" // cargo delivered to the pier or the line's warehouse
	KindRoll     = "roll"     // moved to another vessel or voyage (shut out, rolled over, rescheduled)
	KindSailed   = "sailed"   // loaded and sailed
	KindArrived  = "arrived"  // discharged at the destination port, ready for the consignee
	KindPickedUp = "pickedup" // the consignee took the cargo
	KindCancel   = "cancel"   // called off before sailing
)

// Charges on a cost sheet.
const (
	ChargeFreight     = "freight"
	ChargeArrastre    = "arrastre"
	ChargeWharfage    = "wharfage"
	ChargeStevedoring = "stevedoring"
	ChargeTrucking    = "trucking"
)

// Bases a rate is charged on.
const (
	BasisUnit     = "unit"     // per piece: per container, pallet, box or vehicle
	BasisKg       = "kg"       // per kilogram
	BasisCbm      = "cbm"      // per cubic metre
	BasisRT       = "rt"       // per revenue ton: the greater of metric tons and cubic metres (W/M)
	BasisShipment = "shipment" // a flat amount per shipment
)

// VAT treatment of a rate, as the operator read it off the quote or tariff.
const (
	VATIncluded = "incl"
	VATExcluded = "excl"
	VATUnknown  = "unknown"
)

// Named is a shipping line or a port.
type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Rate is one row of the rate card. A freight rate belongs to a line and a
// route; a port charge or trucking rate belongs to a port. Every rate is for
// one cargo class and applies from its effective date until it is withdrawn
// or corrected.
type Rate struct {
	ID        string `json:"id"`
	Charge    string `json:"charge"`
	Line      string `json:"line,omitempty"` // freight only
	From      string `json:"from,omitempty"` // freight only
	To        string `json:"to,omitempty"`   // freight only
	Port      string `json:"port,omitempty"` // port charges and trucking
	Class     string `json:"class"`          // cargo class as typed: "20ft loaded", "pallet", "box"
	Basis     string `json:"basis"`
	RateC     int64  `json:"rateC"` // centavos per basis unit
	MinC      int64  `json:"minC"`  // minimum charge in centavos; 0 is none
	Effective string `json:"effective"`
	Source    string `json:"source"` // where the figure came from
	Checked   bool   `json:"checked"`
	VAT       string `json:"vat"`
}

// Booking is one shipment as booked or as corrected.
type Booking struct {
	Line      string `json:"line"`
	Vessel    string `json:"vessel"`
	Voyage    string `json:"voyage"`
	From      string `json:"from"`
	To        string `json:"to"`
	Cutoff    string `json:"cutoff"` // Philippine time, "2006-01-02T15:04"
	ETD       string `json:"etd"`
	ETA       string `json:"eta"`
	Shipper   string `json:"shipper"`
	Consignee string `json:"consignee"`
	Goods     string `json:"goods"`
	Class     string `json:"class"`
	Count     int    `json:"count"`
	WeightG   int64  `json:"weightG"`
	VolumeL   int64  `json:"volumeL"`
}

// Voyage is what a roll-over changes.
type Voyage struct {
	Vessel string `json:"vessel"`
	Voyage string `json:"voyage"`
	Cutoff string `json:"cutoff"`
	ETD    string `json:"etd"`
	ETA    string `json:"eta"`
}

// Choice is how the operator wants one cost-sheet line priced: from the card
// ("" or "card"), as a one-off amount someone quoted them ("amount"), or as not
// charged on this shipment ("none"). A one-off amount and "none" both need a
// note saying who said so.
type Choice struct {
	How     string `json:"how"`
	AmountC int64  `json:"amountC,omitempty"`
	Note    string `json:"note,omitempty"`
}

// Entry is one line of the book. RecordedAt is when this tool wrote it; On is
// the date the person says the event happened. They are different facts and
// both are kept.
type Entry struct {
	V          string            `json:"v"`
	Seq        int               `json:"seq"`
	Kind       string            `json:"kind"`
	RecordedAt string            `json:"recordedAt"`
	On         string            `json:"on"`
	Ref        string            `json:"ref,omitempty"` // the booking or rate the entry acts on
	Named      *Named            `json:"named,omitempty"`
	Rate       *Rate             `json:"rate,omitempty"`
	Booking    *Booking          `json:"booking,omitempty"`
	Voyage     *Voyage           `json:"voyage,omitempty"`
	Choices    map[string]Choice `json:"choices,omitempty"`
	Sheet      *Sheet            `json:"sheet,omitempty"` // the cost sheet as saved, computed by the tool
	BL         string            `json:"bl,omitempty"`
	Time       string            `json:"time,omitempty"` // "15:04", Philippine time, for cargo received
	Receiver   string            `json:"receiver,omitempty"`
	Note       string            `json:"note,omitempty"`
	Prev       string            `json:"prev"`
	Hash       string            `json:"hash"`
}

// hashOf is the entry's hash under its own version tag: SHA-256 of the
// previous hash and the entry's canonical JSON with its own hash left out.
func hashOf(e Entry) (string, error) {
	switch e.V {
	case EntryVersion:
		e.Hash = ""
		raw, err := json.Marshal(e)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(append([]byte(e.Prev+"\n"), raw...))
		return hex.EncodeToString(sum[:]), nil
	default:
		return "", fmt.Errorf("entry version %q is not one this build knows", e.V)
	}
}

// ChainCheck is the result of re-walking the hash chain.
type ChainCheck struct {
	OK      bool   `json:"ok"`
	Entries int    `json:"entries"`
	BreakAt int    `json:"breakAt"` // index of the first entry that fails; -1 when OK
	Reason  string `json:"reason"`
}

// VerifyChain re-walks every entry from the first and names the first one
// whose link or content does not match: an entry edited by hand, removed or
// moved shows up here.
func VerifyChain(entries []Entry) ChainCheck {
	prev := ""
	for i, e := range entries {
		if e.Seq != i+1 {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d carries sequence number %d", i+1, e.Seq)}
		}
		if e.Prev != prev {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d does not link to the entry before it", i+1)}
		}
		want, err := hashOf(e)
		if err != nil {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d: %v", i+1, err)}
		}
		if want != e.Hash {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d has been changed since it was written", i+1)}
		}
		prev = e.Hash
	}
	return ChainCheck{OK: true, Entries: len(entries), BreakAt: -1}
}
