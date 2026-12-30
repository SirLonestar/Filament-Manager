package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v0.6.1", "0.6.0", true}, {"0.10.0", "0.9.9", true}, {"v1.0.0", "0.99.99", true}, {"v0.6.0", "0.6.0", false}, {"v0.5.9", "0.6.0", false}, {"", "0.6.0", false}, {"v0.7", "0.6.0", false}, {"v0.7.0-beta1", "0.6.0", false}} {
		if newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func TestUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the new program is a shell script here")
	}
	c := start(t)
	dir := t.TempDir()
	c.app.program = filepath.Join(dir, "Mein Programm.exe")
	started := filepath.Join(dir, "started")
	c.app.restartArgs = []string{"-updated", started}

	status, tag, digest := 200, "v99.0.0", ""
	var archive []byte
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"tag_name":%q,"html_url":"https://example.com/r","assets":[{"name":"other.zip"},{"name":%q,"browser_download_url":%q,"digest":%q}]}`, tag, releaseAsset, srv.URL+"/zip", digest)
	})
	mux.HandleFunc("/zip", func(w http.ResponseWriter, r *http.Request) { w.Write(archive) })
	api, system := releaseAPI, updateOS
	releaseAPI, updateOS = srv.URL+"/latest", runtime.GOOS
	defer func() { releaseAPI, updateOS = api, system }()
	pack := func(name, script string) {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		w, _ := z.Create("Anleitung.md")
		w.Write([]byte("text"))
		w, _ = z.Create(name)
		w.Write([]byte(script))
		z.Close()
		archive = b.Bytes()
		digest = fmt.Sprintf("sha256:%x", sha256.Sum256(archive))
	}
	program := func(v string) string {
		return "#!/bin/sh\nif [ \"$1\" = -version ]; then echo " + v + "; else echo \"$1\" > \"$2\"; fi\n"
	}
	// The old program must stay as it was, without leftovers next to it.
	unchanged := func(why string) {
		t.Helper()
		if b, _ := os.ReadFile(c.app.program); string(b) != "old" {
			t.Fatal(why, "replaced the program")
		}
		if list, _ := os.ReadDir(dir); len(list) != 1 {
			t.Fatal(why, list)
		}
	}
	os.WriteFile(c.app.program, []byte("old"), 0o755)

	c.call(400, "POST", "/api/update/install", "") // nothing was found yet
	for _, s := range []int{404, 403, 500} {
		status = s
		c.call(400, "POST", "/api/update/check", "")
	}
	status, tag = 200, "v"+version
	if r := c.call(200, "POST", "/api/update/check", ""); r["release"] != nil {
		t.Fatal(r)
	}
	tag = "v99.0.0"
	if r := c.call(200, "POST", "/api/update/check", ""); r["release"].(map[string]any)["install"] != false {
		t.Fatal("without a checksum there is only the link", r)
	}

	for why, prepare := range map[string]func(){
		"damaged download": func() { pack(releaseProgram, program("99.0.0")); digest = "sha256:" + strings.Repeat("0", 64) },
		"missing program":  func() { pack("Other.exe", program("99.0.0")) },
		"wrong version":    func() { pack(releaseProgram, program("98.0.0")) },
		"broken program":   func() { pack(releaseProgram, "#!/bin/sh\nexit 1\n") },
	} {
		prepare()
		c.call(200, "POST", "/api/update/check", "")
		c.call(400, "POST", "/api/update/install", "")
		unchanged(why)
	}

	pack(releaseProgram, program("99.0.0"))
	c.call(200, "POST", "/api/update/check", "")
	if r := c.call(200, "GET", "/api/state", ""); r["release"].(map[string]any)["version"] != "99.0.0" {
		t.Fatal(r["release"])
	}
	c.app.flashing = true
	c.call(400, "POST", "/api/update/install", "")
	unchanged("flashing")
	c.app.flashing = false
	c.call(200, "POST", "/api/update/install", "")
	if b, _ := os.ReadFile(c.app.program); string(b) != program("99.0.0") {
		t.Fatal("not replaced")
	}
	for i := 0; ; i++ {
		if b, _ := os.ReadFile(started); string(b) == "-updated\n" {
			break
		} else if i > 100 {
			t.Fatal("the new program was not started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	removeOldProgram(c.app.program)
	if _, err := os.Stat(c.app.program + ".old"); err == nil {
		t.Fatal("the old program is still there")
	}
}
