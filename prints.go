package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"filamentmanager/slicer"
)

// Print is a print whose filament is not yet taken off the spools. Nothing tells the program that
// a print has finished, so the person confirms it.
type Print struct {
	ID      int64      `json:"id"`
	Name    string     `json:"name"`
	Created time.Time  `json:"created"`
	Rows    []PrintRow `json:"rows"`
}

type PrintRow struct {
	Tool    int     `json:"tool"` // from 1
	SpoolID int64   `json:"spool_id"`
	Grams   float64 `json:"grams"`
	Weighed bool    `json:"weighed"` // since the print was noted, only for the page
}

const sourcePrint = "Druck"

func (s *Store) Prints() ([]Print, error) {
	rows, err := s.db.Query("SELECT id, data FROM prints ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Print{}
	for rows.Next() {
		p, err := scanPrint(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *p)
	}
	return list, rows.Err()
}

func scanPrint(row interface{ Scan(...any) error }) (*Print, error) {
	var id int64
	var data string
	if err := row.Scan(&id, &data); errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	} else if err != nil {
		return nil, err
	}
	p := &Print{}
	err := json.Unmarshal([]byte(data), p)
	p.ID = id
	return p, err
}

func (s *Store) AddPrint(p *Print) error {
	p.Created = time.Now().UTC()
	data, err := json.Marshal(p)
	if err == nil {
		_, err = s.db.Exec("INSERT INTO prints (data) VALUES (?)", string(data))
	}
	return err
}

func (s *Store) DeletePrint(id int64) error {
	return oneRow(s.db.Exec("DELETE FROM prints WHERE id = ?", id))
}

// Deduct takes the filament of a print off the given spools and forgets the print.
func (s *Store) Deduct(id int64, spools []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := scanPrint(tx.QueryRow("SELECT id, data FROM prints WHERE id = ?", id))
	if err != nil {
		return err
	}
	used := map[int64]float64{}
	for _, r := range p.Rows {
		if slices.Contains(spools, r.SpoolID) {
			used[r.SpoolID] += r.Grams
		}
	}
	for spoolID, grams := range used {
		sp, err := scanSpool(tx.QueryRow("SELECT id, uid, data FROM spools WHERE id = ?", spoolID))
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if sp.Remaining == nil {
			continue
		}
		rest := math.Round(max(0, *sp.Remaining-grams)*10) / 10
		sp.Remaining = &rest
		sp.TagOutdated = sp.UID != ""
		if err := save(tx, sp, sourcePrint); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("DELETE FROM prints WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// printState adds which spools were weighed after the print was noted. Their weight may already
// include the print.
func (a *App) printState() ([]Print, error) {
	list, err := a.store.Prints()
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		for i := range p.Rows {
			weights, err := a.store.Weights(p.Rows[i].SpoolID)
			if err != nil {
				return nil, err
			}
			for _, w := range weights {
				at, err := time.Parse(time.RFC3339, w.At)
				if err == nil && w.Source != sourcePrint && at.After(p.Created) {
					p.Rows[i].Weighed = true
				}
			}
		}
	}
	return list, nil
}

type need struct {
	Tool      int      `json:"tool"`
	Grams     float64  `json:"grams"`
	SpoolID   int64    `json:"spool_id"` // 0 when the tool has no spool
	Remaining *float64 `json:"remaining"`
	Noted     float64  `json:"noted"` // for other prints that are not taken off yet
	After     *float64 `json:"after"`
}

// checkPrint compares the filament for a print with the spools in the tools. The body is a G-code
// file, or empty to ask PrusaSlicer.
func (a *App) checkPrint(w http.ResponseWriter, r *http.Request) {
	name, needs, err := a.printNeeds(r)
	reply(w, map[string]any{"name": name, "rows": needs}, err)
}

func (a *App) printNeeds(r *http.Request) (string, []need, error) {
	spools, err := a.loaded()
	if err != nil {
		return "", nil, err
	}
	noted, err := a.store.Prints()
	if err != nil {
		return "", nil, err
	}
	var grams []float64
	name := filepath.Base(r.URL.Query().Get("name"))
	if r.URL.Query().Has("name") {
		name = strings.TrimSuffix(name, filepath.Ext(name))
		grams, err = slicer.Usage(http.MaxBytesReader(nil, r.Body, 4*maxUpload))
	} else {
		name, grams, err = a.live().Usage(r.Context(), filepath.Join(a.dataDir, "verbrauch.gcode"))
	}
	if err != nil {
		return "", nil, err
	}
	total := map[int64]float64{}
	needs := []need{}
	for i, g := range grams {
		n := need{Tool: i + 1, Grams: math.Round(g*10) / 10}
		if n.Grams == 0 {
			continue
		}
		if i < len(spools) && spools[i] != nil {
			n.SpoolID, n.Remaining = spools[i].ID, spools[i].Remaining
			total[n.SpoolID] += n.Grams
		}
		needs = append(needs, n)
	}
	for i := range needs {
		n := &needs[i]
		if n.SpoolID == 0 {
			continue
		}
		for _, p := range noted {
			for _, row := range p.Rows {
				if row.SpoolID == n.SpoolID {
					n.Noted += row.Grams
				}
			}
		}
		if n.Remaining != nil {
			after := math.Round((*n.Remaining-n.Noted-total[n.SpoolID])*10) / 10
			n.After = &after
		}
	}
	return name, needs, nil
}

func (a *App) printRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/prints/check", a.checkPrint)
	mux.HandleFunc("POST /api/prints", func(w http.ResponseWriter, r *http.Request) {
		var p Print
		err := readJSON(r, &p)
		p.Rows = slices.DeleteFunc(p.Rows, func(row PrintRow) bool { return row.SpoolID == 0 })
		for i := range p.Rows {
			p.Rows[i].Weighed = false
			if g := p.Rows[i].Grams; err == nil && !(g > 0 && g <= 100000) {
				err = errors.New("ungültiges Gewicht")
			}
		}
		if err == nil && len(p.Rows) == 0 {
			err = errors.New("Keiner der benutzten Druckköpfe hat eine Rolle")
		}
		if err == nil {
			err = a.store.AddPrint(&p)
			a.emit("changed", nil)
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("POST /api/prints/{id}/deduct", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Spools []int64 `json:"spools"`
		}
		err := readJSON(r, &in)
		if err == nil {
			err = a.store.Deduct(pathInt(r, "id"), in.Spools)
			a.emit("changed", nil)
		}
		reply(w, nil, err)
	})
	mux.HandleFunc("DELETE /api/prints/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := a.store.DeletePrint(pathInt(r, "id"))
		a.emit("changed", nil)
		reply(w, nil, err)
	})
}
