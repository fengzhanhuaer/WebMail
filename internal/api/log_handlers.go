package api

import (
	"net/http"
	"strconv"

	"webmail/internal/applog"
)

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	logs := applog.List(q.Get("level"), q.Get("category"), limit)
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	applog.Clear()
	applog.Info("system", "日志已清空")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
