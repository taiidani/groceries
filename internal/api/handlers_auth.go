package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/taiidani/groceries/internal/authz"
)

// authLoginHandler exchanges an Authelia OIDC access token for this API's own
// long-lived Bearer token. See Server.exchangeAccessToken.
func (s *Server) authLoginHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		badRequest(w, "invalid JSON body")
		return
	}

	req.AccessToken = strings.TrimSpace(req.AccessToken)
	if req.AccessToken == "" {
		badRequest(w, "access_token is required")
		return
	}

	token, expiresAt, err := s.exchangeAccessToken(r.Context(), req.AccessToken)
	if err != nil {
		var credErr *credentialError
		if errors.As(err, &credErr) {
			errorJSON(w, http.StatusUnauthorized, credErr.msg)
			return
		}
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": expiresAt,
	})
}

func (s *Server) authLogoutHandler(w http.ResponseWriter, r *http.Request) {
	authHeader := r.Header.Get("Authorization")
	_, token, _ := strings.Cut(authHeader, " ")

	if err := authz.RevokeAPIToken(r.Context(), token, s.cache); err != nil {
		internalError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authMeHandler(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r.Context())
	if user == nil {
		errorJSON(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	// Re-fetch to ensure freshness
	fresh, err := s.db.GetUser(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			errorJSON(w, http.StatusUnauthorized, "user no longer exists")
			return
		}
		internalError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, fresh)
}
