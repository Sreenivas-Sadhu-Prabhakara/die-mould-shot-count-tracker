package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T, path string) http.Handler {
	t.Helper()
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(store, ui)
}

func call(h http.Handler, method, path, body string, headers ...string) (int, string) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

const register = `{"kind":"tool","by":"Asha","at":"2026-01-05T08:00","fields":{"code":"M-01","name":"=HYPERLINK(\"x\")","type":"Press tool","cavities":"2","life":"100000","basis":"counted","opening":"0","currency":"PHP","cost":"50000","location":"Rack A1"}}`

func runEntry(quantity string) string {
	return `{"kind":"run","tool":1,"by":"Asha","at":"2026-01-06T18:00","fields":{"machine":"P-1","basis":"shots","quantity":"` + quantity + `"}}`
}

func TestEntriesSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	h := open(t, path)
	if code, body := call(h, "POST", "/api/entry", register); code != 200 {
		t.Fatal(code, body)
	}
	if code, body := call(h, "POST", "/api/entry", runEntry("30000")); code != 200 || !strings.Contains(body, "confirm") {
		t.Fatalf("an implausible run was not questioned: %d %s", code, body)
	}
	if code, body := call(h, "POST", "/api/entry", runEntry("20000")); code != 200 || !strings.Contains(body, `"entry"`) {
		t.Fatal(code, body)
	}
	if code, body := call(h, "POST", "/api/entry", runEntry("2.5")); code != 400 || !strings.Contains(body, "whole number") {
		t.Fatal(code, body)
	}

	h = open(t, path)
	_, body := call(h, "GET", "/api/state", "")
	var s struct {
		Tools []struct {
			Count int64
			Cost  struct{ Rate, Recovered string }
		}
	}
	if err := json.Unmarshal([]byte(body), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Tools) != 1 || s.Tools[0].Count != 20000 || s.Tools[0].Cost.Rate != "₱0.5000" || s.Tools[0].Cost.Recovered != "₱10,000.00" {
		t.Fatalf("after a restart: %+v", s.Tools)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("the data file is readable by others: %v", info.Mode())
	}

	_, body = call(h, "GET", "/api/tools.csv", "")
	if !strings.Contains(body, `'=HYPERLINK`) || !strings.Contains(body, "20000") {
		t.Fatalf("register: %s", body)
	}
	if _, body = call(h, "GET", "/api/history.csv?tool=1", ""); !strings.Contains(body, "Ran on P-1") {
		t.Fatalf("history: %s", body)
	}
	if code, _ := call(h, "GET", "/api/history.csv?tool=9", ""); code != 404 {
		t.Fatalf("an unknown tool gave %d, not an error", code)
	}
}

func TestAnotherSiteCannotWrite(t *testing.T) {
	h := open(t, filepath.Join(t.TempDir(), "d.json"))
	if code, _ := call(h, "POST", "/api/entry", register, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Fatalf("got %d", code)
	}
}

func TestDamagedFileStopsTheProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	for _, raw := range []string{"", "{", "{}", `{"version":1}`, `{"version":1,"entries":[{"seq":2}]}`} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%q opened as if it were an empty register", raw)
		}
	}
}

func TestTwoCopiesDoNotOverwriteEachOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	first, second := open(t, path), open(t, path)
	if code, body := call(first, "POST", "/api/entry", register); code != 200 {
		t.Fatal(body)
	}
	code, body := call(second, "POST", "/api/entry", register)
	if code != 500 || !strings.Contains(body, "changed by something else") {
		t.Fatalf("the second copy wiped out the first: %d %s", code, body)
	}
	if _, body := call(second, "GET", "/api/state", ""); !strings.Contains(body, `"tools":[]`) {
		t.Fatal("an unsaved entry is shown as saved")
	}
}
