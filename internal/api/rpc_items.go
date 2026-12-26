package api

import (
	"context"

	"connectrpc.com/connect/v2"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
	"github.com/taiidani/groceries/internal/service"
)

// itemRPC implements groceriesv1connect.ItemServiceHandler.
type itemRPC struct{ s *Server }

func (r *itemRPC) ListItems(ctx context.Context, req *groceriesv1.ListItemsRequest) (*groceriesv1.ListItemsResponse, error) {
	var filters service.ItemFilters

	if req.CategoryId != nil {
		id, err := rpcID("category_id", req.GetCategoryId())
		if err != nil {
			return nil, err
		}
		filters.CategoryID = &id
	}
	filters.InList = req.InList

	items, err := r.s.svc.ListItems(ctx, filters)
	if err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	ret := make([]*groceriesv1.Item, 0, len(items))
	for _, item := range items {
		ret = append(ret, itemToProto(item))
	}

	return &groceriesv1.ListItemsResponse{Items: ret}, nil
}

func (r *itemRPC) CreateItem(ctx context.Context, req *groceriesv1.CreateItemRequest) (*groceriesv1.CreateItemResponse, error) {
	categoryID, err := rpcID("category_id", req.GetCategoryId())
	if err != nil {
		return nil, err
	}

	item, err := r.s.svc.CreateItem(ctx, categoryID, req.GetName())
	if err != nil {
		return nil, rpcError(ctx, err, "item", connect.CodeAlreadyExists)
	}

	return &groceriesv1.CreateItemResponse{Item: itemToProto(item)}, nil
}

func (r *itemRPC) GetItem(ctx context.Context, req *groceriesv1.GetItemRequest) (*groceriesv1.GetItemResponse, error) {
	id, err := rpcID("id", req.GetId())
	if err != nil {
		return nil, err
	}

	item, err := r.s.svc.GetItem(ctx, id)
	if err != nil {
		return nil, rpcError(ctx, err, "item", connect.CodeFailedPrecondition)
	}

	return &groceriesv1.GetItemResponse{Item: itemToProto(item)}, nil
}

func (r *itemRPC) UpdateItem(ctx context.Context, req *groceriesv1.UpdateItemRequest) (*groceriesv1.UpdateItemResponse, error) {
	id, err := rpcID("id", req.GetId())
	if err != nil {
		return nil, err
	}
	categoryID, err := rpcID("category_id", req.GetCategoryId())
	if err != nil {
		return nil, err
	}

	// The update does not carry list quantity; pass nil to leave it alone.
	item, err := r.s.svc.UpdateCatalogItem(ctx, id, req.GetName(), categoryID, nil)
	if err != nil {
		return nil, rpcError(ctx, err, "item", connect.CodeAlreadyExists)
	}

	return &groceriesv1.UpdateItemResponse{Item: itemToProto(item)}, nil
}

func (r *itemRPC) DeleteItem(ctx context.Context, req *groceriesv1.DeleteItemRequest) (*groceriesv1.DeleteItemResponse, error) {
	id, err := rpcID("id", req.GetId())
	if err != nil {
		return nil, err
	}

	if err := r.s.svc.DeleteItem(ctx, id); err != nil {
		return nil, rpcError(ctx, err, "item", connect.CodeFailedPrecondition)
	}

	return &groceriesv1.DeleteItemResponse{}, nil
}
