package api

import (
	"context"

	"connectrpc.com/connect/v2"
	groceriesv1 "github.com/taiidani/groceries/gen/go/groceries/v1"
)

// listRPC implements groceriesv1connect.ListServiceHandler.
type listRPC struct{ s *Server }

func (r *listRPC) GetList(ctx context.Context, _ *groceriesv1.GetListRequest) (*groceriesv1.GetListResponse, error) {
	summary, err := r.s.svc.GetList(ctx)
	if err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	items := make([]*groceriesv1.ListItem, 0, len(summary.Items))
	for _, entry := range summary.Items {
		items = append(items, listEntryToProto(entry))
	}

	return &groceriesv1.GetListResponse{
		List: &groceriesv1.ShoppingList{
			Items:     items,
			Total:     int64(summary.Total),
			TotalDone: int64(summary.TotalDone),
		},
	}, nil
}

func (r *listRPC) AddToList(ctx context.Context, req *groceriesv1.AddToListRequest) (*groceriesv1.AddToListResponse, error) {
	var (
		itemID *int32
		name   string
	)
	switch item := req.GetItem().(type) {
	case *groceriesv1.AddToListRequest_ItemId:
		id, err := rpcID("item_id", item.ItemId)
		if err != nil {
			return nil, err
		}
		itemID = &id
	case *groceriesv1.AddToListRequest_Name:
		name = item.Name
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errMissingItem.Error()).WithCause(errMissingItem)
	}

	entry, err := r.s.svc.AddItem(ctx, itemID, name, req.GetQuantity())
	if err != nil {
		return nil, rpcError(ctx, err, "item", connect.CodeAlreadyExists)
	}

	return &groceriesv1.AddToListResponse{Item: listEntryToProto(entry)}, nil
}

func (r *listRPC) UpdateListItem(ctx context.Context, req *groceriesv1.UpdateListItemRequest) (*groceriesv1.UpdateListItemResponse, error) {
	id, err := rpcID("item_id", req.GetItemId())
	if err != nil {
		return nil, err
	}

	entry, err := r.s.svc.UpdateItem(ctx, id, req.Quantity, req.Done)
	if err != nil {
		return nil, rpcError(ctx, err, "list item", connect.CodeFailedPrecondition)
	}

	return &groceriesv1.UpdateListItemResponse{Item: listEntryToProto(entry)}, nil
}

func (r *listRPC) RemoveFromList(ctx context.Context, req *groceriesv1.RemoveFromListRequest) (*groceriesv1.RemoveFromListResponse, error) {
	id, err := rpcID("item_id", req.GetItemId())
	if err != nil {
		return nil, err
	}

	if err := r.s.svc.RemoveItem(ctx, id); err != nil {
		return nil, rpcError(ctx, err, "list item", connect.CodeFailedPrecondition)
	}

	return &groceriesv1.RemoveFromListResponse{}, nil
}

func (r *listRPC) FinishShopping(ctx context.Context, _ *groceriesv1.FinishShoppingRequest) (*groceriesv1.FinishShoppingResponse, error) {
	if err := r.s.svc.Finish(ctx); err != nil {
		return nil, rpcInternalError(ctx, err)
	}

	return &groceriesv1.FinishShoppingResponse{}, nil
}
