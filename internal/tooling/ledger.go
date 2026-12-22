// Package tooling holds the rules of the shot-count register: what a run adds
// to a tool, when maintenance falls due, where the tool is, and how its cost
// spreads over its life.
//
// Everything is one append-only list of entries. Nothing is edited in place: a
// correction is a new entry naming the one it replaces, and every figure on
// screen is worked out by replaying the list in the order things happened.
package tooling

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Version is the layout of the data file.
const Version = 1

// The kinds of entry.
const (
	KindTool   = "tool"   // registers a die or mould
	KindRun    = "run"    // shots made
	KindPlan   = "plan"   // maintenance every N shots
	KindWork   = "work"   // maintenance or repair done
	KindMove   = "move"   // where the tool was put, or seen
	KindRevise = "revise" // life or cost really changed, from a date
	KindRetire = "retire" // scrapped, sold or returned
)

// How well the count at registration is known.
const (
	Counted   = "counted"
	Estimated = "estimated"
	Unknown   = "unknown"
)

// Entry is one line of the register. Exactly one of the pointers is set, by
// Kind, except on an entry that voids another, where none is.
type Entry struct {
	Seq        int    `json:"seq"`        // position in the list, never reused
	ID         int    `json:"id"`         // the entry this is a version of; its own Seq when new
	Tool       int    `json:"tool"`       // ID of the tool's registration
	Kind       string `json:"kind"`       //
	At         string `json:"at"`         // when it happened, as the user says
	RecordedAt string `json:"recordedAt"` // when it was typed in, by this computer's clock
	By         string `json:"by"`
	Void       bool   `json:"void,omitempty"`
	Reason     string `json:"reason,omitempty"`

	Reg    *Registration `json:"reg,omitempty"`
	Run    *Run          `json:"run,omitempty"`
	Plan   *Plan         `json:"plan,omitempty"`
	Work   *Work         `json:"work,omitempty"`
	Move   *Move         `json:"move,omitempty"`
	Revise *Revise       `json:"revise,omitempty"`
	Retire *Retire       `json:"retire,omitempty"`
}

// Registration describes the tool. Money is in paise or centavos.
type Registration struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Owner        string `json:"owner,omitempty"` // blank when the shop owns it
	Cavities     int64  `json:"cavities"`        // parts per shot or stroke
	Life         *int64 `json:"life"`            // rated life in shots; nil when not known
	Basis        string `json:"basis"`           // counted, estimated or unknown
	Opening      int64  `json:"opening"`         // shots already made at At
	HasCounter   bool   `json:"hasCounter"`      // a counter is fitted to the tool itself
	CounterStart int64  `json:"counterStart"`
	Currency     string `json:"currency"`
	Cost         *int64 `json:"cost"`     // nil when not known, which is not the same as nil cost
	CostFrom     int64  `json:"costFrom"` // shots on the tool when that cost was paid
	Location     string `json:"location"`
}

// Meter is a reading of a counter fitted to the tool.
type Meter struct {
	Reading  int64  `json:"reading"`
	OldLast  *int64 `json:"oldLast,omitempty"` // set when the counter was changed: the old one's last reading
	NewStart int64  `json:"newStart,omitempty"`
}

// Run is a production run or trial. Shots is unused when Meter is set: the
// shots are then the difference from the reading before it, worked out on
// replay so that a reading entered late still adds up.
type Run struct {
	Shots    int64  `json:"shots"`
	Parts    int64  `json:"parts,omitempty"` // set when shots were worked out from parts
	Cavities int64  `json:"cavities"`        // cavities running
	Meter    *Meter `json:"meter,omitempty"`
	Machine  string `json:"machine"`
	Location string `json:"location,omitempty"` // where the tool was put afterwards
	Note     string `json:"note,omitempty"`
}

// Plan asks for maintenance every Interval shots.
type Plan struct {
	Title    string `json:"title"`
	Interval int64  `json:"interval"`
	Lead     int64  `json:"lead"`
	Since    *int64 `json:"since"` // shots since it was last done, as at the entry's At; nil when there is no record of it
}

// Work is maintenance or a repair that was done. Title and Interval are copies
// of the plan as it stood, so loosening a plan later cannot make a late job
// look on time.
type Work struct {
	Plan     int    `json:"plan"` // ID of the plan; 0 for a repair
	Title    string `json:"title,omitempty"`
	Interval int64  `json:"interval,omitempty"`
	What     string `json:"what"`
	Cost     *int64 `json:"cost"`
	Meter    *Meter `json:"meter,omitempty"`
}

// Move says where the tool is.
type Move struct {
	Location string `json:"location"`
	Note     string `json:"note,omitempty"`
}

// Revise changes the rated life, adds a refurbishment cost, or both, from At on.
type Revise struct {
	Life    int64  `json:"life"`
	AddCost int64  `json:"addCost"`
	Why     string `json:"why"`
}

// Retire takes the tool out of use.
type Retire struct {
	Outcome string `json:"outcome"`
	Note    string `json:"note,omitempty"`
}

// Ledger is the whole register, as saved.
type Ledger struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Input is an entry as typed. Fields hold the text of the form, so numbers are
// read in one place and by one set of rules.
type Input struct {
	Kind    string            `json:"kind"`
	Tool    int               `json:"tool"`
	Replace int               `json:"replace"` // ID of the entry being corrected or voided
	Void    bool              `json:"void"`
	Reason  string            `json:"reason"`
	By      string            `json:"by"`
	At      string            `json:"at"`
	Confirm bool              `json:"confirm"`
	Fields  map[string]string `json:"fields"`
}

// NeedsConfirm is a refusal the user may overrule: the entry is possible but
// looks like a slip.
type NeedsConfirm struct{ Msg string }

func (e NeedsConfirm) Error() string { return e.Msg }

// latest returns the newest version of each entry of a tool, by ID.
func latest(entries []Entry, tool int) map[int]Entry {
	out := map[int]Entry{}
	for _, e := range entries {
		if e.Tool == tool {
			out[e.ID] = e
		}
	}
	return out
}

// Add checks an entry and returns the register with it appended. The receiver
// is not changed, so a refused or unsaved entry leaves nothing behind.
func (l Ledger) Add(in Input, now time.Time) (Ledger, Entry, error) {
	now = wall(now)
	e := Entry{
		Seq: len(l.Entries) + 1, Kind: in.Kind, Tool: in.Tool, Void: in.Void,
		RecordedAt: now.Format(recordLayout),
		By:         strings.TrimSpace(in.By), Reason: strings.TrimSpace(in.Reason),
	}
	e.ID = e.Seq
	fail := func(err error) (Ledger, Entry, error) { return l, Entry{}, err }
	if e.By == "" {
		return fail(errors.New("enter your name at the top of the page first: every entry says who recorded it"))
	}

	var old Entry
	if in.Replace != 0 {
		for _, prior := range l.Entries {
			if prior.ID == in.Replace {
				old = prior
			}
		}
		switch {
		case old.Seq == 0:
			return fail(fmt.Errorf("there is no entry #%d to correct", in.Replace))
		case old.Void:
			return fail(fmt.Errorf("entry #%d has been removed already: record a new one", in.Replace))
		case old.Kind != in.Kind || (in.Kind != KindTool && old.Tool != in.Tool):
			return fail(errors.New("a correction must be the same kind of entry on the same tool: remove this one and record it afresh"))
		case e.Reason == "":
			return fail(errors.New("say why the entry is being changed"))
		}
		e.ID, e.Tool = old.ID, old.Tool
	} else if in.Void {
		return fail(errors.New("nothing was named to remove"))
	} else if in.Kind == KindTool {
		e.Tool = e.Seq
	}

	current := latest(l.Entries, e.Tool)
	reg, registered := current[e.Tool]
	if in.Kind != KindTool && (!registered || reg.Void) {
		return fail(errors.New("choose a tool"))
	}

	if in.Void {
		e.At = old.At
		if in.Kind == KindTool {
			for id, other := range current {
				if id != e.Tool && !other.Void {
					return fail(errors.New("this tool has entries against it: retire it instead, so its history is kept"))
				}
			}
		}
	} else {
		at, err := parseStamp(in.At)
		if err != nil {
			return fail(err)
		}
		if at.After(now.Add(5 * time.Minute)) {
			return fail(fmt.Errorf("%s is in the future: record it once it has happened", showStamp(in.At)))
		}
		e.At = at.Format(stampLayout)
		if err := e.fill(in.Fields, l, current, old); err != nil {
			return fail(err)
		}
	}

	next := Ledger{Version: Version, Entries: append(l.Entries[:len(l.Entries):len(l.Entries)], e)}
	view, err := Replay(next.Entries, e.Tool, now)
	if err != nil {
		return fail(err)
	}
	if !in.Void {
		if err := e.checkAgainst(view); err != nil {
			return fail(err)
		}
		msgs := leavesWrong(e, current, view)
		if msg := looksWrong(e, current, view); msg != "" {
			msgs = append(msgs, msg)
		}
		if len(msgs) > 0 && !in.Confirm {
			return fail(NeedsConfirm{strings.Join(msgs, ". Also, ")})
		}
	}
	return next, e, nil
}

// Check replays every tool, so a damaged data file stops the program at the
// door instead of showing figures that are quietly wrong.
func (l Ledger) Check(now time.Time) error {
	if l.Version != Version {
		return fmt.Errorf("it is layout version %d and this program reads version %d", l.Version, Version)
	}
	if len(l.Entries) == 0 { // a file is only ever written with an entry in it
		return errors.New("it holds no entries")
	}
	for i, e := range l.Entries {
		if e.Seq != i+1 {
			return fmt.Errorf("entry %d is out of sequence (numbered %d): lines are missing or were moved", i+1, e.Seq)
		}
		if !e.wellFormed() {
			return fmt.Errorf("entry %d is not a complete %q entry", e.Seq, e.Kind)
		}
		if e.ID != e.Seq && (e.ID < 1 || e.ID > e.Seq || l.Entries[e.ID-1].Kind != e.Kind || l.Entries[e.ID-1].Tool != e.Tool) {
			return fmt.Errorf("entry %d replaces entry %d, which it does not match", e.Seq, e.ID)
		}
	}
	for _, id := range l.Tools() {
		if _, err := Replay(l.Entries, id, now); err != nil {
			return err
		}
	}
	return nil
}

func (e Entry) wellFormed() bool {
	if _, err := parseStamp(e.At); err != nil {
		return false
	}
	if _, err := time.Parse(recordLayout, e.RecordedAt); err != nil {
		return false
	}
	if e.Void {
		return e.ID != e.Seq
	}
	switch e.Kind {
	case KindTool:
		return e.Reg != nil && e.Tool == e.ID && e.Reg.Cavities > 0
	case KindRun:
		return e.Run != nil && e.Run.Cavities > 0
	case KindPlan:
		return e.Plan != nil && e.Plan.Interval > 0
	case KindWork:
		return e.Work != nil
	case KindMove:
		return e.Move != nil
	case KindRevise:
		return e.Revise != nil
	case KindRetire:
		return e.Retire != nil
	}
	return false
}

// Tools lists the IDs of every registration, in the order they were made.
func (l Ledger) Tools() []int {
	var ids []int
	for _, e := range l.Entries {
		if e.Kind == KindTool && e.ID == e.Seq {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

// ---------- reading the form ----------

// form reads typed fields and keeps the first problem it meets.
type form struct {
	fields map[string]string
	used   map[string]bool
	err    error
}

func (f *form) problem(label string, err error) {
	if f.err == nil {
		f.err = fmt.Errorf("%s: %w", label, err)
	}
}

func (f *form) text(key, label string, required bool) string {
	f.used[key] = true
	v := strings.TrimSpace(f.fields[key])
	if v == "" && required {
		f.problem(label, errors.New("fill this in"))
	}
	if len([]rune(v)) > 300 {
		f.problem(label, errors.New("keep it under 300 characters"))
	}
	return v
}

func (f *form) pick(key, label string, allowed ...string) string {
	v := f.text(key, label, true)
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	f.problem(label, fmt.Errorf("choose one of the options (%q is not one)", v))
	return v
}

// count reads a whole number; nil when the field was left blank.
func (f *form) count(key, label string, least int64) *int64 {
	v := f.text(key, label, false)
	if v == "" {
		return nil
	}
	n, err := parseCount(v)
	if err == nil && n < least {
		err = fmt.Errorf("must be at least %d", least)
	}
	if err != nil {
		f.problem(label, err)
	}
	return &n
}

func (f *form) mustCount(key, label string, least int64) int64 {
	n := f.count(key, label, least)
	if n == nil {
		f.problem(label, errors.New("fill this in"))
		return 0
	}
	return *n
}

func (f *form) money(key, label string) *int64 {
	v := f.text(key, label, false)
	if v == "" {
		return nil
	}
	n, err := parseMoney(v)
	if err != nil {
		f.problem(label, err)
	}
	return &n
}

func (f *form) meter() *Meter {
	m := &Meter{Reading: f.mustCount("reading", "Counter reading", 0), OldLast: f.count("oldLast", "Old counter's last reading", 0)}
	if start := f.count("newStart", "New counter started at", 0); start != nil {
		m.NewStart = *start
		if m.OldLast == nil {
			f.problem("Old counter's last reading", errors.New("fill this in, so the shots before the change are kept"))
		}
	}
	return m
}

// Types are the tools this register is for.
var Types = []string{"Injection mould", "Die-casting die", "Press tool", "Other"}

func (e *Entry) fill(fields map[string]string, l Ledger, current map[int]Entry, old Entry) error {
	f := &form{fields: fields, used: map[string]bool{}}
	var reg Registration
	if e.Kind != KindTool {
		reg = *current[e.Tool].Reg
	}
	switch e.Kind {
	case KindTool:
		r := &Registration{
			Code: f.text("code", "Tool number", true), Name: f.text("name", "Name", true),
			Type: f.pick("type", "Type", Types...), Owner: f.text("owner", "Owner", false),
			Cavities: f.mustCount("cavities", "Cavities", 1), Life: f.count("life", "Rated life", 1),
			Basis:    f.pick("basis", "How sure is that count", Counted, Estimated, Unknown),
			Currency: f.pick("currency", "Currency", "INR", "PHP"),
			Cost:     f.money("cost", "Tool cost"), Location: f.text("location", "Where is it now", true),
		}
		if opening := f.count("opening", "Shots already on it", 0); r.Basis == Unknown {
			if opening != nil {
				f.problem("Shots already on it", errors.New("leave this blank if the count is not known, or mark it as an estimate"))
			}
		} else if opening == nil {
			f.problem("Shots already on it", errors.New("enter 0 for a new tool, or say the count is not known"))
		} else {
			r.Opening = *opening
		}
		if start := f.count("counterStart", "Counter reading", 0); start != nil {
			r.HasCounter, r.CounterStart = true, *start
		}
		if from := f.count("costFrom", "Shots on it when that was paid", 0); from != nil {
			r.CostFrom = *from
			if r.Basis != Unknown && *from > r.Opening {
				f.problem("Shots on it when that was paid", errors.New("cannot be more than the shots already on it"))
			}
			if r.Life != nil && *from >= *r.Life {
				f.problem("Shots on it when that was paid", errors.New("must be less than the rated life"))
			}
		}
		if old.Reg != nil && old.Reg.HasCounter != r.HasCounter {
			for _, other := range current {
				if !other.Void && (other.Kind == KindRun || other.Kind == KindWork) {
					// Old runs hold shots and new ones readings, or the reverse: joining them would count some shots twice.
					f.problem("Counter reading", errors.New("runs or jobs are recorded already, so a counter cannot be added or taken away now"))
					break
				}
			}
		}
		for _, id := range l.Tools() {
			if other := latest(l.Entries, id)[id]; id != e.Tool && !other.Void && strings.EqualFold(other.Reg.Code, r.Code) {
				f.problem("Tool number", fmt.Errorf("%s is already on the register (%s)", other.Reg.Code, other.Reg.Name))
			}
		}
		e.Reg = r
	case KindRun:
		r := &Run{Machine: f.text("machine", "Machine", true), Location: f.text("location", "Put back at", false), Note: f.text("note", "Note", false), Cavities: reg.Cavities}
		if n := f.count("cavities", "Cavities running", 1); n != nil {
			r.Cavities = *n
		}
		if r.Cavities > reg.Cavities {
			f.problem("Cavities running", fmt.Errorf("%s has only %d", reg.Code, reg.Cavities))
		}
		if reg.HasCounter {
			r.Meter = f.meter()
		} else if f.pick("basis", "Counted in", "shots", "parts") == "parts" {
			r.Parts = f.mustCount("quantity", "All parts made", 1)
			if r.Cavities > 0 {
				r.Shots = (r.Parts + r.Cavities - 1) / r.Cavities // a part-filled shot is still a shot
			}
		} else {
			r.Shots = f.mustCount("quantity", "Shots", 1)
		}
		e.Run = r
	case KindPlan:
		p := &Plan{Title: f.text("title", "What is done", true), Interval: f.mustCount("interval", "Every", 1), Since: f.count("since", "Shots since it was last done", 0)}
		if lead := f.count("lead", "Warn this many shots before", 0); lead != nil {
			p.Lead = *lead
		} else {
			p.Lead = p.Interval / 10
		}
		if p.Lead >= p.Interval && p.Interval > 0 {
			f.problem("Warn this many shots before", errors.New("must be less than the interval"))
		}
		for id, other := range current {
			if id != e.ID && other.Kind == KindPlan && !other.Void && strings.EqualFold(other.Plan.Title, p.Title) {
				f.problem("What is done", errors.New("this tool already has a plan with that name"))
			}
		}
		e.Plan = p
	case KindWork:
		w := &Work{What: f.text("what", "What was done", true), Cost: f.money("cost", "Cost")}
		if v := f.text("plan", "Maintenance plan", true); v != "repair" {
			id, _ := strconv.Atoi(v)
			plan, ok := current[id]
			switch {
			case old.Work != nil && id != 0 && old.Work.Plan == id:
				w.Plan, w.Title, w.Interval = id, old.Work.Title, old.Work.Interval
			case !ok || plan.Kind != KindPlan || plan.Void:
				f.problem("Maintenance plan", errors.New("choose a plan on this tool, or repair"))
			default:
				w.Plan, w.Title, w.Interval = id, plan.Plan.Title, plan.Plan.Interval
			}
		}
		if reg.HasCounter {
			w.Meter = f.meter()
		}
		e.Work = w
	case KindMove:
		e.Move = &Move{Location: f.text("location", "Location", true), Note: f.text("note", "Note", false)}
	case KindRevise:
		r := &Revise{Life: f.mustCount("life", "New rated life", 1), Why: f.text("why", "Why", true)}
		if add := f.money("addCost", "Cost added"); add != nil {
			r.AddCost = *add
		}
		if reg.Life == nil {
			f.problem("New rated life", errors.New("no life was set to begin with: correct the registration instead"))
		}
		if r.AddCost > 0 && reg.Cost == nil {
			f.problem("Cost added", errors.New("the tool's own cost is not recorded yet: add it to the registration first"))
		}
		e.Revise = r
	case KindRetire:
		e.Retire = &Retire{Outcome: f.pick("outcome", "What happened to it", "scrapped", "returned to owner", "sold"), Note: f.text("note", "Note", false)}
	default:
		return fmt.Errorf("%q is not a kind of entry", e.Kind)
	}
	for key := range fields {
		if !f.used[key] && f.err == nil {
			f.err = fmt.Errorf("%q is not a field of this entry", key)
		}
	}
	return f.err
}
