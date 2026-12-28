package cargo

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
)

// Every export layout this tool writes lives in this one file. Neither is a
// form prescribed by the Philippine Ports Authority, MARINA or any shipping
// line: they are this tool's own working layouts, and the first line of each
// file says so.
const layoutNotice = "Inter-island cargo booking register - this tool's own working layout, not a prescribed form"

func pesos(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100)
}

// safe stops a typed name that starts with =, +, - or @ from being run as a
// formula when the file is opened in a spreadsheet.
func safe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteBookingsCSV writes every booking with its status, its saved cost sheet
// and what needs attention, as of now.
func (st *State) WriteBookingsCSV(w io.Writer, now time.Time) error {
	cw := csv.NewWriter(w)
	rows := [][]string{
		{layoutNotice},
		{"As of " + now.In(Manila).Format("2006-01-02 15:04") + " Philippine time", fmt.Sprintf("%d bookings", len(st.Shipments))},
		{"Booking", "Line", "Vessel", "Voyage", "From", "To", "Cutoff", "ETD", "ETA", "BL no", "Shipper", "Consignee", "Goods", "Cargo class",
			"Pieces", "Weight (kg)", "Volume (cbm)", "Status", "Received", "Sailed", "Arrived", "Picked up", "Picked up by",
			"Saved all-in cost (PHP)", "Cost sheet state", "Flags"},
	}
	name := func(n Named, ok bool) string { return n.Name }
	for _, s := range st.Shipments {
		b := s.Booking
		cost, state := "", "none saved"
		if s.Quote != nil {
			cost, state = pesos(s.Quote.Sheet.TotalC), "complete"
			if !s.Quote.Sheet.Complete {
				state = "INCOMPLETE: " + strings.Join(s.Quote.Sheet.Missing, ", ")
			} else if s.Quote.Sheet.Draft {
				state = "DRAFT: unchecked rates"
			}
		}
		var flags []string
		for _, f := range st.Flags(s, now) {
			flags = append(flags, f.Text)
		}
		rows = append(rows, []string{s.ID, safe(name(st.Line(b.Line))), safe(b.Vessel), safe(b.Voyage), safe(name(st.Port(b.From))), safe(name(st.Port(b.To))),
			strings.Replace(b.Cutoff, "T", " ", 1), b.ETD, b.ETA, safe(s.BL), safe(b.Shipper), safe(b.Consignee), safe(b.Goods), safe(b.Class),
			fmt.Sprint(b.Count), fixed3plain(b.WeightG), fixed3plain(b.VolumeL), s.Status, strings.Replace(s.ReceivedAt, "T", " ", 1), s.SailedOn,
			s.ArrivedOn, s.PickedUpOn, safe(s.Receiver), cost, state, safe(strings.Join(flags, "; "))})
	}
	if err := cw.WriteAll(rows); err != nil {
		return err
	}
	return cw.Error()
}

func fixed3plain(n int64) string { return fmt.Sprintf("%d.%03d", n/1000, n%1000) }
