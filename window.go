package main

import (
	"net/http"
	"time"
)

// Variables, so that tests do not have to wait.
var (
	reloadTime = 3 * time.Second  // a page that is loaded again is back by then
	startTime  = 20 * time.Second // the browser may take a while to open a window
	lostTime   = 10 * time.Minute // the browser may put a hidden page to sleep and cut its connection
	watchPause = 500 * time.Millisecond
)

// windowState knows whether a page is open. App.mu protects it.
type windowState struct {
	seen   bool      // a page was open since the start
	gone   time.Time // when the last page disconnected
	closed time.Time // when a page said goodbye
	asked  time.Time // when another start of the program wanted to open a window
	busy   int       // running requests that change something
}

// abandoned tells whether the user has closed the last window. The caller holds App.mu.
func (a *App) abandoned(now time.Time) bool {
	w := &a.windows
	if !w.seen || len(a.listeners) > 0 || w.busy > 0 || a.settings.Background || now.Sub(w.asked) < startTime {
		return false
	}
	wait := lostTime
	if w.gone.Sub(w.closed).Abs() < reloadTime {
		wait = reloadTime
	}
	return now.Sub(w.gone) >= wait
}

// quitWithWindow ends the program when its last window is closed.
func (a *App) quitWithWindow() {
	for {
		time.Sleep(watchPause)
		a.mu.Lock()
		over := a.abandoned(time.Now())
		a.mu.Unlock()
		if over {
			a.quit()
			return
		}
	}
}

// openMissingWindow waits for the page that was open before an update. It connects again by itself.
func (a *App) openMissingWindow(url string) {
	time.Sleep(startTime)
	a.mu.Lock()
	seen := a.windows.seen
	a.mu.Unlock()
	if !seen {
		openWindow(url)
	}
}

// trackRequests keeps the program from ending while it still works on something.
func (a *App) trackRequests(next http.Handler) http.Handler {
	count := func(n int) {
		a.mu.Lock()
		a.windows.busy += n
		a.mu.Unlock()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			count(1)
			defer count(-1)
		}
		next.ServeHTTP(w, r)
	})
}
