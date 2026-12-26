// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"

	"github.com/yanstd888/9routerx/internal/handlers/chat"
	"github.com/yanstd888/9routerx/internal/handlerutil"
)

// HandleAvailableModels serves the dashboard's providers-overview summary: how
// many models the gateway can call right now. GET /api/models/available.
//
// It lives in the dashboard group for the same reason HandleJailbreakModelCatalog
// does: GET /api/models sits behind RequireApiKey, and the SPA sends a session
// cookie rather than an engine key. Calling the engine route from the dashboard
// answered 401, which the client's unauthorized handler treated as an expired
// session and bounced the operator to the login screen — opening the providers
// overview logged them out. This route answers the same connection-scoped list
// minus the per-key access filter, because an operator with a dashboard session
// already sees every connection.
func (h *DashboardHandler) HandleAvailableModels(w http.ResponseWriter, r *http.Request) {
	chatH := chat.NewChatHandler(h.Repo, nil)
	result := chatH.BuildModelsListResult(r.Context(), chat.ListModeConnected)
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"count":       len(result.Models),
		"connections": result.Connections,
		"mode":        result.Mode,
	})
}
