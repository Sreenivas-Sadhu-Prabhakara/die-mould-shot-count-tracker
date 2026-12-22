package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/die-mould-shot-count-tracker/internal/tooling"
)

// Server is the local web interface and its JSON API over one Store.
type Server struct{ store *Store }

// NewServer builds the handler. Writes from another site open in the same
// browser are refused.
func NewServer(store *Store, ui fs.FS) http.Handler {
	s := &Server{store: store}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(ui))
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("POST /api/entry", s.handleEntry)
	mux.HandleFunc("GET /api/tools.csv", s.handleToolsCSV)
	mux.HandleFunc("GET /api/history.csv", s.handleHistoryCSV)
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		guarded.ServeHTTP(w, r)
	})
}

type state struct {
	Now      string         `json:"now"`
	DataFile string         `json:"dataFile"`
	Types    []string       `json:"types"`
	Tools    []tooling.View `json:"tools"`
}

func (s *Server) views() ([]tooling.View, error) {
	ledger, now := s.store.Ledger(), time.Now()
	out := []tooling.View{}
	for _, id := range ledger.Tools() {
		v, err := tooling.Replay(ledger.Entries, id, now)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	views, err := s.views()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, state{Now: time.Now().Format("2006-01-02T15:04"), DataFile: s.store.Path(), Types: tooling.Types, Tools: views})
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in tooling.Input
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return
	}
	entry, err := s.store.Add(in)
	var confirm tooling.NeedsConfirm
	var disk saveError
	switch {
	case errors.As(err, &confirm):
		// 200, not an error status: the page asks the user and sends it again.
		writeJSON(w, http.StatusOK, map[string]string{"confirm": confirm.Msg})
	case errors.As(err, &disk):
		writeError(w, http.StatusInternalServerError, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, map[string]tooling.Entry{"entry": entry})
	}
}

// ---------- exports ----------

func (s *Server) handleToolsCSV(w http.ResponseWriter, r *http.Request) {
	views, err := s.views()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	rows := [][]string{{"Tool number", "Name", "Type", "Owner", "Status", "Attention", "Count basis", "Shots in total", "Shots recorded here", "Of those from part counts",
		"Rated life", "Life left", "Location", "Location as of", "Location warning", "Last run", "Currency", "Tool cost", "Tool cost per shot", "Tool cost still to spread", "Upkeep recorded", "Upkeep per shot", "Jobs without a cost", "Tool cost per shot missing because"}}
	for _, v := range views {
		if v.Removed {
			continue
		}
		status, notes := v.Level, []string{}
		if v.Retired != "" {
			status = v.Retired
		} else {
			for _, f := range v.Flags {
				if f.Level != tooling.Green {
					notes = append(notes, f.Text)
				}
			}
		}
		rows = append(rows, []string{v.Reg.Code, v.Reg.Name, v.Reg.Type, v.Reg.Owner, status, strings.Join(notes, "; "), v.Reg.Basis, orUnknown(v.Count), strconv.FormatInt(v.Logged, 10), strconv.FormatInt(v.FromParts, 10),
			orUnknown(v.Life), orUnknown(v.LifeLeft), v.Location, v.LocatedAt, v.LocationBad, v.LastRun, v.Reg.Currency, v.Cost.Total, v.Cost.Rate, v.Cost.Balance, v.Cost.Upkeep, v.Cost.UpkeepRate, strconv.Itoa(v.Cost.NoCost), v.Cost.Missing})
	}
	writeCSV(w, "tool-register.csv", rows)
}

func (s *Server) handleHistoryCSV(w http.ResponseWriter, r *http.Request) {
	views, err := s.views()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	id, _ := strconv.Atoi(r.URL.Query().Get("tool"))
	for _, v := range views {
		if v.ID != id {
			continue
		}
		rows := [][]string{{"Entry", "Version of", "Tool number", "Happened", "Recorded", "By", "State", "What", "Shots added", "Count after (" + v.Reg.Basis + ")", "Cost", "Reason for change"}}
		for _, h := range v.History {
			shots := ""
			if h.Shots != nil {
				shots = strconv.FormatInt(*h.Shots, 10)
			}
			count := ""
			if h.State == "current" {
				count = orUnknown(h.Count)
			}
			rows = append(rows, []string{strconv.Itoa(h.Entry.Seq), strconv.Itoa(h.Entry.ID), v.Reg.Code, h.Entry.At, h.Entry.RecordedAt, h.Entry.By, h.State, h.Text, shots, count, h.Cost, h.Entry.Reason})
		}
		writeCSV(w, "tool-history.csv", rows)
		return
	}
	writeError(w, http.StatusNotFound, errors.New("that tool is not on the register"))
}

func orUnknown(n *int64) string {
	if n == nil {
		return "not known"
	}
	return strconv.FormatInt(*n, 10)
}

func writeCSV(w http.ResponseWriter, name string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	fmt.Fprint(w, "\ufeff") // so a spreadsheet reads ₹ and ₱ correctly
	for _, row := range rows {
		for i, cell := range row {
			// A typed name such as =HYPERLINK(...) must not run in a spreadsheet.
			if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
				if _, err := strconv.ParseInt(cell, 10, 64); err != nil {
					row[i] = "'" + cell
				}
			}
		}
	}
	_ = csv.NewWriter(w).WriteAll(rows) // a broken download changes nothing here; the user takes it again
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
