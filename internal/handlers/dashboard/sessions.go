// 9RouterX — source port and modifications by https://github.com/yanstd888/
package dashboard

import (
	"net/http"
	"time"

	"github.com/yanstd888/9routerx/internal/agentmemory"
	"github.com/yanstd888/9routerx/internal/config"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/sessionvault"
)

// sessionStore is the vault over this handler's database: the same sealing the
// web executor writes through, read here for listing and distilling.
func (h *DashboardHandler) sessionStore() *sessionvault.Store {
	return sessionvault.New(h.Repo)
}

// memoryStore is the agent-memory file under the data dir. It is opened per
// request, like every store the dashboard reads, so a distill run by another
// request is seen at once.
func (h *DashboardHandler) memoryStore() *agentmemory.Store {
	return agentmemory.Open(agentmemory.Path(config.ResolveDataDir()))
}

// HandleSessions serves GET /api/sessions: the stored web sessions as the
// vault lists them. SessionData is json:"-", so the material never leaves the
// server, sealed or not.
func (h *DashboardHandler) HandleSessions(w http.ResponseWriter, r *http.Request) {
	entries, err := h.sessionStore().List(r.Context())
	if err != nil {
		log.Error("sessions", "list failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "sessions: read failed")
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"sessions": entries})
}

// HandleSessionMemories serves GET /api/sessions/memories: the distilled
// memories, read-only. It never distills: a GET has no side effects.
func (h *DashboardHandler) HandleSessionMemories(w http.ResponseWriter, r *http.Request) {
	memories, err := h.memoryStore().All()
	if err != nil {
		log.Error("sessions", "memory read failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "memories: read failed")
		return
	}
	if memories == nil {
		memories = []agentmemory.Memory{}
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{"memories": memories})
}

// HandleDistillSessions serves POST /api/sessions/distill: it reads every
// stored session through the vault and keeps the memories of those changed
// since the last run. The explicit call is the whole activation: nothing
// distills on its own.
func (h *DashboardHandler) HandleDistillSessions(w http.ResponseWriter, r *http.Request) {
	res, err := h.memoryStore().Distill(r.Context(), h.sessionStore(), time.Now())
	if err != nil {
		// A partly done run still reports what it read and added; the caller
		// retries and the cursors keep it from doing it twice. The error chain
		// carries vault account ids and the memory-file path, so it stays in
		// the server log and the client gets the fixed message.
		log.Error("sessions", "distill failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "distill: run failed")
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, res)
}
