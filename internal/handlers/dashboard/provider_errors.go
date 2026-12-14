// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"strings"

	"9routerx/proxy/internal/handlers/chat"
	"9routerx/proxy/internal/handlerutil"
)

func providerErrorMessage(data map[string]any) string {
	nested, _ := data["error"].(map[string]any)
	for _, v := range []any{nested["message"], data["message"], data["error"], data["detail"]} {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// Only propagate recognized message fields. An upstream may echo credentials
// or send an entire HTML page, and the dashboard stores probe failures.
func providerErrorDetail(body []byte, secrets ...string) string {
	var data map[string]any
	if json.Unmarshal(body, &data) != nil {
		return ""
	}
	message := providerErrorMessage(data)
	return validateTruncate(string(chat.RedactUpstreamErrorBody([]byte(message), secrets...)), 512)
}

func writeCatalogError(w http.ResponseWriter, status int, body []byte, secrets ...string) {
	message := fmt.Sprintf("failed to fetch models: %d", status)
	if detail := providerErrorDetail(body, secrets...); detail != "" {
		message += " — " + detail
	}
	handlerutil.WriteJSONError(w, catalogErrorStatus(status), message)
}

// Only the gateway's own auth middleware can expire a dashboard session.
func catalogErrorStatus(status int) int {
	if status == http.StatusUnauthorized {
		return http.StatusBadGateway
	}
	return status
}
