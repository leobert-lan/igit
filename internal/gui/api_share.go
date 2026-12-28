package gui

import (
	"errors"
	"net/http"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/service"
)

func (s *Server) registerShareRoutes(mux *http.ServeMux) {
	// Vault
	mux.HandleFunc("/api/vault/status", s.auth.protectAPI(s.handleVaultStatus))
	mux.HandleFunc("/api/vault/init", s.auth.protectAPI(s.handleVaultInit))
	mux.HandleFunc("/api/vault/unlock", s.auth.protectAPI(s.handleVaultUnlock))
	mux.HandleFunc("/api/vault/lock", s.auth.protectAPI(s.handleVaultLock))
	mux.HandleFunc("/api/vault/password", s.auth.protectAPI(s.handleVaultPassword))
	mux.HandleFunc("/api/vault/protection", s.auth.protectAPI(s.handleVaultProtection))
	mux.HandleFunc("/api/vault/autolock", s.auth.protectAPI(s.handleVaultAutoLock))

	// Providers
	mux.HandleFunc("/api/providers", s.auth.protectAPI(s.handleProvidersList))
	mux.HandleFunc("/api/providers/save", s.auth.protectAPI(s.handleProviderSave))
	mux.HandleFunc("/api/providers/delete", s.auth.protectAPI(s.handleProviderDelete))
	mux.HandleFunc("/api/providers/test", s.auth.protectAPI(s.handleProviderTest))
	mux.HandleFunc("/api/providers/android-endpoint", s.auth.protectAPI(s.handleAndroidEndpoint))
	mux.HandleFunc("/api/providers/gitea/mint-token", s.auth.protectAPI(s.handleGiteaMintToken))

	// SSH Passphrase Cache & Vault Keys
	mux.HandleFunc("/api/ssh-keys", s.auth.protectAPI(s.handleSSHKeysList))
	mux.HandleFunc("/api/ssh-keys/save", s.auth.protectAPI(s.handleSSHKeySave))
	mux.HandleFunc("/api/ssh-keys/delete", s.auth.protectAPI(s.handleSSHKeyDelete))
	mux.HandleFunc("/api/ssh-keys/clear-session", s.auth.protectAPI(s.handleSSHKeysClearSession))

	// Share
	mux.HandleFunc("/api/share/prepare", s.auth.protectAPI(s.handleSharePrepare))
	mux.HandleFunc("/api/share/execute", s.auth.protectAPI(s.handleShareExecute))
}

func (s *Server) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.GetVaultStatus())
}

func (s *Server) handleVaultInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Protected       *bool  `json:"protected"`
		Password        string `json:"password"`
		AutoLockMinutes int    `json:"auto_lock_minutes"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	protected := true
	if body.Protected != nil {
		protected = *body.Protected
	}
	st, err := s.svc.InitVault(protected, body.Password, body.AutoLockMinutes)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVaultUnlock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	st, err := s.svc.UnlockVault(body.Password)
	if err != nil {
		writeGitOpsError(w, http.StatusUnauthorized, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVaultLock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.svc.LockVault())
}

func (s *Server) handleVaultPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.ChangeVaultPassword(body.OldPassword, body.NewPassword); err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.svc.GetVaultStatus())
}

func (s *Server) handleVaultProtection(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Protected       bool   `json:"protected"`
		Password        string `json:"password"`
		AutoLockMinutes int    `json:"auto_lock_minutes"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	st, err := s.svc.SetVaultProtection(body.Protected, body.Password, body.AutoLockMinutes)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleVaultAutoLock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		AutoLockMinutes int `json:"auto_lock_minutes"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	st, err := s.svc.SetVaultAutoLock(body.AutoLockMinutes)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleProvidersList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	guides := map[string]provider.TokenGuide{}
	for _, t := range provider.AllTypes() {
		if g, err := s.svc.ProviderTokenGuide(t, config.DefaultBaseURLForType(t)); err == nil {
			guides[string(t)] = g
		}
	}
	sshKeys, agentAvail := s.svc.ListSSHKeys()
	writeJSON(w, http.StatusOK, map[string]any{
		"vault":               s.svc.GetVaultStatus(),
		"providers":           s.svc.ListProviders(),
		"guides":              guides,
		"ssh_keys":            sshKeys,
		"ssh_agent_available": agentAvail,
	})
}

func (s *Server) handleSSHKeysList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	keys, agentAvail := s.svc.ListSSHKeys()
	writeJSON(w, http.StatusOK, map[string]any{
		"keys":            keys,
		"agent_available": agentAvail,
	})
}

func (s *Server) handleSSHKeySave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		KeyID      string `json:"key_id"`
		Host       string `json:"host"`
		Passphrase string `json:"passphrase"`
		Persist    string `json:"persist"` // "session" | "vault"
		AddToAgent bool   `json:"add_to_agent"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	added, agentErr, err := s.svc.SaveSSHPassphrase(body.KeyID, body.Host, body.Passphrase, body.Persist, body.AddToAgent)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	keys, agentAvail := s.svc.ListSSHKeys()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"agent_added":     added,
		"agent_error":     agentErr,
		"keys":            keys,
		"agent_available": agentAvail,
	})
}

func (s *Server) handleSSHKeyDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		KeyID string `json:"key_id"`
		Scope string `json:"scope"` // "session" | "vault" | "all"
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := s.svc.DeleteSSHPassphrase(body.KeyID, body.Scope); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	keys, agentAvail := s.svc.ListSSHKeys()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"keys":            keys,
		"agent_available": agentAvail,
	})
}

func (s *Server) handleSSHKeysClearSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.svc.ClearAllSSHSessionCache()
	keys, agentAvail := s.svc.ListSSHKeys()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"keys":            keys,
		"agent_available": agentAvail,
	})
}

func (s *Server) handleProviderSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var in service.SaveProviderInput
	if err := decodeJSONBody(r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	sum, vr, err := s.svc.SaveProvider(r.Context(), in)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": sum,
		"verify":   vr,
	})
}

func (s *Server) handleProviderDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	removed, err := s.svc.DeleteProvider(body.ID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (s *Server) handleProviderTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Draft bool `json:"draft"`
		service.SaveProviderInput
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	var (
		vr  *provider.VerifyResult
		err error
	)
	if body.Draft {
		vr, err = s.svc.TestProviderDraft(r.Context(), body.SaveProviderInput)
	} else {
		vr, err = s.svc.TestProvider(r.Context(), body.ID)
	}
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, vr)
}

func (s *Server) handleAndroidEndpoint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		ID          string `json:"id"`
		BaseURL     string `json:"base_url"`
		SyncRemotes bool   `json:"sync_remotes"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	n, sum, err := s.svc.UpdateAndroidEndpoint(body.ID, body.BaseURL, body.SyncRemotes)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated_repos": n,
		"provider":      sum,
	})
}

func (s *Server) handleGiteaMintToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var in service.MintGiteaTokenInput
	if err := decodeJSONBody(r, &in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	sum, minted, err := s.svc.MintAndSaveGiteaToken(r.Context(), in)
	if err != nil {
		var otpErr *provider.GiteaOTPRequiredError
		if errors.As(err, &otpErr) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error": otpErr.Message,
				"code":  "gitea_otp_required",
			})
			return
		}
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": sum,
		"minted":   minted,
	})
}

func (s *Server) handleSharePrepare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		RepoID    string `json:"repo_id"`
		ProfileID string `json:"profile_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	plan, err := s.svc.PrepareShare(r.Context(), body.RepoID, body.ProfileID)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (s *Server) handleShareExecute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req service.ShareExecuteRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体无效")
		return
	}
	res, err := s.svc.ExecuteShare(r.Context(), req)
	if err != nil {
		writeGitOpsError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
