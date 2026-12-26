package api

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
	"github.com/taiidani/groceries/gen/go/groceries/v1/groceriesv1connect"
	"github.com/taiidani/groceries/internal/db/models"
	"github.com/taiidani/groceries/internal/service"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var errMissingItem = errors.New("one of item_id or name is required")

// otelServeMux adapts *http.ServeMux to connecthttp.ServeMux, wrapping each
// mounted Connect handler with OpenTelemetry HTTP instrumentation.
type otelServeMux struct{ mux *http.ServeMux }

func (m otelServeMux) Handle(pattern string, handler http.Handler) {
	m.mux.Handle(pattern, otelhttp.NewHandler(handler, pattern))
}

// addRPCRoutes registers the Connect services. Each service is mounted under
// its own /groceries.v1.<Service>/ prefix, so these routes never overlap with
// the REST routes under /api/v1/.
func (s *Server) addRPCRoutes(mux *http.ServeMux) {
	rpcServer := connect.NewServer(s.rpcAuthInterceptor())

	groceriesv1connect.RegisterAuthServiceHandler(rpcServer, &authRPC{s})
	groceriesv1connect.RegisterStoreServiceHandler(rpcServer, &storeRPC{s})
	groceriesv1connect.RegisterCategoryServiceHandler(rpcServer, &categoryRPC{s})
	groceriesv1connect.RegisterItemServiceHandler(rpcServer, &itemRPC{s})
	groceriesv1connect.RegisterListServiceHandler(rpcServer, &listRPC{s})

	connecthttp.Mount(otelServeMux{mux}, rpcServer)
}

// rpcAuthInterceptor authenticates every RPC call with the Bearer token in
// the Authorization header, except for procedures that must be reachable
// without credentials.
func (s *Server) rpcAuthInterceptor() connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if spec.Procedure == groceriesv1connect.AuthServiceLoginProcedure {
				return next(ctx, spec, stream)
			}

			var authHeader string
			if info, ok := connect.CallInfoForServerContext(ctx); ok {
				authHeader = info.RequestHeader().Get("Authorization")
			}

			tokenData, user, authErr := s.authenticate(ctx, authHeader)
			if authErr != nil {
				code := connect.CodeUnauthenticated
				if authErr.internal {
					code = connect.CodeInternal
				}
				return connect.NewError(code, authErr.Error()).WithCause(authErr)
			}

			return next(withAuth(ctx, tokenData, user), spec, stream)
		}
	}
}

// rpcError maps a service-layer error onto a Connect error. resource names
// the entity for NOT_FOUND messages. conflict is the code used for
// service.ErrConflict, since its meaning differs per call: deleting a row
// that is still referenced is FAILED_PRECONDITION, while creating a duplicate
// is ALREADY_EXISTS.
func rpcError(ctx context.Context, err error, resource string, conflict connect.Code) error {
	switch {
	case errors.Is(err, service.ErrValidation):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, service.ErrNotFound):
		return connect.Errorf(connect.CodeNotFound, "%s not found", resource)
	case errors.Is(err, service.ErrConflict):
		return connect.NewError(conflict, err.Error()).WithCause(err)
	default:
		return rpcInternalError(ctx, err)
	}
}

// rpcInternalError logs err and returns a generic INTERNAL error. The raw
// error is intentionally not forwarded to the client.
func rpcInternalError(ctx context.Context, err error) error {
	slog.ErrorContext(ctx, "internal RPC error", "error", err)
	return connect.NewError(connect.CodeInternal, "an unexpected error occurred")
}

// rpcID narrows a wire ID to the int32 used by the database, rejecting values
// that cannot refer to any row instead of silently wrapping.
func rpcID(name string, id int64) (int32, error) {
	if id < math.MinInt32 || id > math.MaxInt32 {
		return 0, connect.Errorf(connect.CodeInvalidArgument, "%s is out of range", name)
	}
	return int32(id), nil
}

func storeToProto(s models.Store) *groceriesv1.Store {
	return &groceriesv1.Store{Id: int64(s.ID), Name: s.Name}
}

func categoryToProto(c models.Category) *groceriesv1.Category {
	return &groceriesv1.Category{
		Id:          int64(c.ID),
		StoreId:     int64(c.StoreID),
		Name:        c.Name,
		Description: c.Description,
	}
}

func itemToProto(item service.Item) *groceriesv1.Item {
	ret := &groceriesv1.Item{
		Id:           int64(item.ID),
		CategoryId:   int64(item.CategoryID),
		CategoryName: item.CategoryName,
		Name:         item.Name,
	}
	if item.OnList {
		ret.List = &groceriesv1.ListItemSummary{
			Id:       int64(item.ListID),
			Quantity: item.ListQuantity,
			Done:     item.ListDone,
		}
	}
	return ret
}

func listEntryToProto(entry service.ListEntry) *groceriesv1.ListItem {
	return &groceriesv1.ListItem{
		Id:         int64(entry.ID),
		ItemId:     int64(entry.ItemID),
		ItemName:   entry.Name,
		CategoryId: int64(entry.CategoryID),
		Quantity:   entry.Quantity,
		Done:       entry.Done,
	}
}
