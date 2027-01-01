package mysqlclient

import (
	"log/slog"
	"net"

	"github.com/go-sql-driver/mysql"
)

// Checked exposes what the driver is given for conn, a connection a dialer made.
func Checked(conn net.Conn) net.Conn {
	return checked(conn)
}

// DriverConfig exposes the driver config spec maps to, which the built pool's connector hides.
func DriverConfig(spec Spec) (*mysql.Config, error) {
	return driverConfig(spec, nil, slog.New(slog.DiscardHandler))
}
