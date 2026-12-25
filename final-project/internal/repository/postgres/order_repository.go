package postgres

import (
	"context"
	"errors"
	"fmt"

	"example.com/order-service/internal/order"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type OrderRepository struct {
	pool *pgxpool.Pool
}

func NewOrderRepository(pool *pgxpool.Pool) *OrderRepository {
	return &OrderRepository{pool: pool}
}

func (r *OrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO orders (total_price, status, created_at)
			VALUES ($1, $2, $3) RETURNING id, created_at
		`, value.TotalPrice, value.Status, value.CreatedAt).Scan(&value.ID, &value.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert order: %w", err)
		}
		value.CreatedAt = value.CreatedAt.UTC()
		for i, item := range value.Items {
			_, err := tx.Exec(ctx, `
				INSERT INTO order_items (order_id, position, name, quantity, price)
				VALUES ($1, $2, $3, $4, $5)
			`, value.ID, i+1, item.Name, item.Quantity, item.Price)
			if err != nil {
				return fmt.Errorf("insert position %d: %w", i+1, err)
			}
		}
		return insertHistory(ctx, tx, value, 0)
	})
	if err != nil {
		return order.Order{}, err
	}
	return value, nil
}

const selectOrders = `
	SELECT o.id, o.total_price, o.status, o.created_at,
		COALESCE((
			SELECT jsonb_agg(jsonb_build_object('name', i.name, 'quantity', i.quantity, 'price', i.price) ORDER BY i.position)
			FROM order_items i WHERE i.order_id = o.id
		), '[]'::jsonb),
		COALESCE((
			SELECT jsonb_agg(jsonb_build_object('status', h.status, 'changed_at', h.changed_at) ORDER BY h.position)
			FROM order_status_history h WHERE h.order_id = o.id
		), '[]'::jsonb)
	FROM orders o
`

func scanOrder(row pgx.Row) (order.Order, error) {
	var value order.Order
	if err := row.Scan(&value.ID, &value.TotalPrice, &value.Status, &value.CreatedAt, &value.Items, &value.History); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return order.Order{}, order.ErrOrderNotFound
		}
		return order.Order{}, fmt.Errorf("scan order: %w", err)
	}
	value.CreatedAt = value.CreatedAt.UTC()
	for i := range value.History {
		value.History[i].ChangedAt = value.History[i].ChangedAt.UTC()
	}
	return value, nil
}

func (r *OrderRepository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	return scanOrder(r.pool.QueryRow(ctx, selectOrders+" WHERE o.id = $1", id))
}

func (r *OrderRepository) List(ctx context.Context) ([]order.Order, error) {
	rows, err := r.pool.Query(ctx, selectOrders+" ORDER BY o.id")
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()

	values := make([]order.Order, 0)
	for rows.Next() {
		value, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *OrderRepository) Update(ctx context.Context, id int64, change func(order.Order) (order.Order, error)) (order.Order, error) {
	var updated order.Order
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var lockedID int64
		err := tx.QueryRow(ctx, "SELECT id FROM orders WHERE id = $1 FOR UPDATE", id).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return order.ErrOrderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}

		value, err := scanOrder(tx.QueryRow(ctx, selectOrders+" WHERE o.id = $1", lockedID))
		if err != nil {
			return err
		}
		historyLength := len(value.History)
		updated, err = change(value)
		if err != nil {
			return err
		}
		updated.ID = lockedID
		if _, err := tx.Exec(ctx, "UPDATE orders SET status = $1 WHERE id = $2", updated.Status, lockedID); err != nil {
			return fmt.Errorf("update order status: %w", err)
		}
		return insertHistory(ctx, tx, updated, historyLength)
	})
	if err != nil {
		return order.Order{}, err
	}
	return updated, nil
}

func insertHistory(ctx context.Context, tx pgx.Tx, value order.Order, from int) error {
	for i := from; i < len(value.History); i++ {
		change := value.History[i]
		_, err := tx.Exec(ctx, `
			INSERT INTO order_status_history (order_id, position, status, changed_at)
			VALUES ($1, $2, $3, $4)
		`, value.ID, i+1, change.Status, change.ChangedAt)
		if err != nil {
			return fmt.Errorf("insert status history: %w", err)
		}
	}
	return nil
}
