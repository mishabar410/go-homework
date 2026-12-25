package migrations

import (
	"embed"
	"errors"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

//go:embed *.sql
var files embed.FS

func Run(databaseURL, direction string) (err error) {
	source, err := iofs.New(files, ".")
	if err != nil {
		return err
	}
	_, address, ok := strings.Cut(databaseURL, "://")
	if !ok {
		return errors.New("DATABASE_URL must be a PostgreSQL URL")
	}
	runner, err := migrate.NewWithSourceInstance("iofs", source, "pgx5://"+address)
	if err != nil {
		_ = source.Close()
		return err
	}
	defer func() {
		sourceErr, dbErr := runner.Close()
		err = errors.Join(err, sourceErr, dbErr)
	}()

	switch direction {
	case "up":
		err = runner.Up()
	case "down":
		err = runner.Steps(-1)
	default:
		return errors.New("migration direction must be up or down")
	}
	if errors.Is(err, migrate.ErrNoChange) {
		return nil
	}
	return err
}
