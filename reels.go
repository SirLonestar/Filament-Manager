package main

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Reel is an empty spool whose weight is known. A spool of filament copies the weight, because it
// also goes on the tag.
type Reel struct {
	ID     int64   `json:"id"`
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
}

func (r *Reel) validate() error {
	r.Name = strings.Join(strings.Fields(r.Name), " ")
	if n := utf8.RuneCountInString(r.Name); n == 0 || n > 60 {
		return errors.New("Bitte einen Namen mit höchstens 60 Zeichen eingeben")
	}
	r.Weight = math.Round(r.Weight*10) / 10
	return checkReelWeight(r.Weight)
}

func checkReelWeight(grams float64) error {
	if !(grams > 0 && grams <= 10000) {
		return errors.New("Bitte ein Leergewicht zwischen 0 und 10000 g eingeben")
	}
	return nil
}

func (s *Store) Reels() ([]Reel, error) {
	rows, err := s.db.Query("SELECT id, name, weight FROM reels")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Reel{}
	for rows.Next() {
		var r Reel
		if err := rows.Scan(&r.ID, &r.Name, &r.Weight); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (s *Store) SaveReel(r *Reel) error {
	list, err := s.Reels()
	if err != nil {
		return err
	}
	for _, other := range list {
		if other.ID != r.ID && strings.EqualFold(other.Name, r.Name) {
			return errors.New("Eine Leerspule mit diesem Namen gibt es schon")
		}
	}
	if r.ID == 0 {
		res, err := s.db.Exec("INSERT INTO reels (name, weight) VALUES (?, ?)", r.Name, r.Weight)
		if err == nil {
			r.ID, err = res.LastInsertId()
		}
		return err
	}
	return oneRow(s.db.Exec("UPDATE reels SET name = ?, weight = ? WHERE id = ?", r.Name, r.Weight, r.ID))
}

func (s *Store) DeleteReel(id int64) error {
	return oneRow(s.db.Exec("DELETE FROM reels WHERE id = ?", id))
}

func oneRow(r interface{ RowsAffected() (int64, error) }, err error) error {
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return &apiError{Status: http.StatusNotFound, Message: "Diese Leerspule gibt es nicht mehr"}
	}
	return nil
}

func (a *App) reelRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/reels", func(w http.ResponseWriter, r *http.Request) {
		var reel Reel
		err := readJSON(r, &reel)
		if err == nil {
			err = reel.validate()
		}
		if err == nil {
			err = a.store.SaveReel(&reel)
		}
		a.emit("changed", nil)
		reply(w, reel, err)
	})
	mux.HandleFunc("DELETE /api/reels/{id}", func(w http.ResponseWriter, r *http.Request) {
		err := a.store.DeleteReel(pathInt(r, "id"))
		a.emit("changed", nil)
		reply(w, nil, err)
	})
}
