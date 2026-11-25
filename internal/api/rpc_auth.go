package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"connectrpc.com/connect"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
	"github.com/taiidani/groceries/internal/authz"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// authRPC implements groceriesv1connect.AuthServiceHandler.
type authRPC struct{ s *Server }

func (a *authRPC) Login(ctx context.Context, req *connect.Request[groceriesv1.LoginRequest]) (*connect.Response[groceriesv1.LoginResponse], error) {
	accessToken := strings.TrimSpace(req.Msg.GetAccessToken())
	if accessToken == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("access_token is required"))
	}

	token, expiresAt, err := a.s.exchangeAccessToken(ctx, accessToken)
	if err != nil {
		var credErr *credentialError
		if errors.As(err, &credErr) {
			return nil, connect.NewError(connect.CodeUnauthenticated, credErr)
		}
		return nil, rpcInternalError(ctx, err)
	}

	return connect.NewResponse(&groceriesv1.LoginResponse{
		Token:     token,
		ExpiresAt: timestamppb.New(expiresAt),
	}), nil
}

func (a *authRPC) Logout(ctx context.Context, req *connect.Request[groceriesv1.LogoutRequest]) (*connect.Response[groceriesv1.LogoutResponse], error) {
	_, token, _ := strings.Cut(req.Header().Get("Authorization"), " ")

	if err := authz.RevokeAPIToken(ctx, token, a.s.cache); err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	return connect.NewResponse(&groceriesv1.LogoutResponse{}), nil
}

func (a *authRPC) Me(ctx context.Context, _ *connect.Request[groceriesv1.MeRequest]) (*connect.Response[groceriesv1.MeResponse], error) {
	user := userFromContext(ctx)
	if user == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}

	// Re-fetch to ensure freshness
	fresh, err := a.s.db.GetUser(ctx, user.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("user no longer exists"))
		}
		return nil, rpcInternalError(ctx, err)
	}

	return connect.NewResponse(&groceriesv1.MeResponse{
		User: &groceriesv1.User{
			Id:    int64(fresh.ID),
			Name:  fresh.Name,
			Admin: fresh.Admin,
		},
	}), nil
}
