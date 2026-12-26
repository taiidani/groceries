package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/DATA-DOG/go-sqlmock"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
	"github.com/taiidani/groceries/gen/go/groceries/v1/groceriesv1connect"
	"github.com/taiidani/groceries/internal/authz"
	"github.com/taiidani/groceries/internal/cache"
	"github.com/taiidani/groceries/internal/db/models"
	"github.com/taiidani/groceries/internal/service"
)

const userQuery = `SELECT id, name, admin FROM "user"`

// newRPCTestServer mounts the Connect services on a test HTTP server backed by
// an in-memory cache and a mocked database.
func newRPCTestServer(t *testing.T) (*httptest.Server, *Server, sqlmock.Sqlmock) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	srv := &Server{
		db:    models.New(db),
		cache: &cache.MemoryStore{Data: map[string][]byte{}},
		svc:   service.New(db, nil),
	}

	mux := http.NewServeMux()
	srv.addRPCRoutes(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	return ts, srv, mock
}

// issueToken creates a valid API token for user 1 in the server's cache.
func issueToken(t *testing.T, srv *Server) string {
	t.Helper()

	token, _, err := authz.NewAPIToken(context.Background(), 1, srv.cache)
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	return token
}

func expectUser(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(userQuery).
		WithArgs(int64(1)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "admin"}).AddRow(1, "ryan", true))
}

func withBearer(ctx context.Context, token string) context.Context {
	if token == "" {
		return ctx
	}
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Authorization", "Bearer "+token)
	return ctx
}

func wantCode(t *testing.T, err error, want connect.Code) {
	t.Helper()

	if err == nil {
		t.Fatalf("expected %v error, got nil", want)
	}
	if got := connect.CodeOf(err); got != want {
		t.Fatalf("expected code %v, got %v: %v", want, got, err)
	}
}

func TestRPCAuthInterceptor(t *testing.T) {
	t.Parallel()

	ts, srv, mock := newRPCTestServer(t)
	auth := groceriesv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
	ctx := context.Background()

	t.Run("missing token is unauthenticated", func(t *testing.T) {
		_, err := auth.Me(ctx, &groceriesv1.MeRequest{})
		wantCode(t, err, connect.CodeUnauthenticated)
	})

	t.Run("unknown token is unauthenticated", func(t *testing.T) {
		_, err := auth.Me(withBearer(ctx, "nope"), &groceriesv1.MeRequest{})
		wantCode(t, err, connect.CodeUnauthenticated)
	})

	t.Run("login is exempt from authentication", func(t *testing.T) {
		// Reaching the handler's own validation proves the interceptor let
		// the unauthenticated call through.
		_, err := auth.Login(ctx, &groceriesv1.LoginRequest{})
		wantCode(t, err, connect.CodeInvalidArgument)
	})

	t.Run("valid token resolves the user", func(t *testing.T) {
		token := issueToken(t, srv)
		expectUser(mock) // interceptor
		expectUser(mock) // Me re-fetch

		resp, err := auth.Me(withBearer(ctx, token), &groceriesv1.MeRequest{})
		if err != nil {
			t.Fatalf("me: %v", err)
		}
		if got := resp.GetUser(); got.GetId() != 1 || got.GetName() != "ryan" || !got.GetAdmin() {
			t.Fatalf("unexpected user: %v", got)
		}
	})

	t.Run("logout revokes the token", func(t *testing.T) {
		token := issueToken(t, srv)
		expectUser(mock) // interceptor on Logout

		if _, err := auth.Logout(withBearer(ctx, token), &groceriesv1.LogoutRequest{}); err != nil {
			t.Fatalf("logout: %v", err)
		}

		_, err := auth.Me(withBearer(ctx, token), &groceriesv1.MeRequest{})
		wantCode(t, err, connect.CodeUnauthenticated)
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRPCListServiceValidation(t *testing.T) {
	t.Parallel()

	ts, srv, mock := newRPCTestServer(t)
	list := groceriesv1connect.NewListServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
	token := issueToken(t, srv)
	ctx := context.Background()

	t.Run("AddToList requires an item", func(t *testing.T) {
		expectUser(mock)
		_, err := list.AddToList(withBearer(ctx, token), &groceriesv1.AddToListRequest{Quantity: "2"})
		wantCode(t, err, connect.CodeInvalidArgument)
	})

	t.Run("item_id out of range", func(t *testing.T) {
		expectUser(mock)
		_, err := list.RemoveFromList(withBearer(ctx, token), &groceriesv1.RemoveFromListRequest{ItemId: 1 << 40})
		wantCode(t, err, connect.CodeInvalidArgument)
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet expectations: %v", err)
	}
}

func TestRPCError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		conflict connect.Code
		want     connect.Code
	}{
		{"validation", fmt.Errorf("name is required: %w", service.ErrValidation), connect.CodeFailedPrecondition, connect.CodeInvalidArgument},
		{"not found", fmt.Errorf("item 1: %w", service.ErrNotFound), connect.CodeFailedPrecondition, connect.CodeNotFound},
		{"conflict in use", fmt.Errorf("in use: %w", service.ErrConflict), connect.CodeFailedPrecondition, connect.CodeFailedPrecondition},
		{"conflict duplicate", fmt.Errorf("already on list: %w", service.ErrConflict), connect.CodeAlreadyExists, connect.CodeAlreadyExists},
		{"unexpected", errors.New("boom"), connect.CodeFailedPrecondition, connect.CodeInternal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := rpcError(context.Background(), tt.err, "item", tt.conflict)
			if got := connect.CodeOf(err); got != tt.want {
				t.Fatalf("expected %v, got %v", tt.want, got)
			}
		})
	}

	t.Run("internal errors are not leaked", func(t *testing.T) {
		t.Parallel()

		err := rpcError(context.Background(), errors.New("password=hunter2"), "item", connect.CodeFailedPrecondition)
		var cerr *connect.Error
		if !errors.As(err, &cerr) || cerr.Message() != "an unexpected error occurred" {
			t.Fatalf("expected generic message, got %v", err)
		}
	})
}

func TestRPCID(t *testing.T) {
	t.Parallel()

	for _, id := range []int64{0, 1, 1<<31 - 1} {
		if got, err := rpcID("id", id); err != nil || int64(got) != id {
			t.Fatalf("rpcID(%d) = %d, %v", id, got, err)
		}
	}

	for _, id := range []int64{1 << 31, -1 << 32} {
		_, err := rpcID("id", id)
		wantCode(t, err, connect.CodeInvalidArgument)
	}
}

func TestItemToProtoList(t *testing.T) {
	t.Parallel()

	off := itemToProto(service.Item{ID: 1, CategoryID: 2, CategoryName: "Produce", Name: "Apples"})
	if off.GetList() != nil {
		t.Fatalf("expected no list summary for an item that is not on the list, got %v", off.GetList())
	}

	on := itemToProto(service.Item{
		ID: 1, Name: "Apples",
		OnList: true, ListID: 7, ListQuantity: "3", ListDone: true,
	})
	if l := on.GetList(); l.GetId() != 7 || l.GetQuantity() != "3" || !l.GetDone() {
		t.Fatalf("unexpected list summary: %v", l)
	}
}
