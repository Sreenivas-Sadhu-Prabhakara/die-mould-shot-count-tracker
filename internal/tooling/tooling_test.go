package tooling

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)

type fields = map[string]string

// shop drives a register the way the interface does.
type shop struct {
	t *testing.T
	l Ledger
}

func newShop(t *testing.T) *shop { return &shop{t: t, l: Ledger{Version: Version}} }

func (s *shop) try(in Input) (Entry, error) {
	s.t.Helper()
	if in.By == "" {
		in.By = "Asha"
	}
	next, e, err := s.l.Add(in, now)
	if err == nil {
		s.l = next
	}
	return e, err
}

func (s *shop) add(kind string, tool int, at string, f fields) int {
	s.t.Helper()
	e, err := s.try(Input{Kind: kind, Tool: tool, At: at, Fields: f, Confirm: true})
	if err != nil {
		s.t.Fatalf("%s at %s: %v", kind, at, err)
	}
	return e.ID
}

func (s *shop) refuse(want string, in Input) {
	s.t.Helper()
	before := len(s.l.Entries)
	_, err := s.try(in)
	if err == nil || !strings.Contains(err.Error(), want) {
		s.t.Fatalf("got %v, want a refusal containing %q", err, want)
	}
	if len(s.l.Entries) != before {
		s.t.Fatal("a refused entry was kept")
	}
}

func (s *shop) view(tool int) View {
	s.t.Helper()
	v, err := Replay(s.l.Entries, tool, now)
	if err != nil {
		s.t.Fatal(err)
	}
	return v
}

// mould is a 4-cavity mould, 5,00,000-shot life, ₹8,00,000, 10,000 shots on it.
func mould(change fields) fields {
	f := fields{"code": "M-01", "name": "Cap mould", "type": "Injection mould", "cavities": "4", "life": "5,00,000",
		"basis": Counted, "opening": "10000", "currency": "INR", "cost": "8,00,000", "costFrom": "0", "location": "Rack A1"}
	for k, v := range change {
		f[k] = v
	}
	return f
}

func shots(n string) fields { return fields{"machine": "IMM-1", "basis": "shots", "quantity": n} }

func is(t *testing.T, what string, got *int64, want int64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: not known, want %d", what, want)
	}
	if *got != want {
		t.Fatalf("%s: got %d, want %d", what, *got, want)
	}
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

// 1. Parts are not shots: a 4-cavity mould makes four parts a shot.
func TestPartsAreTurnedIntoShots(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	s.add(KindRun, m, "2026-12-02T18:00", fields{"machine": "IMM-1", "basis": "parts", "quantity": "40,001"})
	is(t, "40,001 parts from 4 cavities, the last shot part-filled", s.view(m).Count, 10000+10001)
	// One cavity blocked: the same parts take more shots.
	s.add(KindRun, m, "2026-12-03T18:00", fields{"machine": "IMM-1", "basis": "parts", "quantity": "30000", "cavities": "3"})
	v := s.view(m)
	is(t, "count", v.Count, 20001+10000)
	if v.FromParts != 20001 {
		t.Fatalf("shots worked out from parts: got %d", v.FromParts)
	}
	if !strings.Contains(v.Cost.PerPartNow, "3 of 4") {
		t.Fatalf("cost per part ignores the blocked cavity: %q", v.Cost.PerPartNow)
	}
	s.refuse("has only 4", Input{Kind: KindRun, Tool: m, At: "2026-12-04T18:00", Fields: fields{"machine": "x", "basis": "shots", "quantity": "5", "cavities": "5"}})
	s.refuse("fill this in", Input{Kind: KindRun, Tool: m, At: "2026-12-04T18:00", Fields: fields{"machine": "x", "quantity": "5"}})
}

// 2. A tool whose earlier shots nobody counted must not look young.
func TestUnknownCountIsNeverGreen(t *testing.T) {
	s := newShop(t)
	s.refuse("not known", Input{Kind: KindTool, At: "2026-12-01T08:00", Fields: mould(fields{"opening": ""})})
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(fields{"basis": Unknown, "opening": ""}))
	p := s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Clean vents", "interval": "50000"})
	s.add(KindRun, m, "2026-12-02T18:00", shots("1000"))
	v := s.view(m)
	if v.Count != nil || v.LifeLeft != nil || v.Cost.Rate != "" {
		t.Fatalf("figures invented for an unknown count: %+v", v)
	}
	if v.Level != Red || v.Plans[0].Since != nil {
		t.Fatalf("maintenance with no record and no count must read as due: %+v", v.Plans)
	}
	// Once the job is done here, the shots since it are known.
	s.add(KindWork, m, "2026-12-03T18:00", fields{"plan": itoa(p), "what": "Cleaned"})
	s.add(KindRun, m, "2026-12-04T18:00", shots("700"))
	v = s.view(m)
	is(t, "since", v.Plans[0].Since, 700)
	if v.Level != Amber {
		t.Fatalf("the unknown life must still show: %+v", v.Flags)
	}
	// Shots made here alone can prove the life is over.
	s.add(KindRun, m, "2026-12-05T18:00", shots("499000"))
	if v = s.view(m); v.Flags[0].Level != Red {
		t.Fatalf("life passed but not red: %+v", v.Flags)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// 3. Thresholds: the exact edges of due soon, due and overdue.
func TestMaintenanceThresholds(t *testing.T) {
	for _, c := range []struct {
		run, level, text string
	}{
		{"44999", Green, "due in 5,001"},
		{"45000", Amber, "due in 5,000"},
		{"49999", Amber, "due in 1 shot"},
		{"50000", Red, "due now"},
		{"50001", Red, "overdue by 1 shot"},
	} {
		s := newShop(t)
		m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
		s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Clean vents", "interval": "50000", "since": "0"})
		s.add(KindRun, m, "2026-12-02T18:00", shots(c.run))
		v := s.view(m)
		if v.Plans[0].Level != c.level || !strings.Contains(v.Flags[0].Text, c.text) {
			t.Errorf("after %s: %s %q", c.run, v.Plans[0].Level, v.Flags[0].Text)
		}
	}
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	if v := s.view(m); v.Level != Amber || !strings.Contains(v.Flags[0].Text, "No maintenance plan") {
		t.Fatalf("a tool with no plan reads as fine: %+v", v.Flags)
	}
	// No record of the job ever being done: every shot on the tool counts.
	s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Polish", "interval": "9000"})
	if v := s.view(m); *v.Plans[0].Since != 10000 || v.Level != Red {
		t.Fatalf("never-done maintenance: %+v", v.Plans[0])
	}
	s.refuse("more than the tool has made", Input{Kind: KindPlan, Tool: m, At: "2026-12-01T08:00", Fields: fields{"title": "Weld", "interval": "9000", "since": "10001"}})
}

// 4. A run typed in late gives the same figures as one typed in on the day.
func TestLateEntriesReplayInOrder(t *testing.T) {
	type step struct {
		kind, at string
		f        fields
	}
	build := func(steps []step) View {
		s := newShop(t)
		m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
		p := s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Clean vents", "interval": "50000", "since": "0"})
		for _, st := range steps {
			if st.kind == KindWork {
				st.f = fields{"plan": itoa(p), "what": "Cleaned", "cost": "1500.50"}
			}
			s.add(st.kind, m, st.at, st.f)
		}
		return s.view(m)
	}
	run1 := step{KindRun, "2026-12-02T18:00", shots("30000")}
	run2 := step{KindRun, "2026-12-05T18:00", shots("25000")}
	pm := step{KindWork, "2026-12-06T09:00", nil}
	revise := step{KindRevise, "2026-12-07T09:00", fields{"life": "600000", "addCost": "100000", "why": "New cavity inserts"}}
	run3 := step{KindRun, "2026-12-08T18:00", shots("2000")}
	want := build([]step{run1, run2, pm, revise, run3})
	is(t, "shots since maintenance", want.Plans[0].Since, 2000)
	is(t, "count", want.Count, 67000)
	for _, order := range [][]step{{run2, pm, run3, revise, run1}, {revise, run3, pm, run2, run1}, {run3, pm, run1, revise, run2}} {
		got := build(order)
		for i := range got.History { // the numbers differ by design; the figures must not
			got.History[i].Entry = want.History[i].Entry
		}
		a, _ := json.Marshal(want)
		b, _ := json.Marshal(got)
		if string(a) != string(b) {
			t.Fatalf("order changed the figures:\n%s\n%s", a, b)
		}
	}
}

// 5. A counter on the tool: the difference between readings is what counts, so
// a run nobody wrote down is still in the total.
func TestCounterReadings(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(fields{"counterStart": "500"}))
	p := s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Clean vents", "interval": "50000", "since": "0"})
	read := func(n string) fields { return fields{"machine": "IMM-1", "reading": n} }
	s.add(KindRun, m, "2026-12-02T18:00", read("1500"))
	s.add(KindRun, m, "2026-12-06T18:00", read("9500"))
	is(t, "count", s.view(m).Count, 19000)
	s.add(KindRun, m, "2026-12-04T18:00", read("4000")) // late: splits the gap, adds nothing
	is(t, "count after a late reading", s.view(m).Count, 19000)

	s.refuse("cannot then read", Input{Kind: KindRun, Tool: m, At: "2026-12-07T18:00", Fields: read("950")})
	s.refuse("cannot then read", Input{Kind: KindRun, Tool: m, At: "2026-12-03T18:00", Fields: read("5000")})
	s.refuse("has not moved", Input{Kind: KindRun, Tool: m, At: "2026-12-07T18:00", Fields: read("9500")})

	// Maintenance read at the counter counts the shots up to it as before the job.
	s.add(KindWork, m, "2026-12-08T10:00", fields{"plan": itoa(p), "what": "Cleaned", "reading": "10000"})
	s.add(KindRun, m, "2026-12-09T18:00", fields{"machine": "IMM-1", "reading": "300", "oldLast": "10200", "newStart": "100"})
	v := s.view(m)
	is(t, "count across a counter change", v.Count, 19500+200+200)
	is(t, "since", v.Plans[0].Since, 400)
	s.refuse("a counter cannot be added or taken away", Input{Kind: KindTool, Replace: m, Reason: "x", At: "2026-12-01T08:00", Fields: mould(nil)})
}

// 6. Cost per shot, against figures worked by hand.
func TestCostPerShot(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	s.add(KindRun, m, "2026-12-02T18:00", shots("90000"))
	c := s.view(m).Cost
	same(t, "rate", c.Rate, "₹1.6000")             // 8,00,000 ÷ 5,00,000
	same(t, "per part", c.PerPart, "₹0.4000")      // ÷ 4 cavities
	same(t, "spread", c.Recovered, "₹1,60,000.00") // 1,00,000 × 1.60
	same(t, "balance", c.Balance, "₹6,40,000.00")

	if c.UpkeepRate != "" || c.AllIn != "" {
		t.Fatalf("no jobs recorded, yet upkeep is shown as nothing: %+v", c)
	}
	s.add(KindWork, m, "2026-12-03T18:00", fields{"plan": "repair", "what": "Weld gate", "cost": "4500"})
	s.add(KindWork, m, "2026-12-04T18:00", fields{"plan": "repair", "what": "Polish"})
	c = s.view(m).Cost
	same(t, "upkeep per shot", c.UpkeepRate, "₹0.0500") // 4,500 ÷ 90,000
	same(t, "all in", c.AllIn, "₹1.6500")
	if c.NoCost != 1 || c.Jobs != 2 {
		t.Fatalf("a job without a cost is not the same as a free one: %+v", c)
	}

	// Refurbished: past shots keep their cost, the rest is spread afresh.
	s.refuse("total life", Input{Kind: KindRevise, Tool: m, At: "2026-12-05T18:00", Fields: fields{"life": "100000", "why": "x"}})
	s.add(KindRevise, m, "2026-12-05T18:00", fields{"life": "600000", "addCost": "110000", "why": "New inserts"})
	c = s.view(m).Cost
	same(t, "rate after refurbishment", c.Rate, "₹1.5000") // (6,40,000 + 1,10,000) ÷ 5,00,000
	same(t, "spread so far is unchanged", c.Recovered, "₹1,60,000.00")

	s.add(KindRun, m, "2026-12-06T18:00", shots("520000"))
	v := s.view(m)
	same(t, "nothing left to charge past the life", v.Cost.Rate, "₹0.0000")
	same(t, "balance", v.Cost.Balance, "₹0.00")
	if v.Level != Red {
		t.Fatal("past its life but not red")
	}
}

func TestCostOfAUsedToolAndOfOneScrappedEarly(t *testing.T) {
	s := newShop(t)
	// Bought at 2,00,000 shots: the price buys the remaining 3,00,000 only.
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(fields{"opening": "200000", "costFrom": "200000", "cost": "100000"}))
	same(t, "rate rounds half up", s.view(m).Cost.Rate, "₹0.3333")
	s.add(KindRun, m, "2026-12-02T18:00", shots("60000"))
	s.add(KindRetire, m, "2026-12-03T18:00", fields{"outcome": "scrapped"})
	c := s.view(m).Cost
	same(t, "left unspread", c.Balance, "₹80,000.00")
	same(t, "what a shot really cost", c.Final, "₹1.6667") // 1,00,000 ÷ 60,000
	s.refuse("was retired before", Input{Kind: KindRun, Tool: m, At: "2026-12-04T18:00", Fields: shots("5")})

	for what, change := range map[string]fields{"cost is not recorded": {"cost": "", "code": "A"}, "life is not set": {"life": "", "code": "B"}, "not known": {"basis": Unknown, "opening": "", "code": "C"}} {
		c := s.view(s.add(KindTool, 0, "2026-12-01T08:00", mould(change))).Cost
		if c.Rate != "" || c.Balance != "" || !strings.Contains(c.Missing, what) {
			t.Errorf("%s: %+v", what, c)
		}
	}
}

// 7. The recorded place is only as good as the last person to confirm it.
func TestLocationSaysWhenItIsStale(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-09-01T18:00", mould(nil))
	if v := s.view(m); !strings.Contains(v.LocationBad, "112 days") {
		t.Fatalf("stale place not flagged: %q", v.LocationBad)
	}
	s.add(KindMove, m, "2026-12-01T18:00", fields{"location": "Rack B2"})
	if v := s.view(m); v.LocationBad != "" || v.Location != "Rack B2" {
		t.Fatalf("%+v", v)
	}
	s.add(KindRun, m, "2026-12-02T18:00", shots("10"))
	if v := s.view(m); !strings.Contains(v.LocationBad, "IMM-1") {
		t.Fatalf("it ran since, so the rack is a guess: %q", v.LocationBad)
	}
	run := shots("10")
	run["location"] = "Rack C3"
	s.add(KindRun, m, "2026-12-03T18:00", run)
	s.add(KindMove, m, "2026-11-01T18:00", fields{"location": "Toolroom"}) // recorded late, long superseded
	if v := s.view(m); v.LocationBad != "" || v.Location != "Rack C3" {
		t.Fatalf("%+v", v)
	}
}

// 8. Corrections leave the original in sight, and loosening a plan does not
// turn a late job into a punctual one.
func TestCorrectionsKeepTheOriginal(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	p := s.add(KindPlan, m, "2026-12-01T08:00", fields{"title": "Clean vents", "interval": "50000", "since": "0"})
	r := s.add(KindRun, m, "2026-12-02T18:00", shots("66000"))
	s.refuse("say why", Input{Kind: KindRun, Tool: m, Replace: r, At: "2026-12-02T18:00", Fields: shots("60000")})
	if _, err := s.try(Input{Kind: KindRun, Tool: m, Replace: r, Reason: "misread", At: "2026-12-02T18:00", Fields: shots("60000")}); err != nil {
		t.Fatal(err)
	}
	s.add(KindWork, m, "2026-12-03T18:00", fields{"plan": itoa(p), "what": "Cleaned"})
	if _, err := s.try(Input{Kind: KindPlan, Tool: m, Replace: p, Reason: "toolmaker agreed", At: "2026-12-01T08:00", Fields: fields{"title": "Clean vents", "interval": "100000", "since": "0"}}); err != nil {
		t.Fatal(err)
	}
	v := s.view(m)
	is(t, "count", v.Count, 70000)
	var replaced, late bool
	for _, row := range v.History {
		replaced = replaced || row.State == "replaced" && strings.Contains(row.Text, "66,000")
		late = late || row.Entry.Kind == KindWork && strings.Contains(row.Text, "10,000 late")
	}
	if !replaced || !late {
		t.Fatalf("history lost something: replaced shown %v, late kept %v", replaced, late)
	}
	if !strings.Contains(v.Plans[0].Changed, "50,000 to 1,00,000") {
		t.Fatalf("the looser interval is not shown: %q", v.Plans[0].Changed)
	}
	if _, err := s.try(Input{Kind: KindRun, Tool: m, Replace: r, Void: true, Reason: "wrong mould"}); err != nil {
		t.Fatal(err)
	}
	is(t, "count after removal", s.view(m).Count, 10000)
	s.refuse("removed already", Input{Kind: KindRun, Tool: m, Replace: r, Void: true, Reason: "again"})
	s.refuse("retire it instead", Input{Kind: KindTool, Replace: m, Void: true, Reason: "x"})
	if err := s.l.Check(now); err != nil {
		t.Fatal(err)
	}
}

// 9. Slips: an extra digit, the same run twice, a future date, 2.5 lakh typed oddly.
func TestSlipsAreQuestioned(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	ask := func(at, n string) error {
		_, _, err := s.l.Add(Input{Kind: KindRun, Tool: m, By: "Asha", At: at, Fields: shots(n)}, now)
		return err
	}
	var confirm NeedsConfirm
	if err := ask("2026-12-02T18:00", "125001"); !errors.As(err, &confirm) {
		t.Fatalf("a quarter of the life in one run passed: %v", err)
	}
	for _, at := range []string{"2026-12-02T18:00", "2026-12-03T18:00", "2026-12-04T18:00"} {
		s.add(KindRun, m, at, shots("5000"))
	}
	if err := ask("2026-12-05T18:00", "50000"); !errors.As(err, &confirm) {
		t.Fatalf("ten times the usual run passed: %v", err)
	}
	if err := ask("2026-12-05T18:00", "15000"); err != nil {
		t.Fatal(err)
	}
	if err := ask("2026-12-04T18:00", "5000"); !errors.As(err, &confirm) {
		t.Fatalf("the same run twice passed: %v", err)
	}
	s.refuse("future", Input{Kind: KindRun, Tool: m, At: "2026-12-23T18:00", Fields: shots("5")})
	s.refuse("already in it", Input{Kind: KindRun, Tool: m, At: "2026-11-30T18:00", Fields: shots("5")})
	s.refuse("already on the register", Input{Kind: KindTool, At: "2026-12-01T08:00", Fields: mould(fields{"code": "m-01"})})
	s.refuse("not a field", Input{Kind: KindMove, Tool: m, At: "2026-12-05T18:00", Fields: fields{"location": "x", "loction": "y"}})
	s.refuse("your name", Input{Kind: KindMove, Tool: m, By: " ", At: "2026-12-05T18:00", Fields: fields{"location": "x"}})
}

func TestNumbersAsTyped(t *testing.T) {
	for in, want := range map[string]int64{"250000": 250000, "2,50,000": 250000, "250,000": 250000, "0": 0} {
		if got, err := parseCount(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"", "2,5", "250.000", "-5", "1e5", "2,50", "99999999999", "2 50"} {
		if got, err := parseCount(in); err == nil {
			t.Errorf("%q read as %d", in, got)
		}
	}
	for in, want := range map[string]int64{"1,250.5": 125050, "0.07": 7, "8,00,000": 80000000} {
		if got, err := parseMoney(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"1.234", ".", "5.", "1.-1", "-2"} {
		if got, err := parseMoney(in); err == nil {
			t.Errorf("%q read as %d", in, got)
		}
	}
	same(t, "rupees", FormatMoney(1234567890, "INR"), "₹1,23,45,678.90")
	same(t, "pesos", FormatMoney(1234567890, "PHP"), "₱12,345,678.90")
}

func TestDamagedRegisterIsRefused(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	s.add(KindRun, m, "2026-12-02T18:00", shots("5000"))
	s.add(KindRun, m, "2026-12-03T18:00", shots("5000"))
	missing := Ledger{Version: 1, Entries: []Entry{s.l.Entries[0], s.l.Entries[2]}}
	empty := Ledger{Version: 1, Entries: []Entry{{Seq: 1, ID: 1, Tool: 1, Kind: KindTool, At: "2026-12-01T08:00", RecordedAt: "2026-12-01T08:00:00"}}}
	for name, l := range map[string]Ledger{"missing line": missing, "no registration": empty, "newer layout": {Version: 2}} {
		if l.Check(now) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A run on the machine a tool is kept at confirms the place on that day, and no
// longer than any other sighting does.
func TestAToolKeptAtItsMachineGoesStaleToo(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-01-01T18:00", mould(fields{"location": "IMM-1"}))
	s.add(KindRun, m, "2026-12-01T18:00", shots("10"))
	if v := s.view(m); v.LocationBad != "" {
		t.Fatalf("seen there three weeks ago: %q", v.LocationBad)
	}
	s = newShop(t)
	m = s.add(KindTool, 0, "2026-01-01T18:00", mould(fields{"location": "IMM-1"}))
	s.add(KindRun, m, "2026-09-01T18:00", shots("10"))
	if v := s.view(m); !strings.Contains(v.LocationBad, "112 days") {
		t.Fatalf("nobody has seen it since 1 September: %q", v.LocationBad)
	}
}

// Shots worked out from parts keep the cavities they were divided by. Changing
// the cavities later must say so, or half the shots can go missing unnoticed.
func TestChangedCavitiesPointAtTheRunsTheyLeaveWrong(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(fields{"cavities": "8"}))
	fix := Input{Kind: KindTool, Replace: m, Reason: "it has 4", At: "2026-12-01T08:00", Fields: mould(nil)}
	if _, _, err := s.l.Add(Input{Kind: KindTool, Replace: m, Reason: "it has 4", By: "Asha", At: fix.At, Fields: fix.Fields}, now); err != nil {
		t.Fatalf("no run depends on it yet: %v", err)
	}
	s.add(KindRun, m, "2026-12-02T18:00", fields{"machine": "IMM-1", "basis": "parts", "quantity": "80000"})
	var confirm NeedsConfirm
	if _, err := s.try(fix); !errors.As(err, &confirm) || !strings.Contains(confirm.Msg, "1 run ") {
		t.Fatalf("10,000 shots stand where 20,000 were made, and nothing is said: %v", err)
	}
}

// A plan's "shots since" is what the user says was true at its start. A run
// from before that, typed later, is not in the figure unless the user puts it in.
func TestARunBeforeAPlansFigureIsQuestioned(t *testing.T) {
	s := newShop(t)
	m := s.add(KindTool, 0, "2026-12-01T08:00", mould(nil))
	p := s.add(KindPlan, m, "2026-12-10T08:00", fields{"title": "Clean vents", "interval": "5000", "since": "3000"})
	run := Input{Kind: KindRun, Tool: m, At: "2026-12-08T18:00", Fields: shots("4000")}
	var confirm NeedsConfirm
	if _, err := s.try(run); !errors.As(err, &confirm) || !strings.Contains(confirm.Msg, "Clean vents") {
		t.Fatalf("4,000 shots left out of the plan, and nothing is said: %v", err)
	}
	// Once the job has been done after that, the old figure no longer matters.
	s.add(KindWork, m, "2026-12-11T08:00", fields{"plan": itoa(p), "what": "Cleaned"})
	if _, err := s.try(run); err != nil {
		t.Fatal(err)
	}
}
