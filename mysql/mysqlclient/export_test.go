package mysqlclient

import (
	"log/slog"

	"github.com/go-sql-driver/mysql"
)

// DriverConfig exposes the driver config spec maps to, which the built pool's connector hides.
func DriverConfig(spec Spec) (*mysql.Config, error) {
	return driverConfig(spec, slog.New(slog.DiscardHandler))
}
