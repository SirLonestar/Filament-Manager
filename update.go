package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Variables, so that a test can use a server and a program of its own.
var (
	releaseAPI = "https://api.github.com/repos/SirLonestar/Filament-Manager/releases/latest"
	updateOS   = "windows" // the releases contain a program for this system only
)

const (
	releaseAsset   = "FilamentManager-Windows.zip"
	releaseProgram = "FilamentManager.exe"
	maxRelease     = 200 << 20
	updateInterval = 24 * time.Hour
)

var versionPattern = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

// Release is a published version that is newer than this program.
type Release struct {
	Version string `json:"version"`
	Page    string `json:"page"`
	Install bool   `json:"install"` // the program can install it by itself
	asset   string
	digest  string
}

// newer compares versions like "v0.10.0" and "0.9.1". Anything else is never newer.
func newer(a, b string) bool {
	x, y := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i < len(x); i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return false
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "FilamentManager/"+version)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Print(err)
		return nil, errors.New("GitHub ist nicht erreichbar. Bitte die Internetverbindung prüfen")
	}
	return r, nil
}

// findRelease returns nil when there is nothing newer.
func findRelease(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := get(ctx, releaseAPI)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	switch r.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound: // also the answer for a private repository
		return nil, errors.New("Auf GitHub ist noch keine Version öffentlich verfügbar")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, errors.New("GitHub nimmt gerade keine weiteren Anfragen an. Bitte in einer Stunde noch einmal versuchen")
	default:
		return nil, fmt.Errorf("GitHub antwortet mit Fehler %d", r.StatusCode)
	}
	var in struct {
		Tag    string `json:"tag_name"`
		Page   string `json:"html_url"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in); err != nil {
		return nil, errors.New("Die Antwort von GitHub ist unlesbar")
	}
	if !newer(in.Tag, version) {
		return nil, nil
	}
	rel := &Release{Version: strings.TrimPrefix(in.Tag, "v"), Page: in.Page}
	for _, f := range in.Assets {
		digest, ok := strings.CutPrefix(f.Digest, "sha256:")
		if f.Name == releaseAsset && ok {
			rel.asset, rel.digest, rel.Install = f.URL, digest, runtime.GOOS == updateOS
		}
	}
	return rel, nil
}

func (a *App) checkUpdate(ctx context.Context) (*Release, error) {
	rel, err := findRelease(ctx)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.release = rel
	a.mu.Unlock()
	a.emit("status", nil)
	return rel, nil
}

// watchUpdates looks for a new version after the start and once a day.
func (a *App) watchUpdates() {
	for ; ; time.Sleep(updateInterval) {
		if a.currentSettings().UpdateCheck {
			if _, err := a.checkUpdate(context.Background()); err != nil {
				log.Print("Update: ", err)
			}
		}
	}
}

// download returns the program from the ZIP of the release.
func (rel *Release) download(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	r, err := get(ctx, rel.asset)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Herunterladen fehlgeschlagen, GitHub antwortet mit Fehler %d", r.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRelease))
	if err != nil {
		return nil, errors.New("Das Herunterladen wurde unterbrochen. Bitte noch einmal versuchen")
	}
	if sum := sha256.Sum256(data); !strings.EqualFold(hex.EncodeToString(sum[:]), rel.digest) {
		return nil, errors.New("Die heruntergeladene Datei ist beschädigt. Bitte noch einmal versuchen")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("Die heruntergeladene Datei ist keine ZIP-Datei")
	}
	for _, f := range z.File {
		if path.Base(f.Name) != releaseProgram {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer in.Close()
		return io.ReadAll(io.LimitReader(in, maxRelease))
	}
	return nil, fmt.Errorf("In der ZIP-Datei fehlt %s", releaseProgram)
}

// replaceProgram puts the new program in the place of the running one. Windows does not let anyone
// overwrite a running program, but it can be renamed. undo brings the old one back.
func replaceProgram(program string, content []byte, want string) (undo func(), err error) {
	fresh, old := program+".new.exe", program+".old"
	if err := os.WriteFile(fresh, content, 0o755); err != nil {
		log.Print(err)
		return nil, errors.New("In den Ordner des Programms kann nicht geschrieben werden. Bitte die neue Version von Hand herunterladen")
	}
	defer os.Remove(fresh)
	// A program that does not start here, or is not the promised version, must not replace this one.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, fresh, "-version").Output()
	if err != nil {
		log.Print(err)
		return nil, errors.New("Die neue Version lässt sich auf diesem PC nicht starten. Es bleibt bei der bisherigen")
	}
	if got := strings.TrimSpace(string(out)); got != want {
		return nil, fmt.Errorf("Das Release %s enthält die Version %s. Es bleibt bei der bisherigen", want, got)
	}
	os.Remove(old)
	if err := os.Rename(program, old); err != nil {
		log.Print(err)
		return nil, errors.New("Das Programm lässt sich nicht ersetzen. Bitte die neue Version von Hand herunterladen")
	}
	undo = func() {
		os.Remove(program)
		if err := os.Rename(old, program); err != nil {
			log.Print(err)
		}
	}
	if err := os.Rename(fresh, program); err != nil {
		undo()
		log.Print(err)
		return nil, errors.New("Das Programm lässt sich nicht ersetzen. Bitte die neue Version von Hand herunterladen")
	}
	return undo, nil
}

// removeOldProgram deletes what an update left behind. The old program may still be ending.
func removeOldProgram(program string) {
	for range 20 {
		if err := os.Remove(program + ".old"); err == nil || errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(time.Second)
	}
}

func (a *App) installUpdate(ctx context.Context) error {
	a.mu.Lock()
	rel := a.release
	var err error
	switch {
	case rel == nil || !rel.Install:
		err = errors.New("Es gibt kein Update, das sich von hier aus einspielen lässt")
	case a.updating:
		err = errors.New("Das Update läuft schon")
	case a.flashing:
		err = errors.New("Die Filament-Station bekommt gerade neue Firmware. Bitte danach noch einmal versuchen")
	default:
		a.updating = true
	}
	a.mu.Unlock()
	if err != nil {
		return err
	}
	defer func() {
		a.mu.Lock()
		a.updating = false
		a.mu.Unlock()
	}()
	program, err := rel.download(ctx)
	if err != nil {
		return err
	}
	undo, err := replaceProgram(a.program, program, rel.Version)
	if err != nil {
		return err
	}
	// The new program ends this one as soon as it needs the port, see replaceRunning.
	if err := exec.Command(a.program, a.restartArgs...).Start(); err != nil {
		undo()
		log.Print(err)
		return errors.New("Die neue Version lässt sich nicht starten. Es bleibt bei der bisherigen")
	}
	return nil
}

func (a *App) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/update/check", func(w http.ResponseWriter, r *http.Request) {
		rel, err := a.checkUpdate(r.Context())
		reply(w, map[string]any{"release": rel}, err)
	})
	mux.HandleFunc("POST /api/update/install", func(w http.ResponseWriter, r *http.Request) {
		// Closing the window must not stop it halfway.
		reply(w, nil, a.installUpdate(context.WithoutCancel(r.Context())))
	})
}
