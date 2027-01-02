// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package mitm

import (
	"net"
	"testing"
	"time"
)

// TestStartStopStress pins that a fast Stop-then-Start joins the previous
// accept loop and never Adds to the WaitGroup after Stop's Wait. Run with
// -race. It skips when 127.0.0.1:443 is unavailable (permissions or another
// instance).
func TestStartStopStress(t *testing.T) {
	s, err := NewServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Skipf("cannot bind 127.0.0.1:443: %v", err)
	}
	defer s.Stop()

	for i := 0; i < 20; i++ {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:443", 2*time.Second)
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		_ = conn.Close()

		s.Stop()
		if s.IsRunning() {
			t.Fatalf("still running after Stop at %d", i)
		}
		if err := s.Start(); err != nil {
			t.Fatalf("restart %d: %v", i, err)
		}
	}
}
