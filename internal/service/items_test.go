package service

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	summarizeItemsQuery = "SELECT item.id, item.name, item.category_id, item.is_staple, category.name AS category_name"
	summarizeItemQuery  = "SELECT item.id, item.category_id, item.name, item.is_staple, category.name AS category_name, item_list.id AS list_id FROM item"
	getListItemQuery    = "SELECT item_list.id, item_list.item_id, item.name, item.category_id, item_list.quantity, item_list.done FROM item_list"
)

func summarizeItemsColumns() []string {
	return []string{"id", "name", "category_id", "is_staple", "category_name", "list_id", "list_quantity", "list_done"}
}

func summarizeItemColumns() []string {
	return []string{"id", "category_id", "name", "is_staple", "category_name", "list_id"}
}

// itemColumns are the columns returned by queries that RETURN the item table
// row itself (CreateItem, UpdateItem).
func itemColumns() []string {
	return []string{"id", "category_id", "name", "is_staple"}
}

func listItemColumns() []string {
	return []string{"id", "item_id", "name", "category_id", "quantity", "done"}
}

// newMockService returns a Service backed by sqlmock along with a publisher
// that records emitted events. All registered expectations must be met by the
// time the test completes.
func newMockService(t *testing.T) (*Service, sqlmock.Sqlmock, *recordingPublisher) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	// Cleanups run last-in-first-out, so expectations are checked before the
	// connection is closed.
	t.Cleanup(func() { _ = db.Close() })
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("unmet expectations: %v", err)
		}
	})

	pub := &recordingPublisher{}
	return New(db, pub), mock, pub
}

// expectSummarizeItem expects a SummarizeItem query for id. A nil row means
// the item does not exist.
func expectSummarizeItem(mock sqlmock.Sqlmock, id int32, row []driver.Value) {
	rows := sqlmock.NewRows(summarizeItemColumns())
	if row != nil {
		rows.AddRow(row...)
	}
	mock.ExpectQuery(summarizeItemQuery).WithArgs(id).WillReturnRows(rows)
}

func expectGetListItem(mock sqlmock.Sqlmock, id int32, row []driver.Value) {
	mock.ExpectQuery(getListItemQuery).
		WithArgs(id).
		WillReturnRows(sqlmock.NewRows(listItemColumns()).AddRow(row...))
}

// assertErr checks that err matches want (or is nil when want is nil), and
// that it is not mis-classified as one of the other service sentinels.
func assertErr(t *testing.T, err, want error) {
	t.Helper()

	if want == nil {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
	for _, sentinel := range []error{ErrNotFound, ErrConflict, ErrValidation} {
		if sentinel != want && errors.Is(err, sentinel) {
			t.Fatalf("error %v is unexpectedly classified as %v", err, sentinel)
		}
	}
}

func assertEvents(t *testing.T, pub *recordingPublisher, want ...string) {
	t.Helper()

	if !slices.Equal(pub.events, want) {
		t.Fatalf("expected events %v, got %v", want, pub.events)
	}
}

func TestListItemsFilters(t *testing.T) {
	t.Parallel()

	apples := Item{ID: 1, CategoryID: 2, CategoryName: "Produce", Name: "Apples", OnList: true, ListID: 10, ListQuantity: "3"}
	milk := Item{ID: 2, CategoryID: 3, CategoryName: "Dairy", Name: "Milk", IsStaple: true}
	bread := Item{ID: 3, CategoryID: 3, CategoryName: "Bakery", Name: "Bread", OnList: true, ListID: 11, ListQuantity: "1", ListDone: true}

	categoryThree := int32(3)

	tests := []struct {
		name    string
		filters ItemFilters
		want    []Item
	}{
		{"no filters", ItemFilters{}, []Item{apples, milk, bread}},
		{"category", ItemFilters{CategoryID: &categoryThree}, []Item{milk, bread}},
		{"on list", ItemFilters{InList: ptr(true)}, []Item{apples, bread}},
		{"off list", ItemFilters{InList: ptr(false)}, []Item{milk}},
		{"category and on list", ItemFilters{CategoryID: &categoryThree, InList: ptr(true)}, []Item{bread}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, mock, _ := newMockService(t)
			mock.ExpectQuery(summarizeItemsQuery).
				WillReturnRows(sqlmock.NewRows(summarizeItemsColumns()).
					AddRow(1, "Apples", 2, false, "Produce", 10, "3", false).
					AddRow(2, "Milk", 3, true, "Dairy", nil, nil, nil).
					AddRow(3, "Bread", 3, false, "Bakery", 11, "1", true))

			got, err := svc.ListItems(context.Background(), tc.filters)
			if err != nil {
				t.Fatalf("ListItems: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("unexpected items:\n got: %#v\nwant: %#v", got, tc.want)
			}
		})
	}
}

func TestGetItem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		summary   []driver.Value // nil: no matching row
		listEntry []driver.Value // nil: no list lookup expected
		want      Item
		wantErr   error
	}{
		{
			name:    "not found",
			wantErr: ErrNotFound,
		},
		{
			name:    "not on list",
			summary: []driver.Value{5, 2, "Milk", false, "Dairy", nil},
			want:    Item{ID: 5, CategoryID: 2, CategoryName: "Dairy", Name: "Milk"},
		},
		{
			name:    "staple",
			summary: []driver.Value{5, 2, "Milk", true, "Dairy", nil},
			want:    Item{ID: 5, CategoryID: 2, CategoryName: "Dairy", Name: "Milk", IsStaple: true},
		},
		{
			name:      "on list",
			summary:   []driver.Value{5, 2, "Milk", false, "Dairy", 11},
			listEntry: []driver.Value{11, 5, "Milk", 2, "2", false},
			want:      Item{ID: 5, CategoryID: 2, CategoryName: "Dairy", Name: "Milk", OnList: true, ListID: 11, ListQuantity: "2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, mock, _ := newMockService(t)
			expectSummarizeItem(mock, 5, tc.summary)
			if tc.listEntry != nil {
				expectGetListItem(mock, 11, tc.listEntry)
			}

			got, err := svc.GetItem(context.Background(), 5)
			assertErr(t, err, tc.wantErr)
			if got != tc.want {
				t.Fatalf("unexpected item:\n got: %#v\nwant: %#v", got, tc.want)
			}
		})
	}
}

func TestCreateItem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		categoryID int32
		itemName   string
		isStaple   bool
		wantErr    error
	}{
		{name: "missing category", categoryID: 0, itemName: "Apples", wantErr: ErrValidation},
		{name: "missing name", categoryID: 2, itemName: "", wantErr: ErrValidation},
		{name: "regular item", categoryID: 2, itemName: "Apples"},
		{name: "staple item", categoryID: 2, itemName: "Apples", isStaple: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, mock, pub := newMockService(t)

			// Validation failures must not reach the database, so no
			// expectations are registered for them.
			if tc.wantErr == nil {
				mock.ExpectBegin()
				mock.ExpectQuery("INSERT INTO item").
					WithArgs(tc.categoryID, tc.itemName, tc.isStaple).
					WillReturnRows(sqlmock.NewRows(itemColumns()).
						AddRow(7, tc.categoryID, tc.itemName, tc.isStaple))
				expectSummarizeItem(mock, 7, []driver.Value{7, tc.categoryID, tc.itemName, tc.isStaple, "Produce", nil})
				mock.ExpectCommit()
			}

			got, err := svc.CreateItem(context.Background(), tc.categoryID, tc.itemName, tc.isStaple)
			assertErr(t, err, tc.wantErr)
			if tc.wantErr != nil {
				assertEvents(t, pub)
				return
			}

			want := Item{ID: 7, CategoryID: tc.categoryID, CategoryName: "Produce", Name: tc.itemName, IsStaple: tc.isStaple}
			if got != want {
				t.Fatalf("unexpected item:\n got: %#v\nwant: %#v", got, want)
			}
			assertEvents(t, pub, EventList)
		})
	}
}

func TestUpdateCatalogItemValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		itemName   string
		categoryID int32
	}{
		{"missing name", "", 2},
		{"missing category", "Milk", 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, _, pub := newMockService(t)

			_, err := svc.UpdateCatalogItem(context.Background(), 5, tc.itemName, tc.categoryID, nil, nil)
			assertErr(t, err, ErrValidation)
			assertEvents(t, pub)
		})
	}
}

func TestUpdateCatalogItemNotFound(t *testing.T) {
	t.Parallel()

	svc, mock, pub := newMockService(t)

	mock.ExpectBegin()
	expectSummarizeItem(mock, 99, nil)
	mock.ExpectRollback()

	_, err := svc.UpdateCatalogItem(context.Background(), 99, "Milk", 2, nil, nil)
	assertErr(t, err, ErrNotFound)
	assertEvents(t, pub)
}

func TestUpdateCatalogItemIsStaple(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing bool
		isStaple *bool
		want     bool
	}{
		{"nil leaves unset flag alone", false, nil, false},
		{"nil leaves set flag alone", true, nil, true},
		{"marks as staple", false, ptr(true), true},
		{"clears staple", true, ptr(false), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, mock, pub := newMockService(t)

			mock.ExpectBegin()
			expectSummarizeItem(mock, 5, []driver.Value{5, 2, "Milk", tc.existing, "Dairy", nil})
			mock.ExpectQuery("UPDATE item SET").
				WithArgs(int32(5), int32(2), "Whole Milk", tc.want).
				WillReturnRows(sqlmock.NewRows(itemColumns()).
					AddRow(5, 2, "Whole Milk", tc.want))
			mock.ExpectCommit()
			// Post-commit category name resolution
			expectSummarizeItem(mock, 5, []driver.Value{5, 2, "Whole Milk", tc.want, "Dairy", nil})

			got, err := svc.UpdateCatalogItem(context.Background(), 5, "Whole Milk", 2, tc.isStaple, nil)
			if err != nil {
				t.Fatalf("UpdateCatalogItem: %v", err)
			}

			want := Item{ID: 5, CategoryID: 2, CategoryName: "Dairy", Name: "Whole Milk", IsStaple: tc.want}
			if got != want {
				t.Fatalf("unexpected item:\n got: %#v\nwant: %#v", got, want)
			}
			assertEvents(t, pub, EventList)
		})
	}
}

func TestUpdateCatalogItemWithQuantityInSingleTransaction(t *testing.T) {
	t.Parallel()

	svc, mock, pub := newMockService(t)

	mock.ExpectBegin()
	expectSummarizeItem(mock, 5, []driver.Value{5, 2, "Milk", true, "Dairy", 11})
	mock.ExpectQuery("UPDATE item SET").
		WithArgs(int32(5), int32(2), "Whole Milk", true).
		WillReturnRows(sqlmock.NewRows(itemColumns()).
			AddRow(5, 2, "Whole Milk", true))
	expectGetListItem(mock, 11, []driver.Value{11, 5, "Milk", 2, "1", false})
	mock.ExpectQuery("UPDATE item_list SET").
		WithArgs(int32(5), "3", false).
		WillReturnRows(sqlmock.NewRows([]string{"id", "item_id", "quantity", "done"}).
			AddRow(11, 5, "3", false))
	mock.ExpectCommit()
	// Post-commit category name resolution
	expectSummarizeItem(mock, 5, []driver.Value{5, 2, "Whole Milk", true, "Dairy", 11})

	got, err := svc.UpdateCatalogItem(context.Background(), 5, "Whole Milk", 2, nil, ptr("3"))
	if err != nil {
		t.Fatalf("UpdateCatalogItem: %v", err)
	}

	want := Item{
		ID: 5, CategoryID: 2, CategoryName: "Dairy", Name: "Whole Milk", IsStaple: true,
		OnList: true, ListID: 11, ListQuantity: "3",
	}
	if got != want {
		t.Fatalf("unexpected item:\n got: %#v\nwant: %#v", got, want)
	}
	assertEvents(t, pub, EventList)
}

func TestDeleteItem(t *testing.T) {
	t.Parallel()

	existing := []driver.Value{5, 2, "Milk", false, "Dairy", nil}

	tests := []struct {
		name       string
		summary    []driver.Value // nil: no matching row
		deleteErr  error
		wantErr    error
		wantEvents []string
	}{
		{
			name:    "not found",
			wantErr: ErrNotFound,
		},
		{
			name:      "foreign key violation is a conflict",
			summary:   existing,
			deleteErr: &pgconn.PgError{Code: pgForeignKeyViolation},
			wantErr:   ErrConflict,
		},
		{
			name:      "other errors are unclassified",
			summary:   existing,
			deleteErr: sql.ErrConnDone,
			wantErr:   sql.ErrConnDone,
		},
		{
			name:       "success publishes list event",
			summary:    existing,
			wantEvents: []string{EventList},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc, mock, pub := newMockService(t)

			expectSummarizeItem(mock, 5, tc.summary)
			if tc.summary != nil {
				exec := mock.ExpectExec("DELETE FROM item WHERE id =").WithArgs(int32(5))
				if tc.deleteErr != nil {
					exec.WillReturnError(tc.deleteErr)
				} else {
					exec.WillReturnResult(sqlmock.NewResult(0, 1))
				}
			}

			err := svc.DeleteItem(context.Background(), 5)
			assertErr(t, err, tc.wantErr)
			assertEvents(t, pub, tc.wantEvents...)
		})
	}
}
