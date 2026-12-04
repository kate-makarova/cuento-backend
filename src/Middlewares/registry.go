package Middlewares

import "github.com/gin-gonic/gin"

// registered holds middleware that a build adds from an init function. main.go runs it first on
// every request, right after CORS. This build registers none.
var registered []gin.HandlerFunc

// Register adds middleware that runs before all other middleware on every request. Call it from
// an init function; init functions run in file-name order, which is the order they run in.
func Register(m gin.HandlerFunc) {
	registered = append(registered, m)
}

// Registered returns the middleware added with Register, in registration order.
func Registered() []gin.HandlerFunc {
	return registered
}
