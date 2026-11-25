package api

import (
	"context"
	"net/http"

	"github.com/taiidani/groceries/internal/db/models"
)

type contextKey string

var (
	tokenKey contextKey = "api_token"
	userKey  contextKey = "api_user"
)

// authMiddleware validates a Bearer token from the Authorization header,
// looks up the associated user, and places both into the request context.
// Requests without a valid token receive a 401 response.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenData, user, authErr := s.authenticate(r.Context(), r.Header.Get("Authorization"))
		if authErr != nil {
			status := http.StatusUnauthorized
			if authErr.internal {
				status = http.StatusInternalServerError
			}
			errorJSON(w, status, authErr.msg)
			return
		}

		next.ServeHTTP(w, r.WithContext(withAuth(r.Context(), tokenData, user)))
	})
}

// userFromContext retrieves the authenticated user from the request context.
// Returns nil if no user is present (should not happen after authMiddleware).
func userFromContext(ctx context.Context) *models.User {
	user, _ := ctx.Value(userKey).(*models.User)
	return user
}
