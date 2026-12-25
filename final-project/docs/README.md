# Swagger

Файлы спецификации генерируются из аннотаций. Команда запускается из корня модуля.

```bash
go run github.com/swaggo/swag/cmd/swag@v1.16.4 init -g main.go -d cmd/api,internal/handler,internal/order -o docs
```

После запуска сервера Swagger UI доступен на /swagger/index.html.
