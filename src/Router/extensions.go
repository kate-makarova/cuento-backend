package Router

// authOnlyRoutes holds the routes a build adds to the auth-only group (a signed-in user, with
// no per-route permission check: the handler checks authorization) from an init function.
// This build adds none.
var authOnlyRoutes []func(*CustomRouter)

// RegisterAuthOnly adds routes to the auth-only group. Call it from an init function.
func RegisterAuthOnly(add func(*CustomRouter)) {
	authOnlyRoutes = append(authOnlyRoutes, add)
}

// ApplyAuthOnly adds the routes registered with RegisterAuthOnly to r, the auth-only group.
func ApplyAuthOnly(r *CustomRouter) {
	for _, add := range authOnlyRoutes {
		add(r)
	}
}
