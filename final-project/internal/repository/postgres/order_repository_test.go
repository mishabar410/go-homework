package postgres_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/service"
	"example.com/order-service/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run tests against PostgreSQL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close()
	schema := pgx.Identifier{fmt.Sprintf("orders_test_%d", time.Now().UnixNano())}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE")
		if err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	}()

	testURL, err := url.Parse(dsn)
	require.NoError(t, err)
	params := testURL.Query()
	params.Set("search_path", schema)
	testURL.RawQuery = params.Encode()
	dsn = testURL.String()

	require.NoError(t, migrations.Run(dsn, "up"))
	require.NoError(t, migrations.Run(dsn, "up"))
	require.NoError(t, migrations.Run(dsn, "down"))

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	var exists bool
	require.NoError(t, pool.QueryRow(ctx, "SELECT to_regclass('orders') IS NOT NULL").Scan(&exists))
	require.False(t, exists)
	require.NoError(t, migrations.Run(dsn, "up"))

	repo := postgres.NewOrderRepository(pool)
	svc := service.NewOrderService(repo)
	items := []order.Item{{Name: "Keyboard", Quantity: 2, Price: 150}, {Name: "Mouse", Quantity: 1, Price: 40}}

	t.Run("rollback on create", func(t *testing.T) {
		valid := order.Order{
			Items:      items,
			TotalPrice: 340,
			Status:     order.StatusNew,
			CreatedAt:  time.Now().UTC(),
			History:    []order.StatusChange{{Status: order.StatusNew, ChangedAt: time.Now().UTC()}},
		}
		for _, stage := range []string{"item", "history"} {
			t.Run(stage, func(t *testing.T) {
				value := valid
				if stage == "item" {
					value.Items = append(append([]order.Item(nil), items...), order.Item{Name: "Bad", Quantity: 0, Price: 1})
				} else {
					value.History = []order.StatusChange{{Status: "invalid", ChangedAt: time.Now().UTC()}}
				}
				_, err := repo.Create(ctx, value)
				require.Error(t, err)
				var orders, items, history int
				err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM orders),
					(SELECT count(*) FROM order_items), (SELECT count(*) FROM order_status_history)`).Scan(&orders, &items, &history)
				require.NoError(t, err)
				require.Zero(t, orders)
				require.Zero(t, items)
				require.Zero(t, history)
			})
		}
	})

	value, err := svc.Create(ctx, order.CreateOrderInput{Items: items})
	require.NoError(t, err)
	got, err := repo.GetByID(ctx, value.ID)
	require.NoError(t, err)
	require.Equal(t, items, got.Items)
	require.EqualValues(t, 340, got.TotalPrice)
	require.Equal(t, order.StatusNew, got.Status)
	require.Equal(t, []order.StatusChange{{Status: order.StatusNew, ChangedAt: got.CreatedAt}}, got.History)
	list, err := repo.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []order.Order{got}, list)
	_, err = repo.GetByID(ctx, -1)
	require.ErrorIs(t, err, order.ErrOrderNotFound)

	t.Run("rollback on history insert", func(t *testing.T) {
		_, err := pool.Exec(ctx, "ALTER TABLE order_status_history ADD CONSTRAINT test_reject_processing CHECK (status <> 'processing')")
		require.NoError(t, err)
		defer func() {
			_, err := pool.Exec(ctx, "ALTER TABLE order_status_history DROP CONSTRAINT test_reject_processing")
			if err != nil {
				t.Errorf("drop temporary constraint: %v", err)
			}
		}()
		_, err = svc.UpdateStatus(ctx, value.ID, order.StatusProcessing)
		require.ErrorContains(t, err, "insert status history")
		saved, err := repo.GetByID(ctx, value.ID)
		require.NoError(t, err)
		require.Equal(t, got, saved)
	})

	t.Run("SQL respects context while waiting for a row lock", func(t *testing.T) {
		lock, err := pool.Begin(ctx)
		require.NoError(t, err)
		defer func() { _ = lock.Rollback(ctx) }()
		_, err = lock.Exec(ctx, "SELECT id FROM orders WHERE id = $1 FOR UPDATE", value.ID)
		require.NoError(t, err)

		request, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		_, err = svc.UpdateStatus(request, value.ID, order.StatusProcessing)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})

	t.Run("concurrent changes keep one history entry per transition", func(t *testing.T) {
		results := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := svc.UpdateStatus(ctx, value.ID, order.StatusProcessing)
				results <- err
			}()
		}
		errs := []error{<-results, <-results}
		require.Contains(t, errs, nil)
		require.Contains(t, errs, order.ErrInvalidStatusTransition)
		_, err := svc.UpdateStatus(ctx, value.ID, order.StatusCompleted)
		require.NoError(t, err)
		_, err = svc.UpdateStatus(ctx, value.ID, order.StatusCancelled)
		require.ErrorIs(t, err, order.ErrInvalidStatusTransition)

		secondPool, err := pgxpool.New(ctx, dsn)
		require.NoError(t, err)
		defer secondPool.Close()
		saved, err := postgres.NewOrderRepository(secondPool).GetByID(ctx, value.ID)
		require.NoError(t, err)
		require.Equal(t, order.StatusCompleted, saved.Status)
		require.Equal(t, items, saved.Items)
		require.Len(t, saved.History, 3)
		require.Equal(t, order.StatusNew, saved.History[0].Status)
		require.Equal(t, order.StatusProcessing, saved.History[1].Status)
		require.Equal(t, order.StatusCompleted, saved.History[2].Status)
		for i := 1; i < len(saved.History); i++ {
			require.False(t, saved.History[i].ChangedAt.Before(saved.History[i-1].ChangedAt))
		}
	})
}
