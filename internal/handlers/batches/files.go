// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package batches

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/log"
	"github.com/yanstd888/9routerx/internal/middleware"
)

// requestKeyID is the authenticated gateway key's id, or "" when the handler
// runs without one. The API routes sit behind RequireApiKey, so a real request
// always carries a key; the empty id is what test routers and internal callers
// get, and it only ever matches rows stored without an owner.
func requestKeyID(r *http.Request) string {
	if key := middleware.GetAuthenticatedApiKey(r); key != nil {
		return key.ID
	}
	return ""
}

// FileHandler handles file-related API endpoints for batch processing.
type FileHandler struct {
	repo *db.Repo
}

func NewFileHandler(repo *db.Repo) *FileHandler {
	return &FileHandler{repo: repo}
}

// HandleCreateFile handles POST /v1/files and POST /files
// Accepts multipart/form-data with "file" field and optional "purpose" field.
func (h *FileHandler) HandleCreateFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	r.Body = http.MaxBytesReader(w, r.Body, middleware.MediaMaxFileUploadBytes)
	err := r.ParseMultipartForm(middleware.MediaMaxFileUploadBytes)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			handlerutil.WriteJSONError(w, http.StatusRequestEntityTooLarge, "Upload exceeds 32 MB limit")
			return
		}
		// Parse errors can name the temp file it spilled to, so the detail
		// stays in the log. The two sentinel causes are fixed sentences and
		// tell the client what to change, so they are safe to keep.
		log.Error("files", "parse multipart failed", "error", err)
		msg := "Failed to parse multipart form"
		if errors.Is(err, http.ErrMissingBoundary) || errors.Is(err, http.ErrNotMultipart) {
			msg += ": " + err.Error()
		}
		handlerutil.WriteJSONError(w, http.StatusBadRequest, msg)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Missing 'file' field in multipart form")
		return
	}
	defer func() { _ = file.Close() }()

	purpose := r.FormValue("purpose")
	if purpose == "" {
		purpose = "batch"
	}

	content, err := io.ReadAll(file)
	if err != nil {
		log.Error("files", "read upload failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to read file content")
		return
	}

	fileID := db.GenerateFileID()
	now := time.Now().Unix()

	f := &db.File{
		ID:        fileID,
		Filename:  header.Filename,
		Bytes:     int64(len(content)),
		Purpose:   purpose,
		CreatedAt: now,
		Content:   content,
		APIKeyID:  requestKeyID(r),
	}

	if err := h.repo.SaveFile(ctx, f); err != nil {
		log.Error("files", "save failed", "error", err, "file_id", fileID)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to save file")
		return
	}

	response := map[string]any{
		"id":         fileID,
		"object":     "file",
		"bytes":      f.Bytes,
		"created_at": f.CreatedAt,
		"filename":   f.Filename,
		"purpose":    f.Purpose,
	}

	handlerutil.WriteJSON(w, http.StatusCreated, response)
}

// HandleListFiles handles GET /v1/files and GET /files
func (h *FileHandler) HandleListFiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	purpose := r.URL.Query().Get("purpose")

	files, err := h.repo.ListFiles(ctx, purpose, requestKeyID(r))
	if err != nil {
		log.Error("files", "list failed", "error", err)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to list files")
		return
	}

	data := make([]map[string]any, len(files))
	for i, f := range files {
		data[i] = map[string]any{
			"id":         f.ID,
			"object":     "file",
			"bytes":      f.Bytes,
			"created_at": f.CreatedAt,
			"filename":   f.Filename,
			"purpose":    f.Purpose,
		}
	}

	response := map[string]any{
		"object": "list",
		"data":   data,
	}

	handlerutil.WriteJSON(w, http.StatusOK, response)
}

// HandleGetFile handles GET /v1/files/{file_id} and GET /files/{file_id}
func (h *FileHandler) HandleGetFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	fileID := r.PathValue("file_id")
	if fileID == "" {
		fileID = chi.URLParam(r, "file_id")
	}
	if fileID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Missing file_id")
		return
	}

	f, err := h.repo.GetFile(ctx, fileID, requestKeyID(r))
	if err != nil {
		if errors.Is(err, db.ErrFileNotFound) {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "File not found")
			return
		}
		log.Error("files", "get failed", "error", err, "file_id", fileID)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to get file")
		return
	}

	response := map[string]any{
		"id":         f.ID,
		"object":     "file",
		"bytes":      f.Bytes,
		"created_at": f.CreatedAt,
		"filename":   f.Filename,
		"purpose":    f.Purpose,
	}

	handlerutil.WriteJSON(w, http.StatusOK, response)
}

// HandleGetFileContent handles GET /v1/files/{file_id}/content and GET /files/{file_id}/content
func (h *FileHandler) HandleGetFileContent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	fileID := r.PathValue("file_id")
	if fileID == "" {
		fileID = chi.URLParam(r, "file_id")
	}
	if fileID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Missing file_id")
		return
	}

	content, err := h.repo.GetFileContent(ctx, fileID, requestKeyID(r))
	if err != nil {
		if errors.Is(err, db.ErrFileNotFound) {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "File not found")
			return
		}
		log.Error("files", "get content failed", "error", err, "file_id", fileID)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to get file content")
		return
	}

	w.Header().Set("Content-Type", "application/binary")
	_, _ = w.Write(content)
}

// HandleDeleteFile handles DELETE /v1/files/{file_id} and DELETE /files/{file_id}
func (h *FileHandler) HandleDeleteFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	fileID := r.PathValue("file_id")
	if fileID == "" {
		fileID = chi.URLParam(r, "file_id")
	}
	if fileID == "" {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "Missing file_id")
		return
	}

	err := h.repo.DeleteFile(ctx, fileID, requestKeyID(r))
	if err != nil {
		if errors.Is(err, db.ErrFileNotFound) {
			handlerutil.WriteJSONError(w, http.StatusNotFound, "File not found")
			return
		}
		log.Error("files", "delete failed", "error", err, "file_id", fileID)
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "Failed to delete file")
		return
	}

	response := map[string]any{
		"id":      fileID,
		"object":  "file",
		"deleted": true,
	}

	handlerutil.WriteJSON(w, http.StatusOK, response)
}
