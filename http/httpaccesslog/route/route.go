// Package route lists the names an Echo route's access line may show, where the route is registered. It's apart from
// httpaccesslog so that an app with no Echo router doesn't build Echo.
package route

import (
	"slices"

	"github.com/labstack/echo/v5"

	"go.saifmahmud.name/pkg/http/httpaccesslog"
)

// Show returns Echo middleware that lists names as safe to show for each request it handles, through
// [httpaccesslog.Show]: beside the names the server's settings list, and doing nothing on a server with no access log.
// On an httprouter handler's group it covers the routes added to the group after it, and on a route that route alone.
// It lists nothing for a request that matched no route, which a plain Echo router runs a group's middleware for too; a
// not-found handler that wants names shown calls [httpaccesslog.Show] itself.
//
// Put it ahead of a guard, so the names also count for the requests the guard refuses.
func Show(names ...string) echo.MiddlewareFunc {
	names = slices.Clone(names)

	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if matched(c.RouteInfo()) {
				httpaccesslog.Show(c.Request().Context(), names...)
			}

			return next(c)
		}
	}
}

// matched reports whether info is a route's, and not what Echo gives a request that matched none: its own 404 or 405, or
// a not-found route, such as those Group.Use adds.
func matched(info echo.RouteInfo) bool {
	return info.Name != echo.NotFoundRouteName && info.Name != echo.MethodNotAllowedRouteName &&
		info.Method != echo.RouteNotFound
}
