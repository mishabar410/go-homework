# Домашние задания по Go

Каждый урок лежит в своей папке. Внутри неё задачи оформлены как отдельные Go-модули с тестами.

| Урок | Тема | Папка |
|---|---|---|
| 2 | Типы данных и управление потоком | [lesson-02](lesson-02) |
| 3 | Функции, указатели и составные типы | [lesson-03](lesson-03) |
| 5 | Ошибки в сервисе уведомлений | [lesson-05](lesson-05) |
| 7 | Unit-тестирование | [lesson-07](lesson-07) |
| 8 | HTTP-сервер | [lesson-08](lesson-08) |
| 10 | Контрольная. Сервис заказов | [lesson-10](lesson-10) |

## Как проверить

```bash
(cd lesson-02 && for d in 0*/; do (cd "$d" && go test ./...); done)
(cd lesson-03 && go test ./...)
(cd lesson-05 && go test ./...)
(cd lesson-07 && go test ./homework/...)
(cd lesson-08 && go test ./...)
(cd lesson-10 && go test ./...)
```
