# Контрольная №1. Сервис заказов

Сервис создаёт заказы, считает их стоимость и хранит историю статусов. Данные хранятся в памяти и сбрасываются при перезапуске.

## Запуск

Из папки lesson-10, Go 1.22 или новее.

```bash
go run ./cmd/api
```

Адрес по умолчанию — localhost:8080. Переменная HTTP_ADDR задаёт другой адрес. Swagger UI открывается по адресу http://localhost:8080/swagger/index.html.

| Метод | Путь | Результат |
|---|---|---|
| GET | /health | 200, сервис работает |
| POST | /api/v1/orders | 201, новый заказ |
| GET | /api/v1/orders | 200, список заказов |
| GET | /api/v1/orders/{id} | 200, заказ |
| PATCH | /api/v1/orders/{id}/status | 200, обновлённый заказ |
| GET | /api/v1/orders/{id}/history | 200, история статусов |

```bash
curl -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":500000}]}' \
  http://localhost:8080/api/v1/orders

curl -X PATCH -H 'Content-Type: application/json' \
  -d '{"status":"processing"}' \
  http://localhost:8080/api/v1/orders/1/status
```

Цена указывается в копейках. Название товара обязательно, цена и количество должны быть положительными. Новый заказ получает статус new. Из new можно перейти в processing или cancelled, из processing — в completed или cancelled. История начинается с new и пополняется при каждом успешном переходе.

Ошибки возвращаются в JSON с полями error и code. Неверный ввод даёт 400, неизвестный заказ — 404, запрещённый переход — 409, внутренняя ошибка — 500. Логи содержат метод, путь, код ответа, длительность в миллисекундах и request_id. Тот же ID возвращается в заголовке X-Request-ID.

## Проверка

```bash
go test ./...
go test ./internal/service/... -cover
go vet ./...
go build ./...
```
