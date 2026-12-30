// Package slicer hands materials and colors to PrusaSlicer.
package slicer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

var ErrNotReachable = errors.New("PrusaSlicer ist nicht erreichbar. Nötig ist PrusaSlicer 3.0 ab beta1, geöffnet und mit eingeschaltetem MCP-Server (Preferences, Services)")

// Live controls a running PrusaSlicer 3.0 through its local MCP server.
type Live struct {
	URL string // for example http://127.0.0.1:16193/mcp
	Key string
}

type Preset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"is_selected"`
}

type State struct {
	Version   string   `json:"version"`
	Project   string   `json:"project"`
	Printer   string   `json:"printer"`
	Materials []string `json:"materials"`
}

const (
	quick = 20 * time.Second
	slow  = 5 * time.Minute // for large models
)

func (l *Live) call(ctx context.Context, limit time.Duration, tool string, args map[string]any, result any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if args == nil {
		args = map[string]any{}
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	if l.Key != "" {
		req.Header.Set("Authorization", "Bearer "+l.Key)
	}
	rsp, err := http.DefaultClient.Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("PrusaSlicer antwortet nicht. Ist dort noch ein Dialog offen?")
	}
	if err != nil {
		return ErrNotReachable
	}
	defer rsp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(rsp.Body, 16<<20))
	if err != nil {
		return ErrNotReachable
	}
	if rsp.StatusCode == http.StatusUnauthorized {
		return errors.New("PrusaSlicer lehnt den API-Schlüssel ab. Bitte den Schlüssel aus den Einstellungen von PrusaSlicer hier eintragen")
	}
	if rsp.StatusCode != http.StatusOK {
		return fmt.Errorf("PrusaSlicer antwortet mit %s: %s", rsp.Status, bytes.TrimSpace(raw))
	}
	if strings.HasPrefix(rsp.Header.Get("Content-Type"), "text/event-stream") {
		raw = lastEvent(raw)
	}
	var msg struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return fmt.Errorf("unverständliche Antwort von PrusaSlicer: %w", err)
	}
	if msg.Error != nil {
		return fmt.Errorf("PrusaSlicer: %s", msg.Error.Message)
	}
	text := ""
	for _, c := range msg.Result.Content {
		if c.Type == "text" {
			text = c.Text
			break
		}
	}
	if msg.Result.IsError {
		return fmt.Errorf("PrusaSlicer: %s", text)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal([]byte(text), result)
}

// lastEvent returns the data of the last event, which holds the answer after progress messages.
func lastEvent(stream []byte) []byte {
	var last, data []byte
	s := bufio.NewScanner(bytes.NewReader(stream))
	s.Buffer(nil, 16<<20)
	for s.Scan() {
		line := s.Bytes()
		if v, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, bytes.TrimPrefix(v, []byte(" "))...)
		} else if len(line) == 0 && len(data) > 0 {
			last, data = data, nil
		}
	}
	if len(data) > 0 {
		last = data
	}
	return last
}

func (l *Live) State(ctx context.Context) (*State, error) {
	var s struct {
		Application struct {
			Version string `json:"version"`
		} `json:"application"`
		ProjectID int64 `json:"selected_project_id"`
		Projects  []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"projects"`
		Groups []struct {
			Selected  bool              `json:"is_selected"`
			Model     string            `json:"printer_model"`
			Materials []json.RawMessage `json:"material_presets"`
		} `json:"printer_groups"`
	}
	if err := l.call(ctx, quick, "get_state", nil, &s); err != nil {
		return nil, err
	}
	for _, g := range s.Groups {
		if !g.Selected {
			continue
		}
		st := &State{Version: s.Application.Version, Printer: g.Model, Materials: []string{}}
		for _, p := range s.Projects {
			if p.ID == s.ProjectID {
				st.Project = p.Name
			}
		}
		for _, raw := range g.Materials {
			var name string
			if json.Unmarshal(raw, &name) != nil {
				var p Preset
				_ = json.Unmarshal(raw, &p)
				name = p.Name
			}
			st.Materials = append(st.Materials, name)
		}
		return st, nil
	}
	return nil, errors.New("in PrusaSlicer ist kein Drucker ausgewählt")
}

// Presets lists the material presets that fit the slot. The first slot is 0.
func (l *Live) Presets(ctx context.Context, slot int) ([]Preset, error) {
	var r struct {
		Presets []Preset `json:"presets"`
	}
	err := l.call(ctx, quick, "list_presets", map[string]any{"kind": "material", "index": slot}, &r)
	return r.Presets, err
}

// Select chooses a material preset. Values that the user changed in the replaced preset are not
// thrown away, PrusaSlicer refuses the call then.
func (l *Live) Select(ctx context.Context, slot int, presetID string) error {
	err := l.call(ctx, quick, "select_preset", map[string]any{"kind": "material", "index": slot, "id": presetID, "changed_values": "refuse"}, nil)
	if err != nil && strings.Contains(err.Error(), "changed values, which would be lost") {
		return errors.New("im bisherigen Profil sind ungespeicherte Änderungen. Bitte in PrusaSlicer speichern oder verwerfen")
	}
	return err
}

// NewProject opens a new project with the printer that was selected last and the colors, and loads
// the models into it. PrusaSlicer has no call for the colors, so they take the way through the
// file, which stays the file of the new project.
func (l *Live) NewProject(ctx context.Context, file string, colors []string, models ...string) error {
	// A new project first: saving changes the file name of the selected project.
	if err := l.call(ctx, quick, "new_project", nil, nil); err != nil {
		return err
	}
	st, err := l.State(ctx)
	if err != nil {
		return err
	}
	if len(colors) > len(st.Materials) {
		colors = colors[:len(st.Materials)]
	}
	if err := l.call(ctx, slow, "save_project", map[string]any{"path": file, "overwrite": true}, nil); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if data, _, err = SetColors(data, colors); err != nil {
		return err
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return err
	}
	if err := l.call(ctx, slow, "open_project", map[string]any{"path": file}, nil); err != nil || len(models) == 0 {
		return err
	}
	return l.call(ctx, slow, "import_models", map[string]any{"paths": models}, nil)
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToUpper(s), func(r rune) bool { return strings.ContainsRune(" -_/@()[],", r) })
}

func contains(list []string, w string) bool {
	for _, x := range list {
		if x == w {
			return true
		}
	}
	return false
}

// Match picks the best preset for a spool: the remembered one, or one that names the material and
// as much as possible of brand and product name. Nothing when no preset names the material.
func Match(presets []Preset, remembered, brand, material, name string) *Preset {
	type rated struct {
		p     *Preset
		score int
	}
	var list []rated
	brandWords, nameWords := words(brand), words(name)
	for i := range presets {
		p := &presets[i]
		if remembered != "" && p.Name == remembered {
			return p
		}
		w := words(p.Name)
		if material == "" || !contains(w, strings.ToUpper(material)) {
			continue
		}
		score := 0
		for _, b := range brandWords {
			if contains(w, b) {
				score += 20
			}
		}
		if contains(w, "GENERIC") {
			score += 10
		}
		for _, x := range w {
			if contains(nameWords, x) {
				score += 3
			} else {
				score--
			}
		}
		list = append(list, rated{p, score})
	}
	if len(list) == 0 {
		return nil
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	return list[0].p
}
