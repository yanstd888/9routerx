package oauth

import (
	"context"
	"fmt"
	"html"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/log"
)

// AutoClaw's OAuth client is registered with exactly one local redirect URI:
// http://localhost:18432/auth/callback-zai. The desktop client binds that port
// for the duration of a login. chat.z.ai rejects any other redirect URI at the
// authorize step ("Redirect URI not registered for this client"), so the
// gateway must bind the same port and path.
const (
	autoclawLoopbackHost    = "localhost"
	autoclawLoopbackPort    = 18432
	autoclawLoopbackPath    = "/auth/callback-zai"
	autoclawLoopbackTimeout = 5 * time.Minute
)

// autoclawLoopbackServer is the single loopback listener every concurrent
// AutoClaw login shares. It is reference counted: each authorize call takes a
// waiter, and the listener is closed only when the last waiter leaves — so a
// login whose redirect lands after an earlier login completed is still served,
// and the port is not held once no login needs it.
type autoclawLoopbackServer struct {
	mu       sync.Mutex
	listener net.Listener
	srv      *http.Server
	idle     *time.Timer
	waiters  int
	port     int
	idleFor  time.Duration
	// gen tags every idle timer so a callback that fired before a newer login
	// re-armed it cannot stop the listener that login installed.
	gen uint64
	// listenerGen tags the running listener. A waiter carries the generation
	// it joined, so a release from a login whose listener is already gone
	// cannot decrement a newer login's waiter count.
	listenerGen uint64
}

func newAutoclawLoopbackServer(port int, idleFor time.Duration) *autoclawLoopbackServer {
	return &autoclawLoopbackServer{port: port, idleFor: idleFor}
}

var autoclawLoopback = newAutoclawLoopbackServer(autoclawLoopbackPort, autoclawLoopbackTimeout)

// start takes one waiter and binds the registered loopback port when no
// listener is up yet. The mutex is held across the bind so two concurrent
// authorize calls cannot both try to claim the port and one of them fail with
// "address already in use" against a listener this process already owns.
//
// It returns the listener generation the waiter joined; release must be given
// that same value so a waiter from a listener that has since been torn down is
// ignored instead of closing the newer one.
func (s *autoclawLoopbackServer) start() (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiters++
	if s.listener != nil {
		s.armIdleLocked()
		return s.listenerGen, nil
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", s.addrLocked())
	if err != nil {
		s.waiters--
		return 0, err
	}
	s.listenerGen++
	gen := s.listenerGen
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveHTTP(w, r, gen)
	})
	s.listener = ln
	s.srv = srv
	s.armIdleLocked()

	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			log.Warn("oauth", "autoclaw loopback listener stopped", "err", serveErr.Error())
		}
	}()
	return gen, nil
}

// release drops one waiter from the listener generation it joined. A stale
// release from a login whose listener was already torn down (idle backstop or
// last waiter) is ignored: the listener it served is gone, and its waiter must
// not count against the listener a newer login installed.
func (s *autoclawLoopbackServer) release(gen uint64) {
	s.mu.Lock()
	if gen == 0 || gen != s.listenerGen {
		s.mu.Unlock()
		return
	}
	if s.waiters > 0 {
		s.waiters--
	}
	if s.waiters > 0 {
		s.mu.Unlock()
		return
	}
	srv, idle := s.takeLocked()
	s.mu.Unlock()
	shutdownLoopback(srv, idle)
}

// expireIdle is the idle backstop: a login whose callback never arrives
// cannot hold the port or a waiter forever. It only acts when the generation
// it was armed with is still current, so a stale callback that fired before a
// newer login re-armed the timer leaves that login's listener alone.
func (s *autoclawLoopbackServer) expireIdle(gen uint64) {
	s.mu.Lock()
	if gen != s.gen {
		s.mu.Unlock()
		return
	}
	srv, idle := s.takeLocked()
	s.mu.Unlock()
	shutdownLoopback(srv, idle)
}

// takeLocked clears the running listener and its waiters, returning the parts
// that still need shutting down. The caller must hold s.mu and must not
// perform I/O while holding it.
func (s *autoclawLoopbackServer) takeLocked() (*http.Server, *time.Timer) {
	s.gen++ // invalidate an idle callback already past its timer's Stop
	srv, idle := s.srv, s.idle
	s.srv, s.listener, s.idle = nil, nil, nil
	s.waiters = 0
	return srv, idle
}

// armIdleLocked restarts the idle window from the moment the most recent
// login started, so a pending login is never cut off mid-wait.
func (s *autoclawLoopbackServer) armIdleLocked() {
	if s.idle != nil {
		s.idle.Stop()
	}
	s.gen++
	gen := s.gen
	s.idle = time.AfterFunc(s.idleFor, func() { s.expireIdle(gen) })
}

func (s *autoclawLoopbackServer) addrLocked() string {
	return net.JoinHostPort(autoclawLoopbackHost, strconv.Itoa(s.port))
}

func shutdownLoopback(srv *http.Server, idle *time.Timer) {
	if idle != nil {
		idle.Stop()
	}
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
}

// serveHTTP shows the provider's redirect values for the operator to paste
// into the connect modal. The registered redirect URI is fixed to this
// listener, so there is no dashboard relay to hand the code to. gen is the
// listener generation that served the request, so the release it schedules
// cannot touch a newer listener.
func (s *autoclawLoopbackServer) serveHTTP(w http.ResponseWriter, r *http.Request, gen uint64) {
	if r.URL.Path != autoclawLoopbackPath {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	errCode := firstNonEmpty(q.Get("error"), q.Get("error_code"), q.Get("errorCode"))
	errDesc := firstNonEmpty(q.Get("error_description"), q.Get("error_desc"), q.Get("message"))
	code := firstNonEmpty(q.Get("code"), q.Get("access_token"), q.Get("token"), q.Get("refresh_token"), q.Get("refreshToken"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if errCode != "" {
		_, _ = fmt.Fprintf(w, `<!doctype html><html><body><p>AutoClaw authorization failed: %s %s</p></body></html>`, html.EscapeString(errCode), html.EscapeString(errDesc))
	} else {
		_, _ = fmt.Fprintf(w, `<!doctype html><html><body style="font-family:sans-serif;max-width:640px;margin:40px auto"><p>AutoClaw authorization received. Copy these values into the dashboard connect modal:</p><textarea style="width:100%%;height:8em" readonly>code: %s
state: %s</textarea><p>You can close this window afterwards.</p></body></html>`, html.EscapeString(code), html.EscapeString(state))
	}
	// One callback answers one waiter, not the shared listener: a concurrent
	// login must still be able to land its own redirect here.
	go s.release(gen)
}
