// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package mitm

import (
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAllDomains(t *testing.T) {
	domains := AllDomains()
	if len(domains) == 0 {
		t.Fatal("expected at least one intercepted domain")
	}
	found := false
	for _, d := range domains {
		if d == "cloudcode-pa.googleapis.com" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected cloudcode-pa.googleapis.com in domains")
	}
}

func TestGetHandler_stripsPort(t *testing.T) {
	h := getHandler("cloudcode-pa.googleapis.com:443")
	if h == nil {
		t.Error("expected handler even with :443 port suffix")
	}
}

func TestCertToPEM(t *testing.T) {
	caCert, _, err := generateRootCA()
	if err != nil {
		t.Fatalf("generateRootCA: %v", err)
	}
	pemBytes := certToPEM(caCert)
	if len(pemBytes) == 0 {
		t.Fatal("expected non-empty PEM")
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("expected valid PEM block")
	}
	if block.Type != "CERTIFICATE" {
		t.Errorf("expected CERTIFICATE block, got %s", block.Type)
	}
}

func TestGenerateLeafCert(t *testing.T) {
	caCert, caKey, err := generateRootCA()
	if err != nil {
		t.Fatalf("generateRootCA: %v", err)
	}

	leafCert, leafKey, err := GenerateLeafCert("test.example.com", caCert, caKey)
	if err != nil {
		t.Fatalf("GenerateLeafCert: %v", err)
	}
	if leafCert == nil || leafKey == nil {
		t.Fatal("expected non-nil cert and key")
	}

	if len(leafCert.DNSNames) != 1 || leafCert.DNSNames[0] != "test.example.com" {
		t.Errorf("expected DNSNames [test.example.com], got %v", leafCert.DNSNames)
	}

	if err := leafCert.CheckSignatureFrom(caCert); err != nil {
		t.Errorf("leaf cert signature not valid: %v", err)
	}
}

func TestPrivateKeyToPEM(t *testing.T) {
	_, caKey, err := generateRootCA()
	if err != nil {
		t.Fatalf("generateRootCA: %v", err)
	}
	pemBytes := privateKeyToPEM(caKey)
	if len(pemBytes) == 0 {
		t.Fatal("expected non-empty PEM")
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("expected valid PEM block")
	}
	if block.Type != "PRIVATE KEY" {
		t.Errorf("expected PRIVATE KEY block, got %s", block.Type)
	}
}

func TestRootCASaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "testCA.pem")
	keyPath := filepath.Join(dir, "testCA-key.pem")

	caCert, caKey, err := generateRootCA()
	if err != nil {
		t.Fatalf("generateRootCA: %v", err)
	}

	if err := saveRootCA(certPath, keyPath, caCert, caKey); err != nil {
		t.Fatalf("saveRootCA: %v", err)
	}

	loadedCert, loadedKey, err := loadRootCA(certPath, keyPath)
	if err != nil {
		t.Fatalf("loadRootCA: %v", err)
	}

	if !loadedCert.IsCA {
		t.Error("loaded cert should be CA")
	}
	if loadedKey == nil {
		t.Error("loaded key should not be nil")
	}
}

func TestHostsEntries(t *testing.T) {
	entries := hostsEntries()
	if !strings.Contains(entries, "cloudcode-pa.googleapis.com") {
		t.Error("expected antigravity domain in entries")
	}
	if !strings.Contains(entries, "chatgpt.com") {
		t.Error("expected codex domain in entries")
	}
	if !strings.Contains(entries, "# 9router-mitm") {
		t.Error("expected marker comment")
	}
}

func TestEnsureRootCA(t *testing.T) {
	dir := t.TempDir()

	cert, key, err := EnsureRootCA(dir)
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}
	if cert == nil || key == nil {
		t.Fatal("expected non-nil cert and key")
	}

	cert2, key2, err := EnsureRootCA(dir)
	if err != nil {
		t.Fatalf("EnsureRootCA second call: %v", err)
	}
	if !cert.Equal(cert2) {
		t.Error("second call should return cached cert")
	}
	_ = key2
}

func TestMITMDir(t *testing.T) {
	dir := MITMDir("/tmp/test")
	want := filepath.FromSlash("/tmp/test/mitm")
	if !strings.HasSuffix(dir, want) {
		t.Errorf("expected suffix %s, got %s", want, dir)
	}
}

func TestCertDir(t *testing.T) {
	dir := CertDir("/tmp/test")
	want := filepath.FromSlash("/tmp/test/mitm/certs")
	if !strings.HasSuffix(dir, want) {
		t.Errorf("expected suffix %s, got %s", want, dir)
	}
}

func TestGetOrCreateLeafCert(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, err := EnsureRootCA(dir)
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}

	cert1, key1, err := GetOrCreateLeafCert(dir, "test.example.com", caCert, caKey)
	if err != nil {
		t.Fatalf("GetOrCreateLeafCert: %v", err)
	}

	cert2, key2, err := GetOrCreateLeafCert(dir, "test.example.com", caCert, caKey)
	if err != nil {
		t.Fatalf("GetOrCreateLeafCert second call: %v", err)
	}

	if !cert1.Equal(cert2) {
		t.Error("second call should return cached cert")
	}
	_ = key1
	_ = key2
}

func TestManagerStatus_noInit(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)
	status := mgr.Status()
	if running, _ := status["running"].(bool); running {
		t.Error("expected not running before Enable")
	}
}

func TestNewServer_noCA(t *testing.T) {
	dir := t.TempDir()
	os.RemoveAll(dir)

	srv, err := NewServer(dir)
	if err != nil {
		t.Fatalf("NewServer should create CA: %v", err)
	}
	if srv == nil {
		t.Fatal("expected non-nil server")
	}
}

// deadlineRecorder records the read deadlines its conn is given, so a test can
// see whether a stalled peer is bounded without waiting the timeout out.
type deadlineRecorder struct {
	net.Conn
	mu     sync.Mutex
	readDL []time.Time
}

func (c *deadlineRecorder) SetReadDeadline(t time.Time) error {
	c.record(t)
	return c.Conn.SetReadDeadline(t)
}

func (c *deadlineRecorder) SetDeadline(t time.Time) error {
	c.record(t)
	return c.Conn.SetDeadline(t)
}

func (c *deadlineRecorder) record(t time.Time) {
	c.mu.Lock()
	c.readDL = append(c.readDL, t)
	c.mu.Unlock()
}

func (c *deadlineRecorder) deadlineCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.readDL)
}

func (c *deadlineRecorder) lastReadDeadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.readDL) == 0 {
		return time.Time{}, false
	}
	return c.readDL[len(c.readDL)-1], true
}

// waitFor polls cond for up to d. The assertions below are about what was set,
// not about timing, so the poll only needs to outlast the goroutine starting.
func waitFor(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// TestHandleConnBoundsStalledHandshake pins a deadline before the TLS
// handshake: a peer that connects and sends nothing used to pin the goroutine
// and socket forever.
func TestHandleConnBoundsStalledHandshake(t *testing.T) {
	s := &Server{baseDir: t.TempDir(), active: make(map[net.Conn]struct{})}
	serverRaw, clientRaw := net.Pipe()
	defer clientRaw.Close()
	rec := &deadlineRecorder{Conn: serverRaw}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleConn(tls.Server(rec, &tls.Config{}))
	}()

	got := waitFor(2*time.Second, func() bool { return rec.deadlineCount() > 0 })
	serverRaw.Close()
	<-done
	if !got {
		t.Fatal("no deadline was set before the TLS handshake: a silent peer holds the goroutine forever")
	}
	if dl, _ := rec.lastReadDeadline(); dl.IsZero() {
		t.Fatal("the handshake deadline is zero")
	}
}

// TestHandleConnKeepsAReadDeadlineForTheBody pins that the deadline is not
// cleared after the headers while the body is still being read: a peer that
// trickles the body otherwise holds the connection indefinitely.
func TestHandleConnKeepsAReadDeadlineForTheBody(t *testing.T) {
	dir := t.TempDir()
	caCert, caKey, err := EnsureRootCA(dir)
	if err != nil {
		t.Fatalf("EnsureRootCA: %v", err)
	}
	leafCert, leafKey, err := GetOrCreateLeafCert(dir, "chatgpt.com", caCert, caKey)
	if err != nil {
		t.Fatalf("GetOrCreateLeafCert: %v", err)
	}
	pair, err := tls.X509KeyPair(certToPEM(leafCert), privateKeyToPEM(leafKey))
	if err != nil {
		t.Fatalf("X509KeyPair: %v", err)
	}

	s := &Server{baseDir: dir, active: make(map[net.Conn]struct{})}
	serverRaw, clientRaw := net.Pipe()
	rec := &deadlineRecorder{Conn: serverRaw}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleConn(tls.Server(rec, &tls.Config{Certificates: []tls.Certificate{pair}}))
	}()

	client := tls.Client(clientRaw, &tls.Config{InsecureSkipVerify: true, ServerName: "chatgpt.com"})
	if err := client.Handshake(); err != nil {
		serverRaw.Close()
		<-done
		t.Fatalf("client handshake: %v", err)
	}
	// Headers are complete; the body promises more than it sends, so the
	// server blocks in the body read.
	fmt.Fprintf(client, "POST /v1/x HTTP/1.1\r\nHost: chatgpt.com\r\nContent-Length: 100\r\n\r\n0123456789")

	// Two deadlines are expected: one for the headers and one for the body.
	got := waitFor(2*time.Second, func() bool { return rec.deadlineCount() >= 2 })
	dl, _ := rec.lastReadDeadline()
	clientRaw.Close()
	serverRaw.Close()
	<-done
	if !got {
		t.Fatal("no read deadline was set for the request")
	}
	if dl.IsZero() {
		t.Fatal("the read deadline was cleared before the body was read: a trickling peer holds the connection forever")
	}
}

// chanListener feeds acceptLoop from a channel so a test can open many
// connections without binding a port.
type chanListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newChanListener() *chanListener {
	return &chanListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return &net.TCPAddr{} }

// TestAcceptLoopCapsConnections pins the in-flight connection cap: each
// connection is one goroutine, one socket and up to a 10 MiB body, and any
// local process can open them.
func TestAcceptLoopCapsConnections(t *testing.T) {
	l := newChanListener()
	s := &Server{baseDir: t.TempDir(), listener: l, active: make(map[net.Conn]struct{}), running: true}
	go s.acceptLoop(l, make(chan struct{}))

	const maxConns = 64
	const extra = 50
	var clients []net.Conn
	feed := func(n int) {
		for range n {
			serverSide, clientSide := net.Pipe()
			clients = append(clients, clientSide)
			// A TLS conn that never receives a ClientHello blocks in handshake,
			// like a real idle peer.
			l.conns <- tls.Server(serverSide, &tls.Config{})
		}
	}
	go feed(maxConns + extra)

	waitFor(2*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.active) >= maxConns
	})
	time.Sleep(100 * time.Millisecond) // let acceptLoop process the remaining conns

	s.mu.Lock()
	active := len(s.active)
	s.mu.Unlock()
	if active > maxConns {
		t.Fatalf("active connections = %d, want at most %d", active, maxConns)
	}

	l.Close()
	for _, c := range clients {
		c.Close()
	}
	s.Stop()
}

// TestRemoveHostsBlockDeletesTheWholeBlock pins that disable removes the domain
// redirects too, not just the marker line.
func TestRemoveHostsBlockDeletesTheWholeBlock(t *testing.T) {
	content := "127.0.0.1 localhost\n\n# 9router-mitm\n127.0.0.1 chatgpt.com\n127.0.0.1 api.githubcopilot.com\n# end 9router-mitm\n10.0.0.1 after.example\n"

	got := removeHostsBlock(content)

	for _, leftover := range []string{"chatgpt.com", "api.githubcopilot.com", "9router-mitm"} {
		if strings.Contains(got, leftover) {
			t.Errorf("the block survived removal: %q still present in %q", leftover, got)
		}
	}
	for _, kept := range []string{"127.0.0.1 localhost", "10.0.0.1 after.example"} {
		if !strings.Contains(got, kept) {
			t.Errorf("removal dropped unrelated line %q: %q", kept, got)
		}
	}
}
