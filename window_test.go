package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestQuitWithWindow(t *testing.T) {
	r, s, l, p := reloadTime, startTime, lostTime, watchPause
	reloadTime, startTime, lostTime, watchPause = 200*time.Millisecond, 0, time.Hour, 5*time.Millisecond
	t.Cleanup(func() { reloadTime, startTime, lostTime, watchPause = r, s, l, p })
	c := start(t)
	quit := make(chan struct{})
	c.app.quit = func() { close(quit) }
	stays := func(why string) {
		t.Helper()
		select {
		case <-quit:
			t.Fatal("ended although " + why)
		case <-time.After(500 * time.Millisecond):
		}
	}
	open := func() func() {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, "GET", c.srv.URL+"/api/events", nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return func() { cancel(); res.Body.Close() }
	}
	go c.app.quitWithWindow()
	stays("no window was open yet")
	first, second := open(), open()
	c.call(200, "POST", "/api/closing", "")
	first()
	stays("another window is open")
	second()
	stays("the browser only lost the connection")
	third := open()
	c.call(200, "POST", "/api/closing", "")
	third()
	again := open() // the page was loaded again
	stays("the page is back")
	c.app.updateSettings(func(st *Settings) { st.Background = true })
	c.call(200, "POST", "/api/closing", "")
	again()
	stays("it should run in the background")
	c.app.mu.Lock()
	c.app.windows.busy++ // a tag is being written
	c.app.mu.Unlock()
	c.app.updateSettings(func(st *Settings) { st.Background = false })
	stays("a request is running")
	c.app.mu.Lock()
	c.app.windows.busy--
	c.app.mu.Unlock()
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("still running")
	}
}
