package freemilk

import (
	"bytes"
	"errors"
	"net/http"
	"sync/atomic"
)

var (
	enabled     atomic.Bool
	ErrDisabled = errors.New("FreeMilk nonaktif. Atur FREEMILK_ENABLED=true untuk mengaktifkannya")
)

// SetEnabled publishes FREEMILK_ENABLED (default false) to all FreeMilk entry points.
func SetEnabled(v bool) { enabled.Store(v) }
func Enabled() bool     { return enabled.Load() }

type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string { return e.Message }

// Classify never returns the raw response, which can contain account data.
func Classify(status int, body []byte) *UpstreamError {
	lower := bytes.ToLower(body)
	for _, word := range []string{"allowance", "out of sips", "insufficient", "quota"} {
		if bytes.Contains(lower, []byte(word)) {
			return &UpstreamError{http.StatusTooManyRequests, "freemilk: kuota harian akun habis"}
		}
	}
	switch status {
	case http.StatusUnauthorized:
		return &UpstreamError{status, "freemilk: sesi ditolak, silakan login kembali"}
	case http.StatusForbidden:
		return &UpstreamError{status, "freemilk: akses klien ditolak. Periksa izin integrasi dan dukungan versi klien"}
	case http.StatusTooManyRequests:
		return &UpstreamError{status, "freemilk: terlalu banyak permintaan"}
	}
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	return &UpstreamError{status, "freemilk: permintaan ke layanan gagal"}
}
