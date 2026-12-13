package service_test

import (
	"context"
	"math"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

type stubRepository struct {
	values []order.Order
}

func (r *stubRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	value.ID = int64(len(r.values) + 1)
	r.values = append(r.values, value)
	return value, nil
}

func (r *stubRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	if id <= 0 || id > int64(len(r.values)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	return r.values[id-1], nil
}

func (r *stubRepository) List(context.Context) ([]order.Order, error) {
	return r.values, nil
}

func (r *stubRepository) Update(ctx context.Context, id int64, change func(order.Order) (order.Order, error)) (order.Order, error) {
	value, err := r.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, err
	}
	value, err = change(value)
	if err != nil {
		return order.Order{}, err
	}
	r.values[id-1] = value
	return value, nil
}

func TestCreate(t *testing.T) {
	valid := order.Item{Name: "Keyboard", Quantity: 2, Price: 150}
	for _, tt := range []struct {
		name  string
		items []order.Item
		total int64
	}{
		{name: "multiple items", items: []order.Item{valid, {Name: "Mouse", Quantity: 3, Price: 20}}, total: 360},
		{name: "empty"},
		{name: "blank name", items: []order.Item{{Name: " ", Quantity: 1, Price: 1}}},
		{name: "zero quantity", items: []order.Item{{Name: "Mouse", Price: 1}}},
		{name: "negative quantity", items: []order.Item{{Name: "Mouse", Quantity: -1, Price: 1}}},
		{name: "zero price", items: []order.Item{{Name: "Mouse", Quantity: 1}}},
		{name: "negative price", items: []order.Item{{Name: "Mouse", Quantity: 1, Price: -1}}},
		{name: "product overflows", items: []order.Item{{Name: "Mouse", Quantity: 2, Price: math.MaxInt64}}},
		{name: "sum overflows", items: []order.Item{valid, {Name: "Mouse", Quantity: 1, Price: math.MaxInt64}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubRepository{}
			svc := service.NewOrderService(repo)
			got, err := svc.Create(context.Background(), order.CreateOrderInput{Items: tt.items})
			if tt.total == 0 {
				require.ErrorIs(t, err, order.ErrInvalidOrder)
				require.Empty(t, repo.values)
				return
			}
			require.NoError(t, err)
			require.Positive(t, got.ID)
			require.Equal(t, tt.items, got.Items)
			require.Equal(t, tt.total, got.TotalPrice)
			require.Equal(t, order.StatusNew, got.Status)
			require.False(t, got.CreatedAt.IsZero())
			require.Equal(t, []order.StatusChange{{Status: order.StatusNew, ChangedAt: got.CreatedAt}}, got.History)
		})
	}
}

func TestReadOrders(t *testing.T) {
	ctx := context.Background()
	first := order.Order{ID: 1, Status: order.StatusNew}
	second := order.Order{ID: 2, Status: order.StatusProcessing}
	svc := service.NewOrderService(&stubRepository{values: []order.Order{first, second}})
	for _, tt := range []struct {
		name string
		id   int64
		want order.Order
		err  error
	}{
		{"existing order", 1, first, nil},
		{"missing order", 3, order.Order{}, order.ErrOrderNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := svc.GetByID(ctx, tt.id)
			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.want, got)
		})
	}
	got, err := svc.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []order.Order{first, second}, got)
	_, err = svc.History(ctx, 3)
	require.ErrorIs(t, err, order.ErrOrderNotFound)
}

func TestStatusTransitions(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name     string
		from, to order.Status
		err      error
	}{
		{"start processing", order.StatusNew, order.StatusProcessing, nil},
		{"cancel new", order.StatusNew, order.StatusCancelled, nil},
		{"complete processing", order.StatusProcessing, order.StatusCompleted, nil},
		{"cancel processing", order.StatusProcessing, order.StatusCancelled, nil},
		{"skip processing", order.StatusNew, order.StatusCompleted, order.ErrInvalidStatusTransition},
		{"return to new", order.StatusProcessing, order.StatusNew, order.ErrInvalidStatusTransition},
		{"same status", order.StatusNew, order.StatusNew, order.ErrInvalidStatusTransition},
		{"completed is final", order.StatusCompleted, order.StatusCancelled, order.ErrInvalidStatusTransition},
		{"cancelled is final", order.StatusCancelled, order.StatusProcessing, order.ErrInvalidStatusTransition},
		{"unknown status", order.StatusNew, "unknown", order.ErrInvalidStatus},
	} {
		t.Run(tt.name, func(t *testing.T) {
			previous := order.StatusChange{Status: tt.from, ChangedAt: time.Now().Add(-time.Second)}
			initial := order.Order{ID: 1, Status: tt.from, History: []order.StatusChange{previous}}
			svc := service.NewOrderService(&stubRepository{values: []order.Order{initial}})
			got, err := svc.UpdateStatus(ctx, 1, tt.to)
			require.ErrorIs(t, err, tt.err)

			history, err := svc.History(ctx, 1)
			require.NoError(t, err)
			if tt.err != nil {
				require.Equal(t, initial.History, history)
				return
			}
			require.Equal(t, tt.to, got.Status)
			require.Len(t, history, 2)
			require.Equal(t, previous, history[0])
			require.Equal(t, tt.to, history[1].Status)
			require.False(t, history[1].ChangedAt.Before(history[0].ChangedAt))
		})
	}
	svc := service.NewOrderService(&stubRepository{})
	_, err := svc.UpdateStatus(ctx, 1, order.StatusProcessing)
	require.ErrorIs(t, err, order.ErrOrderNotFound)
}

func TestConcurrentStatusUpdates(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewOrderRepository()
	first, second := service.NewOrderService(repo), service.NewOrderService(repo)
	value, err := first.Create(ctx, order.CreateOrderInput{
		Items: []order.Item{{Name: "Keyboard", Quantity: 1, Price: 100}},
	})
	require.NoError(t, err)

	start := make(chan struct{})
	results := make(chan error, 2)
	for _, svc := range []*service.OrderService{first, second} {
		go func() {
			<-start
			_, err := svc.UpdateStatus(ctx, value.ID, order.StatusProcessing)
			results <- err
		}()
	}
	close(start)

	errs := []error{<-results, <-results}
	require.Contains(t, errs, nil)
	require.Contains(t, errs, order.ErrInvalidStatusTransition)
	got, err := first.GetByID(ctx, value.ID)
	require.NoError(t, err)
	require.Equal(t, order.StatusProcessing, got.Status)
	require.Len(t, got.History, 2)
	require.Equal(t, order.StatusProcessing, got.History[1].Status)
}
