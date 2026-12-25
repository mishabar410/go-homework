package service

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"example.com/order-service/internal/order"
)

type OrderService struct {
	repository order.Repository
}

func NewOrderService(repository order.Repository) *OrderService {
	return &OrderService{repository: repository}
}

func (s *OrderService) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	if len(input.Items) == 0 {
		return order.Order{}, order.ErrInvalidOrder
	}

	items := slices.Clone(input.Items)
	var total int64
	for i := range items {
		item := &items[i]
		item.Name = strings.TrimSpace(item.Name)
		if item.Name == "" || item.Quantity <= 0 || item.Price <= 0 {
			return order.Order{}, order.ErrInvalidOrder
		}
		if item.Price > (math.MaxInt64-total)/int64(item.Quantity) {
			return order.Order{}, order.ErrInvalidOrder
		}
		total += item.Price * int64(item.Quantity)
	}

	now := time.Now().UTC()
	return s.repository.Create(ctx, order.Order{
		Items:      items,
		TotalPrice: total,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History:    []order.StatusChange{{Status: order.StatusNew, ChangedAt: now}},
	})
}

func (s *OrderService) GetByID(ctx context.Context, id int64) (order.Order, error) {
	return s.repository.GetByID(ctx, id)
}

func (s *OrderService) List(ctx context.Context) ([]order.Order, error) {
	return s.repository.List(ctx)
}

func (s *OrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	switch status {
	case order.StatusNew, order.StatusProcessing, order.StatusCompleted, order.StatusCancelled:
	default:
		return order.Order{}, order.ErrInvalidStatus
	}

	return s.repository.Update(ctx, id, func(value order.Order) (order.Order, error) {
		if !allowedTransition(value.Status, status) {
			return order.Order{}, order.ErrInvalidStatusTransition
		}

		now := time.Now().UTC()
		if n := len(value.History); n > 0 && now.Before(value.History[n-1].ChangedAt) {
			now = value.History[n-1].ChangedAt
		}
		value.Status = status
		value.History = append(value.History, order.StatusChange{Status: status, ChangedAt: now})
		return value, nil
	})
}

func allowedTransition(from, to order.Status) bool {
	switch from {
	case order.StatusNew:
		return to == order.StatusProcessing || to == order.StatusCancelled
	case order.StatusProcessing:
		return to == order.StatusCompleted || to == order.StatusCancelled
	default:
		return false
	}
}

func (s *OrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	value, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return value.History, nil
}
