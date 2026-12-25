# Итоговый проект по Go. Сервис заказов

Сервис продолжает КР №1. API создаёт заказы, рассчитывает стоимость в копейках, меняет статус и возвращает историю. Приложение хранит данные в PostgreSQL 16. Для сборки вне Docker нужен Go 1.22 или новее. Используются chi, pgx, golang-migrate и Swagger UI.

## Запуск из чистого клона

Из папки final-project с Docker и Docker Compose v2.

```bash
cp .env.example .env
docker compose up --build -d
docker compose ps -a
curl --fail http://localhost:8080/health
```

Compose поднимает PostgreSQL, ждёт его готовности, применяет миграции и запускает API. Сервис migrate завершается после применения миграций. Если сервер ещё стартует, повторите запрос к health или посмотрите `docker compose logs api migrate`. [Swagger UI](http://localhost:8080/swagger/index.html) и [спецификация](http://localhost:8080/swagger/doc.json) доступны на том же порте.

| Переменная | Назначение |
|---|---|
| POSTGRES_PASSWORD | Пароль локального PostgreSQL. В примере задано демонстрационное значение |
| POSTGRES_PORT | Порт БД на компьютере, по умолчанию 55432 |
| API_PORT | Порт API на компьютере, по умолчанию 8080 |
| DATABASE_URL | URL PostgreSQL для API и миграций. Compose формирует его автоматически |
| HTTP_ADDR | Адрес сервера при запуске вне Compose, по умолчанию :8080 |
| TEST_DATABASE_URL | URL отдельной БД для интеграционных тестов |

## Миграции и запуск вне контейнера API

```bash
docker compose up -d --wait db
export DATABASE_URL='postgres://orders:local_demo_only@127.0.0.1:55432/orders?sslmode=disable'
go run ./cmd/migrate up
go run ./cmd/api
```

Укажите свои порт и пароль, если изменили .env. Для отката одной версии на пустой или тестовой БД используйте `go run ./cmd/migrate down`. Начальная down-миграция удаляет таблицы заказов и их данные.

## Архитектура и БД

Запрос проходит от chi-обработчика через сервис к репозиторию PostgreSQL. Обработчик передаёт r.Context(), сервис применяет бизнес-правила, а репозиторий использует тот же контекст для запросов pgx. При старте открывается пул и выполняется Ping с таймаутом 5 секунд. При SIGINT/SIGTERM сервер до 10 секунд ждёт активные запросы и затем закрывает соединения.

Заказ связан с позициями и историей по order_id. Составные первичные ключи (order_id, position) индексируют чтение связанных строк в порядке добавления. CHECK защищает положительные цену и количество и допустимые значения статуса. Создание заказа, позиций и первой записи истории выполняется в одной транзакции. При смене статуса SELECT FOR UPDATE блокирует строку заказа до завершения транзакции. Новый статус и запись истории фиксируются вместе.

Новый заказ получает статус new. Разрешены переходы new → processing, new → cancelled, processing → completed и processing → cancelled. Ошибки имеют поля error и code. Неверный ввод даёт 400, неизвестный заказ — 404, запрещённый переход — 409, внутренняя ошибка — 500. Логи содержат метод, путь, статус, длительность в миллисекундах и request_id.

## Демо

Если запускали API через Compose, используйте эти команды. В ID подставьте число из ответа на POST.

```bash
BASE=http://localhost:8080
curl -i "$BASE/health"
curl -i -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}' "$BASE/api/v1/orders"
ID=1
curl -i "$BASE/api/v1/orders"
curl -i "$BASE/api/v1/orders/$ID"
curl -i -X PATCH -H 'Content-Type: application/json' \
  -d '{"status":"processing"}' "$BASE/api/v1/orders/$ID/status"
curl -i -X PATCH -H 'Content-Type: application/json' \
  -d '{"status":"completed"}' "$BASE/api/v1/orders/$ID/status"
curl -i "$BASE/api/v1/orders/$ID/history"
curl -i -X PATCH -H 'Content-Type: application/json' \
  -d '{"status":"cancelled"}' "$BASE/api/v1/orders/$ID/status"
docker compose stop api
docker compose logs --tail=5 api
docker compose start api
curl -i "$BASE/api/v1/orders/$ID"
curl -i "$BASE/api/v1/orders/$ID/history"
```

Ожидаются 201 на создание, сумма 300000, история new → processing → completed и 409 на отмену. После перезапуска заказ и история доступны с тем же ID. При запуске через go run остановите сервер Ctrl+C и запустите снова с той же DATABASE_URL.

## Тесты

Интеграционные тесты создают и удаляют собственную временную схему. Создайте отдельную БД для них. При повторном запуске используйте уже созданную orders_test.

```bash
docker compose exec -T db createdb -U orders orders_test
export TEST_DATABASE_URL='postgres://orders:local_demo_only@127.0.0.1:55432/orders_test?sslmode=disable'
go test -count=1 ./...
go test -race -count=1 ./...
go test ./internal/service/... -cover
go vet ./...
go build ./...
```

Модульные тесты проверяют валидацию и переходы. API-тесты проверяют маршруты, JSON, HTTP-коды и восстановление после паники. Интеграционные тесты проверяют миграции в обе стороны, сохранение позиций и истории, откат при ошибке, конкурирующие обновления и отмену SQL-запроса по контексту. Для отдельного прогона PostgreSQL используйте `go test -count=1 -v ./internal/repository/postgres` с заданной TEST_DATABASE_URL.
