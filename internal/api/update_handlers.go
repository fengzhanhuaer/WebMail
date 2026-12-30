package api

import (
	"context"
	"net/http"
	"time"
)

func (s *Server) handleSystemVersion(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		writeError(w, http.StatusServiceUnavailable, "更新模块未初始化")
		return
	}
	writeJSON(w, http.StatusOK, s.Updater.Current())
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		writeError(w, http.StatusServiceUnavailable, "更新模块未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	res, err := s.Updater.CheckUpdate(ctx, "")
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if s.Updater == nil {
		writeError(w, http.StatusServiceUnavailable, "更新模块未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()

	latest, restartFn, err := s.Updater.ApplyUpdate(ctx, "")
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"restarting": true,
		"version":    latest.Version,
		"commit":     latest.Commit,
		"message":    "新版本已校验完成，正在无缝重启服务…",
	})

	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	go restartFn()
}
