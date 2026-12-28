package cargo

import (
	"fmt"
	"strings"
	"time"
)

// Flag is one thing about a shipment that needs a person to look.
type Flag struct {
	Level string `json:"level"` // red or amber
	Text  string `json:"text"`
}

// Flags reads a shipment against the time now, in Philippine time. A
// shipment with nothing to say gets no flags; one that is overdue, late or
// mispriced says so in words, never only in colour.
func (st *State) Flags(s *Shipment, now time.Time) []Flag {
	now = now.In(Manila)
	today := now.Format(dateLayout)
	b := s.Booking
	var out []Flag
	red := func(f string, a ...any) { out = append(out, Flag{"red", fmt.Sprintf(f, a...)}) }
	amber := func(f string, a ...any) { out = append(out, Flag{"amber", fmt.Sprintf(f, a...)}) }
	if s.Status == StatusCancelled {
		return out
	}
	cutoff, _ := time.ParseInLocation(dateTimeLayout, b.Cutoff, Manila)
	cut := strings.Replace(b.Cutoff, "T", " ", 1)
	switch s.Status {
	case StatusBooked:
		if !now.Before(cutoff) {
			red("Cutoff %s has passed and the cargo is not recorded as received at the pier: roll it to another voyage, or cancel", cut)
		} else if left := cutoff.Sub(now); left <= 24*time.Hour {
			amber("Cutoff %s is in %dh %02dm; cargo not yet received at the pier", cut, int(left.Hours()), int(left.Minutes())%60)
		}
	case StatusReceived:
		if s.ReceivedLate {
			amber("Received %s, after the cutoff %s: confirm the line has accepted it for this voyage", strings.Replace(s.ReceivedAt, "T", " ", 1), cut)
		}
		if today > b.ETD {
			amber("Sailing date %s has passed and the sailing is not recorded", b.ETD)
		}
	case StatusSailed:
		if today > b.ETA {
			red("Arrival date %s has passed and the arrival is not recorded: check with the line", b.ETA)
		}
	case StatusArrived:
		days := daysBetween(s.ArrivedOn, today)
		amber("At the destination port since %s (%d day(s)), not yet picked up: check the terminal's free storage days", s.ArrivedOn, days)
	}
	if s.BL == "" && (s.Status == StatusSailed || s.Status == StatusArrived || s.Status == StatusPickedUp) {
		amber("No bill of lading number recorded")
	}
	if s.Status == StatusPickedUp {
		return out
	}
	switch {
	case s.Quote == nil:
		amber("No cost sheet saved for this booking")
	case !s.Quote.Sheet.Complete:
		red("Saved cost sheet is incomplete: %s not priced", strings.Join(s.Quote.Sheet.Missing, ", "))
	case s.Quote.Sheet.Draft:
		amber("Saved cost sheet uses rates not yet checked against the line's or port's own tariff (DRAFT)")
	}
	if s.Quote != nil {
		cur := st.ComputeSheet(s.Input(s.Quote.Choices))
		if diff := SheetDiff(s.Quote.Sheet, cur); len(diff) > 0 {
			gives := FormatPesos(cur.TotalC)
			if !cur.Complete {
				gives = "an INCOMPLETE sheet (" + gives + " so far)"
			}
			amber("The rate card now gives %s, not the saved %s: %s. Save the cost sheet again if the new figures apply",
				gives, FormatPesos(s.Quote.Sheet.TotalC), strings.Join(diff, "; "))
		}
	}
	return out
}

func daysBetween(from, to string) int {
	a, err1 := time.ParseInLocation(dateLayout, from, Manila)
	b, err2 := time.ParseInLocation(dateLayout, to, Manila)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}
