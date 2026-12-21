//go:build !darwin && !linux

// 9RouterX — source port and modifications by https://github.com/yanstd888/
package handoff

import (
	"net"
	"time"
)

// This is the Windows stub: the socket is never handed over here, and a
// restart waits for the gateway to be idle as before. Active stays false even
// with the env set, and the caller logs ErrUnsupported and takes the old path.

func supported() bool { return false }

// Offer is the Unix one's; here none is ever made.
type Offer struct{}

func Open(dir, exe string) (*Offer, error) { return nil, ErrUnsupported }

// Conn is the Unix one's.
type Conn struct{ Hello Hello }

// Taken is the Unix one's.
type Taken struct {
	Listener net.Listener
	Meta     Meta
}

// Take finds nothing to take here.
func Take(dir, exe string, hello Hello, timeout time.Duration) (*Taken, error) { return nil, nil }

func (t *Taken) Ack() error { return nil }
func (t *Taken) Close()     {}

func alive(pid int) bool { return false }

// ServeListener is always nil here.
func ServeListener() net.Listener { return nil }

func SetServeListener(ln net.Listener) {}

func Hold(ln net.Listener) error { return ErrUnsupported }
func Held() bool                 { return false }
func CloseHeld()                 {}

// HandOver cannot hand anything over here; the caller falls back to the plain
// restart.
func HandOver(dir string, spawn func()) error { return ErrUnsupported }
