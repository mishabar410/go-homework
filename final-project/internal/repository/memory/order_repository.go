package memory

import (
	"context"
	"slices"
	"sync"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	mu    sync.RWMutex
	items []order.Order
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{items: make([]order.Order, 0)}
}

func (r *OrderRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value.ID = int64(len(r.items)) + 1
	r.items = append(r.items, clone(value))
	return value, nil
}

func (r *OrderRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if id <= 0 || id > int64(len(r.items)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	return clone(r.items[id-1]), nil
}

func (r *OrderRepository) List(_ context.Context) ([]order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]order.Order, len(r.items))
	for i, value := range r.items {
		items[i] = clone(value)
	}
	return items, nil
}

func (r *OrderRepository) Update(_ context.Context, id int64, change func(order.Order) (order.Order, error)) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id <= 0 || id > int64(len(r.items)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	value, err := change(clone(r.items[id-1]))
	if err != nil {
		return order.Order{}, err
	}
	value.ID = id
	r.items[id-1] = clone(value)
	return value, nil
}

func clone(value order.Order) order.Order {
	value.Items = slices.Clone(value.Items)
	value.History = slices.Clone(value.History)
	return value
}
