package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"webmail/internal/db"
	"webmail/internal/mail"
)

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	group := r.URL.Query().Get("group")
	contacts, err := s.Store.ListContacts(q, group)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	groups, _ := s.Store.ListContactGroups()
	writeJSON(w, http.StatusOK, map[string]any{
		"contacts": contacts,
		"groups":   groups,
	})
}

func (s *Server) handleCreateContact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		Email     string `json:"email"`
		GroupName string `json:"groupName"`
		Notes     string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	contact, err := s.Store.UpsertManualContact(&db.Contact{
		Name:      body.Name,
		Email:     body.Email,
		GroupName: body.GroupName,
		Notes:     body.Notes,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"contact": contact})
}

func (s *Server) handleUpdateContact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetContact(id)
	if err != nil || existing == nil {
		writeError(w, http.StatusNotFound, "联系人不存在")
		return
	}
	var body struct {
		Name      string `json:"name"`
		Email     string `json:"email"`
		GroupName string `json:"groupName"`
		Notes     string `json:"notes"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	updated, err := s.Store.UpdateContact(id, body.Name, body.Email, body.GroupName, body.Notes)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "该邮箱地址已存在于通讯录中")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contact": updated})
}

func (s *Server) handleDeleteContact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteContact(id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleImportContactsFromMail(w http.ResponseWriter, r *http.Request) {
	imported, scanned, err := s.Store.ImportContactsFromLocalMessages()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "从邮件提取联系人失败: "+err.Error())
		return
	}
	contacts, _ := s.Store.ListContacts("", "")
	groups, _ := s.Store.ListContactGroups()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"imported": imported,
		"scanned":  scanned,
		"contacts": contacts,
		"groups":   groups,
	})
}

func (s *Server) handleSyncRemoteContacts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccountID string `json:"accountId"`
	}
	_ = decodeJSON(r, &body)
	accountID := strings.TrimSpace(body.AccountID)
	if accountID == "" {
		accountID = strings.TrimSpace(r.URL.Query().Get("accountId"))
	}

	var targets []*db.Account
	if accountID != "" {
		acc, err := s.Store.GetAccount(accountID)
		if err != nil || acc == nil {
			writeError(w, http.StatusNotFound, "邮箱账号不存在")
			return
		}
		targets = []*db.Account{acc}
	} else {
		all, err := s.Store.ListAccounts()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		targets = all
	}

	results := make([]*mail.RemoteContactSyncResult, 0, len(targets))
	totalAdded := 0
	totalUpdated := 0
	totalFetched := 0

	for _, acc := range targets {
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		res := s.Mail.SyncRemoteContacts(ctx, acc)
		cancel()
		results = append(results, res)
		totalAdded += res.Added
		totalUpdated += res.Updated
		totalFetched += res.TotalFetched
	}

	contacts, _ := s.Store.ListContacts("", "")
	groups, _ := s.Store.ListContactGroups()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"results":      results,
		"totalFetched": totalFetched,
		"totalAdded":   totalAdded,
		"totalUpdated": totalUpdated,
		"contacts":     contacts,
		"groups":       groups,
	})
}
