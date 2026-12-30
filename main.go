// Filament-Manager: spools with OpenPrintTag, color scanner, scale and PrusaSlicer.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A variable only so that a test can build other versions.
var version = "0.6.1"

func main() {
	addr := flag.String("addr", "127.0.0.1:8770", "Adresse der Oberfläche, nur auf diesem Rechner")
	data := flag.String("data", "", "Ordner für die Datenbank")
	noBrowser := flag.Bool("no-browser", false, "kein Fenster öffnen")
	updated := flag.Bool("updated", false, "Start nach einem Update, das Fenster ist schon offen")
	showVersion := flag.Bool("version", false, "Version ausgeben und beenden")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	program, err := os.Executable()
	if err != nil {
		fatal(err)
	}

	dir := *data
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			fatal(err)
		}
		dir = filepath.Join(base, "FilamentManager")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		fatal(err)
	}
	// The browser and other programs inherit the working directory. Without this they would keep the
	// folder of the program in use.
	_ = os.Chdir(os.TempDir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal(err)
	}
	if f, err := os.OpenFile(filepath.Join(dir, "filamentmanager.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(f)
	}

	url := "http://" + *addr + "/"
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		running, ok := runningVersion(url)
		if !ok {
			fatal(err)
		}
		if running == version {
			openWindow(url)
			return
		}
		// Another version still runs in the background. The one that was started now replaces it.
		if l, err = replaceRunning(url, *addr); err != nil {
			fatal(fmt.Errorf("eine andere Version läuft noch und lässt sich nicht beenden: %w", err))
		}
	}
	store, err := OpenStore(filepath.Join(dir, "filamente.db"))
	if err != nil {
		fatal(err)
	}
	app, err := NewApp(store, dir)
	if err != nil {
		fatal(err)
	}
	done := make(chan struct{})
	app.quit = sync.OnceFunc(func() { close(done) })
	app.program = program
	app.restartArgs = []string{"-updated", "-addr", *addr, "-data", dir, fmt.Sprintf("-no-browser=%t", *noBrowser)}
	app.applySettings()
	go removeOldProgram(program)
	go app.watchUpdates()
	go func() {
		if err := http.Serve(l, app.Handler()); err != nil {
			log.Print(err)
		}
	}()
	log.Printf("Version %s, %s", version, url)
	if !*noBrowser {
		if *updated {
			go app.openMissingWindow(url)
		} else {
			openWindow(url)
		}
		go app.quitWithWindow()
	}
	<-done
	app.tagMu.Lock() // lets a running write to a tag finish
	store.Close()
}

// runningVersion asks the program that holds the port. Versions before 0.3.2 answer without a version.
func runningVersion(url string) (string, bool) {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(url + "api/ping")
	if err != nil {
		return "", false
	}
	defer r.Body.Close()
	var v struct{ App, Version string }
	ok := json.NewDecoder(r.Body).Decode(&v) == nil && v.App == "filamentmanager"
	return v.Version, ok
}

func replaceRunning(url, addr string) (net.Listener, error) {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Post(url+"api/quit", "application/json", nil)
	if err != nil {
		return nil, err
	}
	r.Body.Close()
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		l, err := net.Listen("tcp", addr)
		if err == nil || time.Since(start) > 20*time.Second { // it may be writing a tag
			return l, err
		}
	}
}

func fatal(err error) {
	log.Print(err)
	showError("Filament-Manager konnte nicht starten:\n\n" + err.Error())
	os.Exit(1)
}
