// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"os"
	"testing"
)

// ALLOW_PRIVATE_NETWORKING lets the executor tests that drive
// proxy.ForwardOpenAI reach their own httptest servers; the URL-level dispatch
// guard would otherwise refuse the loopback URL before the request is built.
//
// ENABLE_WEB_EXECUTORS keeps the web-session transport tests focused on the
// transport: they drive the forwarder directly, not through the router. The
// policy tests that assert a lane is refused when the switch is off clear both
// this env var and the runtime flag themselves.
func TestMain(m *testing.M) {
	os.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	os.Setenv("ENABLE_WEB_EXECUTORS", "true")
	os.Exit(m.Run())
}
