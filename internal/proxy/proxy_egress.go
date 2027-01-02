// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"net/http"
	"net/url"
	"reflect"
)

// proxiesViaAssignment reports whether the caller's client routes through a proxy
// the operator deliberately chose, rather than one picked up from the ambient
// environment.
//
// The distinction decides whether a failed attempt may be re-sent direct. A proxy
// inherited from HTTP_PROXY — or a local sandbox the operator never asked for —
// refusing the tunnel is noise to route around, and going direct is the intended
// escape. A proxy pool assigned to the connection is the operator's stated egress
// path: re-dialing direct answers the request from the host's real IP, which is
// exactly what the assignment exists to prevent, so the failure must surface.
//
// The two are told apart by identity rather than by configuration: Go forbids
// comparing funcs, so the pointer of the transport's Proxy field is compared
// against http.ProxyFromEnvironment, the only proxy value the environment
// installs on its own.
func proxiesViaAssignment(client *http.Client) bool {
	if client == nil {
		return false
	}
	return transportProxyIsAssigned(client.Transport)
}

// ProxiesViaAssignment reports whether client routes through a proxy the
// operator deliberately assigned rather than one inherited from the
// environment. Exported for callers outside this package that decide whether a
// failed proxied request may be retried direct.
func ProxiesViaAssignment(client *http.Client) bool { return proxiesViaAssignment(client) }

// assignedProxyReporter is implemented by a RoundTripper that carries an
// operator-assigned proxy but is not one of the concrete transports named in
// transportProxyIsAssigned (a proxy-pool failover transport, for example).
// Without it such a wrapper falls through to default and is mistaken for
// ambient egress, which re-opens the direct replay the assignment forbids.
type assignedProxyReporter interface {
	AssignedProxy() bool
}

func transportProxyIsAssigned(rt http.RoundTripper) bool {
	switch t := rt.(type) {
	case nil:
		return false
	case *http.Transport:
		return proxyFuncIsAssigned(t.Proxy)
	case directReplayForbidder:
		// A transport marked no-direct-replay is an operator-assigned egress
		// path by construction (a relay or a strict pool), whatever its
		// concrete type.
		return t.forbidsDirectReplay()
	case assignedProxyReporter:
		return t.AssignedProxy()
	case *FallbackTransport:
		// FallbackTransport owns a Base/Direct pair and already escapes an
		// ambient proxy through its own Direct leg. Base is the path the caller
		// chose, so that is the one to inspect.
		return transportProxyIsAssigned(t.Base)
	default:
		return false
	}
}

func proxyFuncIsAssigned(proxy func(*http.Request) (*url.URL, error)) bool {
	if proxy == nil {
		return false
	}
	ambient := reflect.ValueOf(http.ProxyFromEnvironment).Pointer()
	return reflect.ValueOf(proxy).Pointer() != ambient
}
