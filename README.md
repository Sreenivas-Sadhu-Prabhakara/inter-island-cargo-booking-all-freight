# Inter-Island Cargo Booking & All-In Freight Cost Sheet

A free, offline, single-binary book for Philippine shippers and small
forwarders who send boxes, pallets, LCL and containers island to island by RORO
and coastal lines. It keeps a **booking register** (line, vessel and voyage,
cargo cutoff, bill of lading number, status through to consignee pickup), a
**dated rate card** per line, route and port, and an **all-in cost sheet** that
adds freight, arrastre, wharfage, stevedoring and trucking at both ends.

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**,
free open-source tools for micro and small businesses.

## What it does

- **Booking register.** Each booking records the line, vessel, voyage, ports of
  loading and discharge, cargo cutoff (date and time, Philippine time), ETD and
  ETA, shipper, consignee, goods, cargo class, pieces, gross weight (to the
  gram) and volume (to the litre). The booking number (`B0001`) is allocated by
  the tool. Status moves only forward, one step at a time: booked → received at
  the pier (with the time) → sailed → arrived → picked up (by whom), with a
  roll-over to another voyage or a cancellation allowed before sailing. A BL
  number can be recorded at any point; one BL number cannot be on two bookings
  of the same line (compared without case, spaces or punctuation).
- **What needs attention,** read against the time now in Philippine time
  (UTC+8): a cutoff passed with the cargo not received (red), a cutoff inside
  24 hours, cargo received after the cutoff, a sailing date passed with no
  sailing recorded, an ETA passed with no arrival recorded (red), cargo waiting
  at the destination port and for how many days, no BL number after sailing, no
  cost sheet saved, a saved cost sheet that is incomplete (red) or DRAFT, and a
  saved cost sheet the rate card no longer agrees with, line by line.
- **Rate card.** Each row is one charge (freight for a line and route;
  arrastre, wharfage, stevedoring or trucking for a port), one cargo class, a
  basis (per piece, per kg, per cbm, per revenue ton W/M, or per shipment), a
  rate and an optional minimum charge in centavos, an **effective date**, where
  the figure came from, whether VAT is included, and whether the operator has
  **checked** it against the line's or port's own current tariff. A row can be
  corrected (a new row supersedes it, both stay visible), marked checked, or
  withdrawn from a date (which may be a future date the line announced).
  Withdrawing a rate does not bring back the older rate it replaced: from
  that date the line is *not priced* until you add the rate that now applies.
- **All-in cost sheet,** for a booking or for a shipment not yet booked. Nine
  lines: freight, then arrastre, wharfage, stevedoring and trucking at the
  origin and at the destination. Freight and origin charges are read at the
  sailing date, destination charges at the arrival date, so a tariff step that
  falls between the two goes to the end it belongs to. Each line is priced from
  the card, as a one-off amount (with who quoted it), or marked *not charged on
  this shipment* (with why). The sheet shows the arithmetic and the source of
  every figure, and a per-piece cost. It is saved to a booking as a snapshot and
  prints.
- **CSV export** of the whole register with each booking's saved cost and flags.

### How it avoids a falsely reassuring answer

| Risk | What the tool does |
|---|---|
| A charge left off reads as zero and the shipper underquotes | A line with no rate is *not priced*, never ₱0. The sheet says **INCOMPLETE: not an all-in cost** and names the missing lines until each one is priced or marked not charged with a reason. A zero rate cannot be entered. |
| A stale, unconfirmed or not-yet-effective rate is applied | Rates are dated and read at the sailing or arrival date; a rate that starts later is named, not used. A rate not checked against the issuer's document stamps the sheet **DRAFT**. Two live rates for the same date are refused, not guessed between. |
| The wrong quantity basis | Every rate carries its basis; W/M takes the greater of metric tons and cubic metres and says which; a minimum charge is applied and said; a weight or volume a rate needs but the shipment lacks is a problem, not zero; an amount that rounds to ₱0.00 is flagged. |
| A missed cutoff or late arrival shows as plain "booked" | Flags are worked out at every page load in Philippine time, whatever the computer's own time zone. |
| A saved cost sheet outlives a rate correction or a cargo correction | Before a rate is corrected or withdrawn, the tool lists the saved sheets that used it. Afterwards each such booking is flagged with the new figure and the line that changed. |
| One thing typed two ways; a mistyped number | Lines, ports, cargo classes and BL numbers are compared without case, spaces or punctuation. A comma is accepted only as a thousands separator: `1,80` is refused, not read as 180. |

### How the book is kept

Every action is one entry in an **append-only log**: there is no edit path and
no delete path. A correction is a new entry that supersedes, and keeps the
original visible. Every status, live rate and cost sheet is derived by
replaying the log; none is stored as a running total. Each entry records the
date the person gives and the time the tool recorded it. A saved cost sheet is
computed by the tool and stored inside its entry, so a later change to the rate
card cannot rewrite it.

Each entry is hashed with SHA-256 over the previous entry's hash and its own
canonical JSON, tagged `iicb-entry-v1`. The tool re-walks the chain on every
load and names the first entry that was changed, removed or moved. While the
chain is broken, or the log fails to replay under the rules, the tool refuses
new entries and the CSV export and shows a red banner. This detects edits to the
file. It cannot stop someone who can write the file from replacing it with
another self-consistent book, so keep a backup elsewhere.

## Who it's for

Philippine MSME shippers and small forwarders sending cargo island to island by
RORO and coastal lines, who today quote from chat threads and find out the
arrastre, wharfage and trucking afterwards.

## The rules it works with

| Rule | What the tool does with it | Source, checked |
|---|---|---|
| Philippine Ports Authority cargo-handling tariffs: there is no single national rate; arrastre and stevedoring are approved port by port. Manila North Port: Memorandum Circulars 018-2025 and 019-2025; adjustments under Administrative Order 02-2018. | Nothing is built in. Each port's arrastre, wharfage and stevedoring is a dated, user-typed row with its source, marked unchecked until the operator confirms it. The North Port figures are on the docs page as an example only. | Reported by PortCalls, [PPA issues increased North Port fees](https://portcalls.com/ppa-issues-increased-north-port-fees-that-take-effect-jan-1) and [PPA approves 20% hike](https://portcalls.com/ppa-approves-20-hike-in-north-port-cargo-passenger-fees/); one source only, the PPA's own site could not be opened. Checked 22 December 2026. |
| Example figures from that report, effective 1 July 2026, Manila North Port: arrastre, container over 10 to 20 ft, loaded ₱1,758 / empty ₱702; over 35 to 40 ft, loaded ₱3,516 / empty ₱1,408; stevedoring over 35 to 40 ft ₱573. | Not shipped in the tool. Shown on the docs page, marked *check current rules*. | As above. |
| Domestic wharfage, and rates for any port other than Manila North Port | **Not collected.** Leave them for the operator to type from the port's own tariff. | No source found, 22 December 2026. |
| Domestic bill of lading | The tool records the BL number the line issues and refuses the same number on two bookings of one line. It does not produce, read or interpret a bill of lading, or the line's terms of carriage. | — |
| Philippine Standard Time, UTC+8, no daylight saving | Cutoffs and "now" are read in this zone. | — |

## Install and run

```sh
git clone https://github.com/sreenivas-sadhu-prabhakara/inter-island-cargo-booking-all-freight.git
cd inter-island-cargo-booking-all-freight
go build -o cargo-book .
./cargo-book            # then open http://127.0.0.1:8080
./cargo-book -addr 127.0.0.1:9000 -data /path/to/book.json
go test ./...
```

Go 1.25 or later, standard library only. It listens on the loopback address and
makes no outbound connection: no telemetry, no update check, no link to any
line or port system.

**Your data.** Everything is in one JSON file (default
`./inter-island-cargo-booking-all-freight-data.json`), written with
permissions `0600`, so only your own user account on this computer (and an
administrator) can read it. It holds the names of your shippers and consignees
and your freight costs. The tool writes nothing else, logs no names, and the CSV
is named `inter-island-bookings.csv`. An empty, cut-off or unreadable data file
is refused at start-up, never opened as a new book.

## Scope and accuracy: what it does not do

- **No tariff ships with it.** Every rate is one you typed. The tool cannot
  tell you a rate is right, only which one it used, from when, and from where.
- It does not work out VAT. Each rate says whether VAT is included, and the
  sheet warns when it adds VAT-inclusive and VAT-exclusive figures together.
- One cargo class per booking. Mixed cargo (pallets and a vehicle) needs one
  booking per class.
- Whether arrastre, wharfage or stevedoring is charged at each end depends on the
  port and the line's terms. The tool makes you say, line by line; it does not
  decide.
- Not covered: storage and demurrage charges at the terminal, insurance or
  valuation charges, documentation fees, fuel surcharges as separate lines
  (enter them inside the freight rate or as a one-off amount and say so), and
  the shipper's own margin.
- It does not book with any line, send anything to a consignee, or track a
  vessel. Every status is what you record.
- The cost sheet and CSV are this tool's own working layouts, not an invoice,
  official receipt, or any form prescribed by the PPA, MARINA or a line.
- The book lives on one computer. Nothing syncs between machines.

Related Open MSME tools: [Volumetric Weight & Carton-Cube Optimizer](https://sreenivas-sadhu-prabhakara.github.io/volumetric-weight-carton-cube-optimizer/),
[Detention & Demurrage Claim Capturer](https://sreenivas-sadhu-prabhakara.github.io/detention-demurrage-claim-capturer/),
[Dispute-Proof ePOD](https://sreenivas-sadhu-prabhakara.github.io/dispute-proof-epod-otp-photo/).

MIT licensed.
