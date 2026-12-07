package mysqlclient

import (
	"log/slog"

	"github.com/go-sql-driver/mysql"
)

// DriverConfig exposes the driver config cfg maps to, which the built pool's connector hides.
func DriverConfig(cfg Config) (*mysql.Config, error) {
	return driverConfig(cfg, slog.New(slog.DiscardHandler), 0)
}
