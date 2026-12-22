package tooling

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"
)

// This tool's own conventions, printed in the interface and the README.
const (
	NearLifePercent = 90 // a tool past this share of its rated life is flagged
	StaleDays       = 90 // a location nobody has confirmed for longer is flagged
)

// Flag levels, worst first.
const (
	Red   = "red"
	Amber = "amber"
	Green = "green"
)

// Flag is one thing the user should know about a tool.
type Flag struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// PlanView is a maintenance plan with its standing.
type PlanView struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Interval int64  `json:"interval"`
	Lead     int64  `json:"lead"`
	Since    *int64 `json:"since"` // nil when not known
	Left     *int64 `json:"left"`  // negative once overdue
	Level    string `json:"level"`
	LastDone string `json:"lastDone,omitempty"`
	Changed  string `json:"changed,omitempty"` // how the plan differs from the one it replaced
}

// CostView is what the tool costs per shot. Amounts are written out, because
// they are worked exactly and rounded only here.
type CostView struct {
	Missing    string `json:"missing,omitempty"` // why there is no tool cost per shot
	Basis      string `json:"basis,omitempty"`
	Rate       string `json:"rate,omitempty"`      // tool cost per shot now
	PerPart    string `json:"perPart,omitempty"`   // the same per part, every cavity running
	PerPartNow string `json:"partNow,omitempty"`   // the same at the cavities of the last run, when fewer
	Total      string `json:"total,omitempty"`     // all cost put into the tool
	Recovered  string `json:"recovered,omitempty"` // spread over shots so far
	Balance    string `json:"balance,omitempty"`   // still to spread
	Upkeep     string `json:"upkeep,omitempty"`    // maintenance and repairs recorded here
	UpkeepRate string `json:"upkeepRate,omitempty"`
	AllIn      string `json:"allIn,omitempty"` // tool cost plus upkeep per shot
	NoCost     int    `json:"noCost"`          // jobs recorded without a cost
	Jobs       int    `json:"jobs"`
	Final      string `json:"final,omitempty"` // whole cost over the shots it really made, once retired
}

// Row is one line of the history, in the order things happened.
type Row struct {
	Entry    Entry  `json:"entry"`
	Text     string `json:"text"`
	Shots    *int64 `json:"shots"` // shots this entry added
	Count    *int64 `json:"count"` // the tool's count after it; nil when not known
	Cost     string `json:"cost,omitempty"`
	State    string `json:"state"` // current, replaced or removed
	LateDays int    `json:"lateDays"`
	Level    string `json:"level,omitempty"` // for maintenance: on time or late
}

// View is everything worked out about one tool.
type View struct {
	ID          int           `json:"id"`
	Reg         *Registration `json:"reg"`
	OpeningAt   string        `json:"openingAt"`
	Removed     bool          `json:"removed"`
	Retired     string        `json:"retired,omitempty"`
	Logged      int64         `json:"logged"`    // shots recorded here
	FromParts   int64         `json:"fromParts"` // of those, worked out from a count of parts
	Count       *int64        `json:"count"`     // opening count plus logged
	Life        *int64        `json:"life"`
	LifeLeft    *int64        `json:"lifeLeft"`
	LifeText    string        `json:"lifeText"`
	Counter     *int64        `json:"counter"`
	LastRun     string        `json:"lastRun,omitempty"`
	LastMachine string        `json:"lastMachine,omitempty"`
	Location    string        `json:"location"`
	LocatedAt   string        `json:"locatedAt"`
	LocatedBy   string        `json:"locatedBy"`
	LocationBad string        `json:"locationNote,omitempty"`
	Level       string        `json:"level"`
	Flags       []Flag        `json:"flags"`
	Plans       []PlanView    `json:"plans"`
	Cost        CostView      `json:"cost"`
	History     []Row         `json:"history"`
}

// spread is the cost of the tool being used up by its shots. A revision closes
// one stretch and opens the next with whatever balance is left, so shots
// already made keep the cost they carried at the time.
type spread struct {
	from, life int64    // the stretch covers shots from..life
	open       *big.Rat // balance at from, in minor units
}

func (s spread) rate() *big.Rat {
	if s.life <= s.from {
		return new(big.Rat)
	}
	return new(big.Rat).Quo(s.open, new(big.Rat).SetInt64(s.life-s.from))
}

func (s spread) balance(count int64) *big.Rat {
	used := min(count, s.life) - s.from
	if used < 0 {
		used = 0
	}
	return new(big.Rat).Sub(s.open, new(big.Rat).Mul(s.rate(), new(big.Rat).SetInt64(used)))
}

// Replay works out a tool's standing from its entries alone. Entries count in
// the order things happened, not the order they were typed, so a run recorded
// late gives the same figures as one recorded on the day.
func Replay(entries []Entry, tool int, now time.Time) (View, error) {
	current := latest(entries, tool)
	first, ok := current[tool]
	if !ok {
		return View{}, fmt.Errorf("there is no tool #%d", tool)
	}
	v := View{ID: tool, Removed: first.Void, Plans: []PlanView{}, Flags: []Flag{}}
	for _, e := range entries { // a removed registration still names the tool in its history
		if e.ID == tool && e.Reg != nil {
			v.Reg = e.Reg
		}
	}
	reg := v.Reg
	cur := reg.Currency
	num := func(n int64) string { return FormatCount(n, cur) }

	var events []Entry
	for _, e := range current {
		if !e.Void && e.Kind != KindTool {
			events = append(events, e)
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].At != events[j].At {
			return events[i].At < events[j].At
		}
		return events[i].ID < events[j].ID
	})

	rows := map[int]*Row{} // by Seq
	known := reg.Basis != Unknown
	count := func() *int64 {
		if !known {
			return nil
		}
		n := reg.Opening + v.Logged
		return &n
	}
	v.OpeningAt, v.Life = first.At, reg.Life
	v.Location, v.LocatedAt, v.LocatedBy = reg.Location, first.At, first.By
	rows[first.Seq] = &Row{Count: count()}

	var cost *spread
	var total int64
	if reg.Cost != nil {
		total = *reg.Cost
		if known && reg.Life != nil {
			cost = &spread{from: reg.CostFrom, life: *reg.Life, open: new(big.Rat).SetInt64(total)}
		}
	}
	counter := reg.CounterStart
	plans := map[int]*PlanView{}
	var order []int
	var upkeep, lastCavities int64
	lastCavities = reg.Cavities

	for _, e := range events {
		if e.At < first.At {
			return View{}, fmt.Errorf("%s is before the count on this tool was taken (%s), so those shots are already in it", showStamp(e.At), showStamp(first.At))
		}
		if v.Retired != "" {
			return View{}, fmt.Errorf("this tool was retired before %s: remove that entry first if it is still in use", showStamp(e.At))
		}
		row := &Row{}
		rows[e.Seq] = row
		shots, err := e.shots(&counter)
		if err != nil {
			return View{}, err
		}
		if e.Kind == KindRun || shots > 0 {
			v.Logged += shots
			row.Shots = &shots
			for _, p := range plans {
				if p.Since != nil {
					*p.Since += shots
				}
			}
		}
		switch e.Kind {
		case KindRun:
			v.LastRun, v.LastMachine = e.At, e.Run.Machine
			lastCavities = e.Run.Cavities
			if e.Run.Parts > 0 {
				v.FromParts += shots
			}
			if e.Run.Location != "" {
				v.Location, v.LocatedAt, v.LocatedBy = e.Run.Location, e.At, e.By
			}
		case KindPlan:
			p := &PlanView{ID: e.ID, Title: e.Plan.Title, Interval: e.Plan.Interval, Lead: e.Plan.Lead, Since: count()}
			if e.Plan.Since != nil {
				since := *e.Plan.Since
				p.Since = &since
			}
			plans[e.ID] = p
			order = append(order, e.ID)
		case KindWork:
			v.Cost.Jobs++
			if e.Work.Cost != nil {
				upkeep += *e.Work.Cost
				row.Cost = FormatMoney(*e.Work.Cost, cur)
			} else {
				v.Cost.NoCost++
			}
			if e.Work.Plan != 0 && !current[e.Work.Plan].Void {
				p := plans[e.Work.Plan]
				if p == nil {
					return View{}, fmt.Errorf("the plan %q starts after %s: correct the plan's date first", e.Work.Title, showStamp(e.At))
				}
				row.Text, row.Level = lateness(p.Since, e.Work.Interval, num)
				zero := int64(0)
				p.Since, p.LastDone = &zero, e.At
			}
		case KindMove:
			v.Location, v.LocatedAt, v.LocatedBy = e.Move.Location, e.At, e.By
		case KindRevise:
			life := e.Revise.Life
			v.Life = &life
			total += e.Revise.AddCost
			row.Cost = ""
			if e.Revise.AddCost > 0 {
				row.Cost = FormatMoney(e.Revise.AddCost, cur)
			}
			if n := count(); cost != nil && n != nil {
				at := max(*n, cost.from)
				cost = &spread{from: at, life: life, open: new(big.Rat).Add(cost.balance(*n), new(big.Rat).SetInt64(e.Revise.AddCost))}
			}
		case KindRetire:
			v.Retired = e.Retire.Outcome + " " + showStamp(e.At)
		}
		row.Count = count()
	}
	v.Count = count()
	if reg.HasCounter {
		v.Counter = &counter
	}

	for _, id := range order {
		p := plans[id]
		p.Changed = planChange(entries, id, num)
		v.Plans = append(v.Plans, *p)
	}
	v.flag(num)
	v.locate(wall(now))
	v.price(cost, total, upkeep, lastCavities)
	v.history(entries, current, rows, num)
	return v, nil
}

// shots works out what an entry added, and moves the counter on.
func (e Entry) shots(counter *int64) (int64, error) {
	var m *Meter
	if e.Run != nil {
		m = e.Run.Meter
	} else if e.Work != nil {
		m = e.Work.Meter
	}
	if m == nil {
		if e.Run != nil {
			return e.Run.Shots, nil
		}
		return 0, nil
	}
	before, end := *counter, m.Reading
	*counter = m.Reading
	if m.OldLast != nil {
		if *m.OldLast < before || m.Reading < m.NewStart {
			return 0, fmt.Errorf("the counter change on %s does not add up: the old counter had reached %d, and the new one cannot read less than it started at", showStamp(e.At), before)
		}
		return *m.OldLast - before + m.Reading - m.NewStart, nil
	}
	if end < before {
		return 0, fmt.Errorf("the counter read %d before %s, and cannot then read %d: check the figure and the time, or record that the counter was changed", before, showStamp(e.At), end)
	}
	if end == before && e.Kind == KindRun {
		return 0, fmt.Errorf("the counter has not moved from %d. If the tool ran, the counter is stuck: record a counter change and add the shots it missed to the old counter's last reading", before)
	}
	return end - before, nil
}

// lateness compares a finished job with the interval in force when it was recorded.
func lateness(since *int64, interval int64, num func(int64) string) (string, string) {
	switch {
	case since == nil:
		return "shots since the last one not known", Amber
	case *since > interval:
		return fmt.Sprintf("done after %s shots, %s late", num(*since), num(*since-interval)), Red
	}
	return fmt.Sprintf("done after %s shots, on time (every %s)", num(*since), num(interval)), Green
}

// planChange says how the plan now in force differs from the version before it.
func planChange(entries []Entry, id int, num func(int64) string) string {
	var was, is Entry
	for _, e := range entries {
		if e.ID == id {
			was, is = is, e
		}
	}
	if was.Plan == nil || is.Plan == nil || was.Plan.Interval == is.Plan.Interval {
		return ""
	}
	return fmt.Sprintf("interval changed from %s to %s by %s on %s: %s", num(was.Plan.Interval), num(is.Plan.Interval), is.By, is.RecordedAt[:10], is.Reason)
}

// flag judges the plans and the life. A figure that is not known is never green.
func (v *View) flag(num func(int64) string) {
	some := func(n int64) string {
		if n == 1 {
			return "1 shot"
		}
		return num(n) + " shots"
	}
	add := func(level, text string) { v.Flags = append(v.Flags, Flag{level, text}) }
	for i := range v.Plans {
		p := &v.Plans[i]
		if p.Since == nil {
			p.Level = Red
			add(Red, p.Title+": no record of when it was last done, and the count is not known. Treat it as due")
			continue
		}
		left := p.Interval - *p.Since
		p.Left = &left
		switch {
		case left < 0:
			p.Level = Red
			add(Red, fmt.Sprintf("%s: overdue by %s", p.Title, some(-left)))
		case left == 0:
			p.Level = Red
			add(Red, p.Title+": due now")
		case left <= p.Lead:
			p.Level = Amber
			add(Amber, fmt.Sprintf("%s: due in %s", p.Title, some(left)))
		default:
			p.Level = Green
			add(Green, fmt.Sprintf("%s: due in %s", p.Title, some(left)))
		}
	}
	if len(v.Plans) == 0 {
		add(Amber, "No maintenance plan, so nothing here will warn you")
	}

	switch {
	case v.Life == nil:
		v.LifeText = "rated life not set"
		add(Amber, "Rated life not set")
	case v.Count == nil && v.Logged < *v.Life:
		v.LifeText = "life left not known"
		add(Amber, "Life left not known: shots before registration were not counted")
	default:
		n := v.Logged
		if v.Count != nil {
			n = *v.Count
			left := *v.Life - n
			v.LifeLeft = &left
		}
		v.LifeText = fmt.Sprintf("%d%% of rated life used", percent(n, *v.Life))
		switch {
		case n >= *v.Life:
			add(Red, fmt.Sprintf("Rated life of %s shots used up", num(*v.Life)))
		case n*100 >= *v.Life*NearLifePercent:
			add(Amber, fmt.Sprintf("Near the end of its rated life: %s left", some(*v.Life-n)))
		}
	}

	v.Level = Green
	rank := map[string]int{Red: 0, Amber: 1, Green: 2}
	sort.SliceStable(v.Flags, func(i, j int) bool { return rank[v.Flags[i].Level] < rank[v.Flags[j].Level] })
	if len(v.Flags) > 0 {
		v.Level = v.Flags[0].Level
	}
}

// percent rounds down, so 99.9% never shows as 100%.
func percent(part, whole int64) int64 { return part * 100 / whole }

// locate says when the recorded place should not be trusted.
func (v *View) locate(now time.Time) {
	seen, _ := parseStamp(max(v.LocatedAt, v.LastRun)) // a run on the machine it is kept at confirms the place
	days := int(now.Sub(seen).Hours() / 24)
	switch {
	case v.Retired != "":
	case v.LastRun > v.LocatedAt && !strings.EqualFold(v.Location, v.LastMachine):
		v.LocationBad = fmt.Sprintf("Ran on %s on %s, after this place was recorded. Check where it is now", v.LastMachine, showStamp(v.LastRun))
	case days > StaleDays:
		v.LocationBad = fmt.Sprintf("Nobody has confirmed this for %d days", days)
	}
}

func (v *View) price(cost *spread, total, upkeep, lastCavities int64) {
	reg, c := v.Reg, &v.Cost
	cur := reg.Currency
	var upkeepRate *big.Rat
	if c.Jobs > c.NoCost { // no cost recorded is not a cost of nothing
		c.Upkeep = FormatMoney(upkeep, cur)
		if v.Logged > 0 {
			upkeepRate = big.NewRat(upkeep, v.Logged)
			c.UpkeepRate = formatRate(upkeepRate, cur)
		}
	}
	switch {
	case reg.Cost == nil:
		c.Missing = "the tool's cost is not recorded"
	case v.Life == nil:
		c.Missing = "the rated life is not set"
	case cost == nil:
		c.Missing = "the shots already on the tool are not known"
	}
	if c.Missing != "" {
		if reg.Cost != nil {
			c.Total = FormatMoney(total, cur)
		}
		return
	}

	n := *v.Count
	rate, balance := cost.rate(), cost.balance(n)
	if n >= cost.life {
		rate = new(big.Rat)
	}
	left := roundMinor(balance)
	c.Total, c.Balance, c.Recovered = FormatMoney(total, cur), FormatMoney(left, cur), FormatMoney(total-left, cur)
	if v.Retired != "" {
		if made := n - reg.CostFrom; made > 0 {
			c.Final = formatRate(big.NewRat(total, made), cur)
		}
		return
	}
	switch {
	case left == 0:
		c.Basis = "The whole cost has been spread. Further shots carry no tool cost"
	case n >= cost.life:
		c.Basis = "The rated life is used up with this balance still unspread. Record a new life if the tool goes on"
	default:
		c.Basis = fmt.Sprintf("%s spread over %s shots, from %s to %s", FormatMoney(roundMinor(cost.open), cur), FormatCount(cost.life-cost.from, cur), FormatCount(cost.from, cur), FormatCount(cost.life, cur))
	}
	c.Rate = formatRate(rate, cur)
	per := func(cavities int64) string {
		return formatRate(new(big.Rat).Quo(rate, new(big.Rat).SetInt64(cavities)), cur)
	}
	c.PerPart = per(reg.Cavities)
	if lastCavities < reg.Cavities {
		c.PerPartNow = fmt.Sprintf("%s at the %d of %d cavities last run", per(lastCavities), lastCavities, reg.Cavities)
	}
	if upkeepRate != nil {
		c.AllIn = formatRate(new(big.Rat).Add(rate, upkeepRate), cur)
	}
}

// history lists every version of every entry, so a correction can be seen
// beside what it corrected.
func (v *View) history(entries []Entry, current map[int]Entry, rows map[int]*Row, num func(int64) string) {
	for _, e := range entries {
		if e.Tool != v.ID {
			continue
		}
		row := rows[e.Seq]
		if row == nil {
			row = &Row{State: "replaced"}
			if current[e.ID].Void {
				row.State = "removed"
			}
		} else {
			row.State = "current"
		}
		row.Entry = e
		outcome := row.Text
		row.Text = e.describe(v.Reg, num)
		if outcome != "" {
			row.Text += " · " + outcome
		}
		at, _ := parseStamp(e.At)
		recorded, _ := time.Parse(recordLayout, e.RecordedAt)
		if e.ID == e.Seq {
			row.LateDays = int(recorded.Sub(at).Hours() / 24)
		}
		v.History = append(v.History, *row)
	}
	sort.SliceStable(v.History, func(i, j int) bool {
		a, b := v.History[i].Entry, v.History[j].Entry
		if (a.Kind == KindTool) != (b.Kind == KindTool) {
			return a.Kind == KindTool
		}
		if a.At != b.At {
			return a.At < b.At
		}
		return a.ID < b.ID
	})
}

func (e Entry) describe(reg *Registration, num func(int64) string) string {
	if e.Void {
		return fmt.Sprintf("Entry #%d removed", e.ID)
	}
	var parts []string
	add := func(format string, args ...any) { parts = append(parts, fmt.Sprintf(format, args...)) }
	meter := func(m *Meter) {
		if m == nil {
			return
		}
		add("counter at %s", num(m.Reading))
		if m.OldLast != nil {
			add("counter changed: old one ended at %s, new one started at %s", num(*m.OldLast), num(m.NewStart))
		}
	}
	switch e.Kind {
	case KindTool:
		r := e.Reg
		add("Registered %s, %s (%s)", r.Code, r.Name, strings.ToLower(r.Type))
		if r.Owner != "" {
			add("owned by %s", r.Owner)
		}
		add("%d parts a shot", r.Cavities)
		if r.Life != nil {
			add("rated life %s shots", num(*r.Life))
		} else {
			add("rated life not set")
		}
		if r.Basis == Unknown {
			add("earlier shots not known")
		} else {
			add("%s shots already on it (%s)", num(r.Opening), r.Basis)
		}
		if r.HasCounter {
			add("counter at %s", num(r.CounterStart))
		}
		if r.Cost != nil {
			add("cost %s, paid at %s shots", FormatMoney(*r.Cost, r.Currency), num(r.CostFrom))
		} else {
			add("cost not recorded")
		}
		add("kept at %s", r.Location)
	case KindRun:
		r := e.Run
		add("Ran on %s", r.Machine)
		if r.Parts > 0 {
			add("%s parts ÷ %d cavities = %s shots", num(r.Parts), r.Cavities, num(r.Shots))
		} else if r.Meter == nil {
			add("%s shots", num(r.Shots))
		}
		if r.Cavities != reg.Cavities {
			add("%d of %d cavities running", r.Cavities, reg.Cavities)
		}
		meter(r.Meter)
		if r.Location != "" {
			add("put back at %s", r.Location)
		}
		if r.Note != "" {
			add("%s", r.Note)
		}
	case KindPlan:
		add("Plan: %s every %s shots", e.Plan.Title, num(e.Plan.Interval))
		add("warn %s before", num(e.Plan.Lead))
		if e.Plan.Since != nil {
			add("%s shots since last done", num(*e.Plan.Since))
		} else {
			add("no record of it being done before")
		}
	case KindWork:
		if e.Work.Plan == 0 {
			add("Repair: %s", e.Work.What)
		} else {
			add("%s: %s", e.Work.Title, e.Work.What)
		}
		if e.Work.Cost == nil {
			add("cost not recorded")
		}
		meter(e.Work.Meter)
	case KindMove:
		add("Put or seen at %s", e.Move.Location)
		if e.Move.Note != "" {
			add("%s", e.Move.Note)
		}
	case KindRevise:
		add("Rated life now %s shots", num(e.Revise.Life))
		if e.Revise.AddCost > 0 {
			add("cost added %s", FormatMoney(e.Revise.AddCost, reg.Currency))
		}
		add("%s", e.Revise.Why)
	case KindRetire:
		add("Retired: %s", e.Retire.Outcome)
		if e.Retire.Note != "" {
			add("%s", e.Retire.Note)
		}
	}
	return strings.Join(parts, " · ")
}

// checkAgainst refuses figures that cannot be right given the tool's count at
// that moment. These are checked once, on entry, so a run recorded late is
// never turned away because of something decided after it.
func (e Entry) checkAgainst(v View) error {
	for _, row := range v.History {
		if row.Entry.Seq != e.Seq || row.Count == nil {
			continue
		}
		if e.Kind == KindRevise && e.Revise.Life <= *row.Count {
			return fmt.Errorf("New rated life: the tool had already made %d shots, so the life must be more than that. Enter total life, not the shots added", *row.Count)
		}
		if e.Kind == KindPlan && e.Plan.Since != nil && *e.Plan.Since > *row.Count {
			return errors.New("Shots since it was last done: this is more than the tool has made")
		}
	}
	return nil
}

// leavesWrong names the figures an entry does not reach, though the user may
// well expect it to.
func leavesWrong(e Entry, before map[int]Entry, after View) []string {
	num := func(n int64) string { return FormatCount(n, after.Reg.Currency) }
	var msgs []string
	switch e.Kind {
	case KindTool:
		runs := 0
		for _, other := range before {
			if other.Kind == KindRun && !other.Void && other.Run.Parts > 0 {
				runs++
			}
		}
		if was := before[e.ID].Reg; runs > 0 && was.Cavities != e.Reg.Cavities {
			which := "1 run was"
			if runs > 1 {
				which = fmt.Sprintf("%d runs were", runs)
			}
			msgs = append(msgs, fmt.Sprintf("%s counted in parts and divided by the cavities entered then. Changing this tool from %d to %d cavities does not work out their shots again: correct each of those runs under History, or the shot count stays wrong", which, was.Cavities, e.Reg.Cavities))
		}
	case KindRun:
		done := map[int]bool{}
		for _, other := range before {
			if other.Kind == KindWork && !other.Void {
				done[other.Work.Plan] = true
			}
		}
		for id, other := range before {
			if other.Kind == KindPlan && !other.Void && other.Plan.Since != nil && other.At > e.At && !done[id] {
				msgs = append(msgs, fmt.Sprintf("the plan %q was entered with %s shots since it was last done, as at %s. This run is from before that and is not added to it. If that figure left this run out, correct the plan too", other.Plan.Title, num(*other.Plan.Since), showStamp(other.At)))
			}
		}
		sort.Strings(msgs)
	}
	return msgs
}

// looksWrong catches slips that are possible but unlikely: an extra digit, or
// the same job typed twice.
func looksWrong(e Entry, before map[int]Entry, after View) string {
	if e.Kind != KindRun && e.Kind != KindWork {
		return ""
	}
	for id, other := range before {
		if id == e.ID || other.Void || other.Kind != e.Kind || other.At != e.At {
			continue
		}
		if e.Kind == KindRun || other.Work.Plan == e.Work.Plan {
			return fmt.Sprintf("entry #%d already records one on this tool at %s. Is this really another?", id, showStamp(e.At))
		}
	}
	var shots, largest int64
	runs := 0
	for _, row := range after.History {
		if row.State != "current" || row.Shots == nil {
			continue
		}
		if row.Entry.Seq == e.Seq {
			shots = *row.Shots
		} else if row.Entry.Kind == KindRun {
			runs++
			largest = max(largest, *row.Shots)
		}
	}
	num := func(n int64) string { return FormatCount(n, after.Reg.Currency) }
	if runs >= 3 && shots > 3*largest {
		return fmt.Sprintf("that is %s shots, more than three times the largest run so far (%s). Check for an extra digit", num(shots), num(largest))
	}
	if runs < 3 && after.Life != nil && shots > *after.Life/4 {
		return fmt.Sprintf("that is %s shots, over a quarter of the rated life in one entry. Check for an extra digit", num(shots))
	}
	return ""
}
