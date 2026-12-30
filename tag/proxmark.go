package tag

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.bug.st/serial/enumerator"
)

// Proxmark drives a Proxmark3 through the command line client of the Iceman fork.
type Proxmark struct {
	Client string // path of proxmark3.exe
	Port   string // empty means automatic
}

func (p *Proxmark) Name() string { return "Proxmark3" }

const (
	proxmarkTimeout = 60 * time.Second
	writesPerCall   = 20
)

var (
	ansi       = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	uidLine    = regexp.MustCompile(`UID\.+\s*((?:[0-9A-Fa-f]{2}[ \t]*){8})`)
	blockLine  = regexp.MustCompile(`(?m)^\s*(?:\[.\])?\s*(\d+)\s*\|\s*((?:[0-9A-Fa-f]{2}\s+)+)\|\s*(\d+)\s*\|`)
	uidPattern = regexp.MustCompile(`^E0[0-9A-F]{14}$`)
)

// FindProxmarkPort looks for the USB ids of current and older Proxmark3 firmware.
func FindProxmarkPort() string {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return ""
	}
	for _, port := range ports {
		id := strings.ToUpper(port.VID + ":" + port.PID)
		if id == "9AC4:4B8F" || id == "2D2D:504D" {
			return port.Name
		}
	}
	return ""
}

func (p *Proxmark) run(ctx context.Context, commands string) (string, error) {
	if p.Client == "" {
		return "", errors.New("der Pfad zu proxmark3.exe fehlt in den Einstellungen")
	}
	if _, err := os.Stat(p.Client); err != nil {
		return "", fmt.Errorf("proxmark3.exe nicht gefunden: %s", p.Client)
	}
	port := p.Port
	if port == "" {
		if port = FindProxmarkPort(); port == "" {
			return "", fmt.Errorf("%w: Proxmark3 ist nicht angeschlossen oder der COM-Port fehlt in den Einstellungen", ErrNoReader)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, proxmarkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Client, "-p", port, "-f", "-c", commands)
	dir := filepath.Dir(p.Client)
	cmd.Dir = dir
	// The Windows builds find their libraries through these variables, see their setup.bat.
	libs := filepath.Join(dir, "libs")
	cmd.Env = append(os.Environ(),
		"PATH="+strings.Join([]string{dir, libs, filepath.Join(libs, "shell"), os.Getenv("PATH")}, string(os.PathListSeparator)),
		"QT_PLUGIN_PATH="+libs, "QT_QPA_PLATFORM_PLUGIN_PATH="+libs, "HOME="+dir)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	text := ansi.ReplaceAllString(string(out), "")
	if ctx.Err() != nil {
		return text, errors.New("der Proxmark3 antwortet nicht")
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "cannot communicate") || strings.Contains(lower, "invalid serial port") || strings.Contains(lower, "could not open") {
		return text, fmt.Errorf("%w: keine Verbindung zum Proxmark3 an %s", ErrNoReader, port)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return text, fmt.Errorf("proxmark3 lässt sich nicht starten: %w", err)
	}
	// The exit code reports a failed command, which the callers see in the output.
	return text, nil
}

func (p *Proxmark) Read(ctx context.Context) (*Image, error) {
	out, err := p.run(ctx, "hf 15 reader;hf 15 dump --ns")
	if err != nil {
		return nil, err
	}
	img, err := parseDump(out)
	if err != nil && firmwareWarning(out) {
		return nil, errors.New("Firmware und Programm des Proxmark3 passen nicht zusammen. Bitte die Firmware aus demselben Paket aufspielen")
	}
	return img, err
}

// firmwareWarning tells whether the client complains about another firmware version. A small
// difference often works, so it matters only after a failure.
func firmwareWarning(out string) bool {
	lower := strings.ToLower(out)
	return strings.Contains(lower, "capabilities structure version") || strings.Contains(lower, "firmware does not match")
}

func parseDump(out string) (*Image, error) {
	m := uidLine.FindStringSubmatch(out)
	if m == nil {
		if lower := strings.ToLower(out); strings.Contains(lower, "no tag found") || strings.Contains(lower, "hf 15") || strings.TrimSpace(out) == "" {
			return nil, ErrNoTag
		}
		return nil, fmt.Errorf("unerwartete Antwort vom Proxmark3: %s", lastLines(out, 3))
	}
	img := &Image{UID: strings.ToUpper(strings.Join(strings.Fields(m[1]), "")), Locked: map[int]bool{}}
	if !uidPattern.MatchString(img.UID) {
		return nil, fmt.Errorf("unerwartete Tag-UID %s", img.UID)
	}
	for _, line := range blockLine.FindAllStringSubmatch(out, -1) {
		index, _ := strconv.Atoi(line[1])
		data, err := hex.DecodeString(strings.Join(strings.Fields(line[2]), ""))
		if err != nil || index*max(img.BlockSize, len(data)) != len(img.Mem) || (img.BlockSize != 0 && img.BlockSize != len(data)) {
			return nil, errors.New("der Tag wurde nur teilweise gelesen. Bitte ruhig auflegen und noch einmal lesen")
		}
		img.BlockSize = len(data)
		img.Mem = append(img.Mem, data...)
		if line[3] != "0" {
			img.Locked[index] = true
		}
	}
	if len(img.Mem) == 0 {
		return nil, errors.New("der Tag wurde erkannt, aber sein Speicher ließ sich nicht lesen. Bitte ruhig auflegen und noch einmal lesen")
	}
	return img, nil
}

func (p *Proxmark) WriteBlocks(ctx context.Context, uid string, blocks []Block) error {
	if !uidPattern.MatchString(uid) {
		return fmt.Errorf("ungültige Tag-UID %q", uid)
	}
	for len(blocks) > 0 {
		n := min(len(blocks), writesPerCall)
		var commands []string
		for _, b := range blocks[:n] {
			commands = append(commands, fmt.Sprintf("hf 15 wrbl -u %s -b %d -d %X", uid, b.Index, b.Data))
		}
		if _, err := p.run(ctx, strings.Join(commands, ";")); err != nil {
			return err
		}
		blocks = blocks[n:]
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], " / ")
}
