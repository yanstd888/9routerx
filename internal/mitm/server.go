// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package mitm

import (
	"bufio"
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"github.com/yanstd888/9routerx/internal/log"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yanstd888/9routerx/internal/mitm/handlers"
)

// toolDomains maps SNI hostname → handler function.
var toolHandlers = map[string]func(http.ResponseWriter, *http.Request, []byte){
	"cloudcode-pa.googleapis.com":       handlers.HandleAntigravity,
	"daily-cloudcode-pa.googleapis.com": handlers.HandleAntigravity,
	"chatgpt.com":                       handlers.HandleCodex,
	"api.chatgpt.com":                   handlers.HandleCodex,
	"api.githubcopilot.com":             handlers.HandleCopilot,
	"api.cursor.com":                    handlers.HandleCursor,
	"api2.cursor.com":                   handlers.HandleCursor,
	"runtime.us-east-1.kiro.dev":        handlers.HandleKiro,
}

// getHandler returns the handler for a given hostname, or nil if not intercepted.
func getHandler(host string) func(http.ResponseWriter, *http.Request, []byte) {
	host = strings.TrimSuffix(host, ":443")
	host = strings.ToLower(host)
	if h, ok := toolHandlers[host]; ok {
		return h
	}
	return nil
}

// maxBodyBounds caps a single intercepted request body so an attacker cannot
// exhaust memory with an unbounded upload.
const maxBodyBounds = 10 << 20 // 10 MiB

const (
	// maxConnections bounds in-flight intercepted connections: each one is a
	// goroutine, a socket and up to maxBodyBounds of body memory, and any local
	// process can open them.
	maxConnections = 64
	// tlsHandshakeTimeout bounds a connection before the TLS handshake has
	// completed; a peer that connects and sends nothing would otherwise pin
	// the goroutine and socket forever.
	tlsHandshakeTimeout = 10 * time.Second
	// requestReadTimeout bounds reading the request headers and then the body:
	// IdleTimeout does not apply to an in-flight request, so a peer that
	// trickles bytes after the handshake would otherwise hold it indefinitely.
	requestReadTimeout = 30 * time.Second
)

// Server is the MITM TLS proxy server.
type Server struct {
	baseDir    string
	listener   net.Listener
	mu         sync.Mutex
	running    bool
	acceptDone chan struct{}         // closed when the current accept loop exits
	conns      sync.WaitGroup        // tracks in-flight handleConn goroutines
	active     map[net.Conn]struct{} // connections closed on Stop (guarded by mu)
}

// NewServer creates a MITM server with root CA in the given base directory.
func NewServer(baseDir string) (*Server, error) {
	_, _, err := EnsureRootCA(baseDir)
	if err != nil {
		return nil, fmt.Errorf("mitm root CA: %w", err)
	}

	return &Server{
		baseDir: baseDir,
		active:  make(map[net.Conn]struct{}),
	}, nil
}

// Start begins listening on port 443 with TLS SNI.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		return fmt.Errorf("MITM server already running")
	}

	caCert, caKey, err := EnsureRootCA(s.baseDir)
	if err != nil {
		return fmt.Errorf("ensure root CA: %w", err)
	}

	tlsConfig := &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if getHandler(hello.ServerName) == nil {
				return nil, fmt.Errorf("domain not intercepted: %s", hello.ServerName)
			}
			leafCert, leafKey, err := GetOrCreateLeafCert(s.baseDir, hello.ServerName, caCert, caKey)
			if err != nil {
				return nil, fmt.Errorf("get leaf cert for %s: %w", hello.ServerName, err)
			}
			leafDER, err := tls.X509KeyPair(
				certToPEM(leafCert),
				privateKeyToPEM(leafKey),
			)
			if err != nil {
				return nil, fmt.Errorf("X509KeyPair for %s: %w", hello.ServerName, err)
			}
			return &leafDER, nil
		},
	}

	// Bind loopback only. This is an outbound local proxy (DNS entries redirect
	// tool domains to localhost); exposing it on all interfaces would let any
	// LAN client use it as an unauthenticated open proxy.
	listener, err := tls.Listen("tcp", "127.0.0.1:443", tlsConfig)
	if err != nil {
		return fmt.Errorf("listen 127.0.0.1:443: %w (try: sudo or CAP_NET_BIND_SERVICE)", err)
	}

	s.listener = listener
	s.running = true
	done := make(chan struct{})
	s.acceptDone = done

	go s.acceptLoop(listener, done)

	log.Info("mitm", "TLS proxy listening")
	return nil
}

func (s *Server) acceptLoop(listener net.Listener, done chan struct{}) {
	defer close(done)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if !s.ownsListener(listener) {
				return
			}
			log.Error("mitm", "accept error", "error", err)
			continue
		}
		s.mu.Lock()
		// The loop may have accepted this connection just before Stop closed
		// the listener. Check ownership before Add: a positive Add racing
		// WaitGroup.Wait is a misuse, and a new Start must not inherit an old
		// loop's connection.
		if !s.running || s.listener != listener {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(s.active) >= maxConnections {
			s.mu.Unlock()
			_ = conn.Close()
			continue
		}
		s.conns.Add(1)
		s.active[conn] = struct{}{}
		s.mu.Unlock()
		go func() {
			defer s.conns.Done()
			defer func() {
				s.mu.Lock()
				delete(s.active, conn)
				s.mu.Unlock()
			}()
			s.handleConn(conn)
		}()
	}
}

// ownsListener reports whether listener still belongs to the running server.
// An old accept loop must not spin on a closed listener after a fast
// Stop-then-Start replaced it.
func (s *Server) ownsListener(listener net.Listener) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running && s.listener == listener
}

func (s *Server) handleConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return
	}
	// The handshake is bounded too: a peer that connects and sends nothing
	// must not pin this goroutine and socket forever.
	_ = conn.SetDeadline(time.Now().Add(tlsHandshakeTimeout))
	if err := tlsConn.HandshakeContext(context.Background()); err != nil {
		return
	}
	// Only reads are bounded from here: a handler may stream its response.
	_ = conn.SetWriteDeadline(time.Time{})

	// D2-FA-2: set a read deadline to prevent slow-loris-style connection
	// exhaustion. Without this, a peer that negotiates SNI then sends an
	// incomplete body holds one goroutine+socket indefinitely.
	_ = conn.SetReadDeadline(time.Now().Add(requestReadTimeout))
	req, err := http.ReadRequest(bufio.NewReader(tlsConn))
	if err != nil {
		return
	}

	host := req.Host
	if host == "" {
		host = tlsConn.ConnectionState().ServerName
	}

	handler := getHandler(host)
	if handler == nil {
		return
	}

	// The body is read after the headers, so it gets its own budget: clearing
	// the deadline here is what let a trickling peer hold the connection.
	_ = conn.SetReadDeadline(time.Now().Add(requestReadTimeout))
	body, err := io.ReadAll(io.LimitReader(req.Body, maxBodyBounds+1))
	if err != nil {
		return
	}
	if len(body) > maxBodyBounds {
		return // body too large — drop the connection rather than proxy a truncated request
	}

	rw := newResponseWriter(tlsConn)
	handler(rw, req, body)
}

// Stop gracefully shuts down the MITM server. It closes the listener so
// acceptLoop exits, closes any live connections (so blocked reads/handshakes
// return), then waits for in-flight handlers so their goroutines are not leaked.
func (s *Server) Stop() {
	s.mu.Lock()
	s.running = false
	listener := s.listener
	s.listener = nil
	done := s.acceptDone
	s.acceptDone = nil
	if listener != nil {
		_ = listener.Close()
	}
	for conn := range s.active {
		_ = conn.Close()
	}
	s.mu.Unlock()

	s.conns.Wait()
	// Join the accept loop so a fast Stop-then-Start cannot leave two loops
	// (or a loop from the previous run) alive.
	if done != nil {
		<-done
	}
}

// IsRunning returns whether the server is active.
func (s *Server) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// responseWriter wraps a net.Conn as an http.ResponseWriter.
type responseWriter struct {
	conn        net.Conn
	header      http.Header
	wroteHeader bool
}

func newResponseWriter(conn net.Conn) *responseWriter {
	return &responseWriter{
		conn:   conn,
		header: make(http.Header),
	}
}

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	return w.conn.Write(b)
}

func (w *responseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	status := http.StatusText(code)
	_, _ = fmt.Fprintf(w.conn, "HTTP/1.1 %d %s\r\n", code, status)
	for k, vs := range w.header {
		for _, v := range vs {
			_, _ = fmt.Fprintf(w.conn, "%s: %s\r\n", k, v)
		}
	}
	_, _ = fmt.Fprint(w.conn, "\r\n")
}

// certToPEM returns the PEM-encoded bytes of an x509 certificate.
func certToPEM(cert *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

// privateKeyToPEM returns the PEM-encoded bytes of a private key.
func privateKeyToPEM(key crypto.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}
