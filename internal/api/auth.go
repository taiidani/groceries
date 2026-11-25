package api

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/taiidani/groceries/internal/authz"
	"github.com/taiidani/groceries/internal/cache"
	"github.com/taiidani/groceries/internal/db/models"
	"golang.org/x/oauth2"
)

// authError describes why a request could not be authenticated. Both
// transports translate it into their own error representation.
type authError struct {
	msg string

	// internal marks server-side faults, as opposed to bad credentials.
	internal bool
}

func (e *authError) Error() string { return e.msg }

// authenticate validates a Bearer Authorization header value, returning the
// token data and the user it belongs to.
func (s *Server) authenticate(ctx context.Context, authHeader string) (*authz.APIToken, *models.User, *authError) {
	if authHeader == "" {
		return nil, nil, &authError{msg: "missing Authorization header"}
	}

	scheme, token, found := strings.Cut(authHeader, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return nil, nil, &authError{msg: "Authorization header must use the Bearer scheme"}
	}

	tokenData, err := authz.ResolveAPIToken(ctx, token, s.cache)
	if err != nil {
		if errors.Is(err, cache.ErrKeyNotFound) {
			return nil, nil, &authError{msg: "invalid or expired token"}
		}
		slog.ErrorContext(ctx, "failed to look up API token", "error", err)
		return nil, nil, &authError{msg: "could not validate token", internal: true}
	}

	user, err := s.db.GetUser(ctx, tokenData.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to load user for API token", "userID", tokenData.UserID, "error", err)
		return nil, nil, &authError{msg: "invalid or expired token"}
	}

	return tokenData, &user, nil
}

// withAuth stores the authenticated token and user in the context.
func withAuth(ctx context.Context, token *authz.APIToken, user *models.User) context.Context {
	ctx = context.WithValue(ctx, tokenKey, token)
	return context.WithValue(ctx, userKey, user)
}

// credentialError reports that the supplied credentials were rejected, as
// opposed to a server-side failure while checking them.
type credentialError struct{ msg string }

func (e *credentialError) Error() string { return e.msg }

// exchangeAccessToken exchanges an Authelia OIDC access token for this API's
// own Bearer token. The access token is validated by calling Authelia's
// UserInfo endpoint directly, which requires no client ID or secret on our
// side. Rejected credentials are reported as *credentialError.
func (s *Server) exchangeAccessToken(ctx context.Context, accessToken string) (string, time.Time, error) {
	tokenSource := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: accessToken})
	userInfo, err := s.oidcProvider.UserInfo(ctx, tokenSource)
	if err != nil {
		return "", time.Time{}, &credentialError{msg: "invalid or expired access token"}
	}

	var claims struct {
		PreferredUsername string   `json:"preferred_username"`
		Groups            []string `json:"groups"`
	}
	if err := userInfo.Claims(&claims); err != nil {
		return "", time.Time{}, err
	}
	if claims.PreferredUsername == "" {
		return "", time.Time{}, &credentialError{msg: "user info is missing the preferred_username claim"}
	}

	user, err := authz.SyncUserFromOIDC(ctx, s.db, claims.PreferredUsername, claims.Groups)
	if err != nil {
		return "", time.Time{}, err
	}

	return authz.NewAPIToken(ctx, user.ID, s.cache)
}
