package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"filamentmanager/opt"
	"filamentmanager/station"

	_ "modernc.org/sqlite"
)

var errNotFound = errors.New("Rolle nicht gefunden")

// Spool is one roll of filament. The embedded data is what goes on the tag.
type Spool struct {
	ID  int64  `json:"id"`
	UID string `json:"uid"`
	opt.Data
	Remaining    *float64  `json:"remaining"`
	SlicerPreset string    `json:"slicer_preset"`
	Notes        string    `json:"notes"`
	Archived     bool      `json:"archived"`
	TagOutdated  bool      `json:"tag_outdated"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
}

// Full is the filament weight of the full spool.
func (s *Spool) Full() *float64 {
	if s.FullWeight != nil {
		return s.FullWeight
	}
	return s.NominalWeight
}

// TagData returns the fields for the tag. The tag stores the used weight, not the remaining one.
func (s *Spool) TagData() *opt.Data {
	d := s.Data
	d.ConsumedWeight = nil
	if full := s.Full(); full != nil && s.Remaining != nil {
		used := math.Round(max(0, *full-*s.Remaining)*10) / 10
		d.ConsumedWeight = &used
	}
	return &d
}

func (s *Spool) Label() string {
	return strings.TrimSpace(strings.Join(strings.Fields(s.Brand+" "+s.MaterialType+" "+s.MaterialName), " "))
}

func (s *Spool) validate() error {
	if s.MaterialType == "" {
		return errors.New("Bitte ein Material wählen")
	}
	known := false
	for _, m := range opt.Materials {
		known = known || m.Abbr == s.MaterialType
	}
	if !known {
		return fmt.Errorf("unbekanntes Material %q", s.MaterialType)
	}
	s.Color = strings.ToUpper(s.Color)
	if s.Color != "" && !colorPattern.MatchString(s.Color) {
		return errors.New("Die Farbe muss die Form #RRGGBB haben")
	}
	for name, v := range map[string]*float64{"Restgewicht": s.Remaining, "Nenngewicht": s.NominalWeight, "Vollgewicht": s.FullWeight, "Leergewicht": s.EmptySpool, "Dichte": s.Density,
		"Durchmesser": s.Diameter, "TD-Wert": s.TD, "Düsentemperatur": s.NozzleMin, "maximale Düsentemperatur": s.NozzleMax, "Betttemperatur": s.BedMin, "maximale Betttemperatur": s.BedMax, "Vorheiztemperatur": s.Preheat} {
		if v != nil && (*v < 0 || *v > 100000 || math.IsNaN(*v)) {
			return fmt.Errorf("%s: ungültiger Wert", name)
		}
	}
	return nil
}

type Tool struct {
	Index   int       `json:"index"` // 1 is the first tool
	SpoolID int64     `json:"spool_id"`
	UID     string    `json:"uid"`    // tag at the holder that belongs to no known spool
	Source  string    `json:"source"` // manual or reader
	Updated time.Time `json:"updated"`
}

type Settings struct {
	ToolCount      int    `json:"tool_count"`
	Reader         string `json:"reader"`      // pcsc, proxmark, simulator or none
	PCSCReader     string `json:"pcsc_reader"` // empty means automatic
	ProxmarkClient string `json:"proxmark_client"`
	ProxmarkPort   string `json:"proxmark_port"`
	Scanner        bool   `json:"scanner"`
	ScannerPort    string `json:"scanner_port"`
	Theme          string `json:"theme"`      // light, dark or empty for the choice in the system
	Background     bool   `json:"background"` // keep running without a window
	SlicerURL      string `json:"slicer_url"`
	SlicerKey      string `json:"slicer_key"`
	UpdateCheck    bool   `json:"update_check"` // look for new versions on GitHub
	Network        bool   `json:"network"`
	DeviceToken    string `json:"device_token"`
	TemplateName   string `json:"template_name"`

	Station      bool                 `json:"station"`
	StationTags  bool                 `json:"station_tags"`  // the station goes before the other reader
	StationPort  string               `json:"station_port"`  // empty means automatic
	StationHosts []string             `json:"station_hosts"` // learned over USB
	StationKey   string               `json:"station_key"`
	StationColor *station.Calibration `json:"station_color"`
	StationScale *StationScale        `json:"station_scale"`
}

// StationScale is a copy of the calibration for the time after new firmware.
type StationScale struct {
	Station string  `json:"station"`
	Zero    float64 `json:"zero"`
	Factor  float64 `json:"factor"`
}

const maxTools = 16

type Store struct{ db *sql.DB }

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS spools (id INTEGER PRIMARY KEY AUTOINCREMENT, uid TEXT UNIQUE, data TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS weights (spool_id INTEGER NOT NULL, at TEXT NOT NULL, remaining REAL NOT NULL, source TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS tools (idx INTEGER PRIMARY KEY, data TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS reels (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, weight REAL NOT NULL);
		CREATE TABLE IF NOT EXISTS prints (id INTEGER PRIMARY KEY AUTOINCREMENT, data TEXT NOT NULL);
		CREATE TABLE IF NOT EXISTS files (name TEXT PRIMARY KEY, content BLOB NOT NULL);
		CREATE TABLE IF NOT EXISTS settings (id INTEGER PRIMARY KEY CHECK (id = 1), data TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func scanSpool(row interface{ Scan(...any) error }) (*Spool, error) {
	var id int64
	var uid sql.NullString
	var data string
	if err := row.Scan(&id, &uid, &data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound
		}
		return nil, err
	}
	sp := &Spool{}
	if err := json.Unmarshal([]byte(data), sp); err != nil {
		return nil, err
	}
	sp.ID, sp.UID = id, uid.String
	return sp, nil
}

func (s *Store) Spools() ([]*Spool, error) {
	rows, err := s.db.Query("SELECT id, uid, data FROM spools ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*Spool{}
	for rows.Next() {
		sp, err := scanSpool(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, sp)
	}
	return list, rows.Err()
}

func (s *Store) Spool(id int64) (*Spool, error) {
	return scanSpool(s.db.QueryRow("SELECT id, uid, data FROM spools WHERE id = ?", id))
}

// SpoolByUID returns nil without an error when no spool has the tag.
func (s *Store) SpoolByUID(uid string) (*Spool, error) {
	sp, err := scanSpool(s.db.QueryRow("SELECT id, uid, data FROM spools WHERE uid = ?", uid))
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	return sp, err
}

// Save inserts a spool without an id and updates one with an id. A tag moves from the spool that
// had it before. A changed remaining weight is recorded with its source.
func (s *Store) Save(sp *Spool, source string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := save(tx, sp, source); err != nil {
		return err
	}
	return tx.Commit()
}

func save(tx *sql.Tx, sp *Spool, source string) error {
	sp.Updated = time.Now().UTC()
	var uid any
	if sp.UID != "" {
		uid = sp.UID
		if _, err := tx.Exec("UPDATE spools SET uid = NULL WHERE uid = ? AND id <> ?", sp.UID, sp.ID); err != nil {
			return err
		}
	}
	var before *float64
	if sp.ID == 0 {
		sp.Created = sp.Updated
		r, err := tx.Exec("INSERT INTO spools (uid, data) VALUES (?, '{}')", uid)
		if err != nil {
			return err
		}
		if sp.ID, err = r.LastInsertId(); err != nil {
			return err
		}
	} else {
		old, err := scanSpool(tx.QueryRow("SELECT id, uid, data FROM spools WHERE id = ?", sp.ID))
		if err != nil {
			return err
		}
		sp.Created, before = old.Created, old.Remaining
	}
	data, err := json.Marshal(sp)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE spools SET uid = ?, data = ? WHERE id = ?", uid, string(data), sp.ID); err != nil {
		return err
	}
	if sp.Remaining != nil && (before == nil || *before != *sp.Remaining) {
		if _, err := tx.Exec("INSERT INTO weights VALUES (?, ?, ?, ?)", sp.ID, sp.Updated.Format(time.RFC3339), *sp.Remaining, source); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Delete(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("DELETE FROM spools WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return errNotFound
	}
	if _, err := tx.Exec("DELETE FROM weights WHERE spool_id = ?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM tools WHERE json_extract(data, '$.spool_id') = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

type Weight struct {
	At        string  `json:"at"`
	Remaining float64 `json:"remaining"`
	Source    string  `json:"source"`
}

func (s *Store) Weights(id int64) ([]Weight, error) {
	rows, err := s.db.Query("SELECT at, remaining, source FROM weights WHERE spool_id = ? ORDER BY rowid DESC LIMIT 50", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Weight{}
	for rows.Next() {
		var w Weight
		if err := rows.Scan(&w.At, &w.Remaining, &w.Source); err != nil {
			return nil, err
		}
		list = append(list, w)
	}
	return list, rows.Err()
}

func (s *Store) Tools(count int) ([]Tool, error) {
	tools := make([]Tool, count)
	for i := range tools {
		tools[i].Index = i + 1
	}
	rows, err := s.db.Query("SELECT data FROM tools")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		var t Tool
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &t); err != nil {
			return nil, err
		}
		if t.Index >= 1 && t.Index <= count {
			tools[t.Index-1] = t
		}
	}
	return tools, rows.Err()
}

// SetTool assigns a spool to a tool. A spool is at one tool only, so it leaves the earlier one.
func (s *Store) SetTool(t Tool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM tools WHERE idx = ?", t.Index); err != nil {
		return err
	}
	if t.SpoolID != 0 {
		if _, err := tx.Exec("DELETE FROM tools WHERE json_extract(data, '$.spool_id') = ?", t.SpoolID); err != nil {
			return err
		}
	}
	if t.SpoolID != 0 || t.UID != "" {
		t.Updated = time.Now().UTC()
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO tools VALUES (?, ?)", t.Index, string(data)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Settings() (Settings, error) {
	st := Settings{ToolCount: 1, Reader: "pcsc", Scanner: true, Station: true, StationTags: true, UpdateCheck: true, SlicerURL: "http://127.0.0.1:16193/mcp"}
	var data string
	err := s.db.QueryRow("SELECT data FROM settings WHERE id = 1").Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		st.DeviceToken = rand.Text()
		return st, s.SaveSettings(st)
	}
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal([]byte(data), &st)
}

func (s *Store) SaveSettings(st Settings) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO settings VALUES (1, ?) ON CONFLICT (id) DO UPDATE SET data = excluded.data", string(data))
	return err
}

func (s *Store) PutFile(name string, content []byte) error {
	_, err := s.db.Exec("INSERT INTO files VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET content = excluded.content", name, content)
	return err
}

func (s *Store) File(name string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow("SELECT content FROM files WHERE name = ?", name).Scan(&b)
	return b, err
}
