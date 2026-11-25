package api

import (
	"context"

	"connectrpc.com/connect"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
)

// storeRPC implements groceriesv1connect.StoreServiceHandler.
type storeRPC struct{ s *Server }

func (r *storeRPC) ListStores(ctx context.Context, _ *connect.Request[groceriesv1.ListStoresRequest]) (*connect.Response[groceriesv1.ListStoresResponse], error) {
	stores, err := r.s.svc.ListStores(ctx)
	if err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	ret := make([]*groceriesv1.Store, 0, len(stores))
	for _, store := range stores {
		ret = append(ret, storeToProto(store))
	}

	return connect.NewResponse(&groceriesv1.ListStoresResponse{Stores: ret}), nil
}

func (r *storeRPC) GetStore(ctx context.Context, req *connect.Request[groceriesv1.GetStoreRequest]) (*connect.Response[groceriesv1.GetStoreResponse], error) {
	id, err := rpcID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}

	detail, err := r.s.svc.GetStore(ctx, id)
	if err != nil {
		return nil, rpcError(ctx, err, "store", connect.CodeFailedPrecondition)
	}

	categories := make([]*groceriesv1.Category, 0, len(detail.Categories))
	for _, category := range detail.Categories {
		categories = append(categories, categoryToProto(category))
	}

	return connect.NewResponse(&groceriesv1.GetStoreResponse{
		Store:      storeToProto(detail.Store),
		Categories: categories,
	}), nil
}

// categoryRPC implements groceriesv1connect.CategoryServiceHandler.
type categoryRPC struct{ s *Server }

func (r *categoryRPC) ListCategories(ctx context.Context, _ *connect.Request[groceriesv1.ListCategoriesRequest]) (*connect.Response[groceriesv1.ListCategoriesResponse], error) {
	categories, err := r.s.svc.ListCategoriesWithItemCount(ctx)
	if err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	ret := make([]*groceriesv1.Category, 0, len(categories))
	for _, category := range categories {
		ret = append(ret, &groceriesv1.Category{
			Id:          int64(category.ID),
			StoreId:     int64(category.StoreID),
			Name:        category.Name,
			Description: category.Description,
			ItemCount:   category.ItemCount,
		})
	}

	return connect.NewResponse(&groceriesv1.ListCategoriesResponse{Categories: ret}), nil
}

func (r *categoryRPC) GetCategory(ctx context.Context, req *connect.Request[groceriesv1.GetCategoryRequest]) (*connect.Response[groceriesv1.GetCategoryResponse], error) {
	id, err := rpcID("id", req.Msg.GetId())
	if err != nil {
		return nil, err
	}

	detail, err := r.s.svc.GetCategory(ctx, id)
	if err != nil {
		return nil, rpcError(ctx, err, "category", connect.CodeFailedPrecondition)
	}

	items := make([]*groceriesv1.Item, 0, len(detail.Items))
	for _, item := range detail.Items {
		items = append(items, &groceriesv1.Item{
			Id:         int64(item.ID),
			CategoryId: int64(item.CategoryID),
			Name:       item.Name,
		})
	}

	return connect.NewResponse(&groceriesv1.GetCategoryResponse{
		Category: categoryToProto(detail.Category),
		Items:    items,
	}), nil
}
