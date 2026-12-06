package Middlewares

import (
	"cuento-backend/src/Logging"
	"cuento-backend/src/Services"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

const unexpectedErrorMessage = "An unexpected server error occurred"

// AppError is a custom error type to hold status codes. Create it with Fail, which records where
// the error happened for the log.
type AppError struct {
	Code    int    `json:"-"` // Hide from JSON response
	Message string `json:"error"`

	file     string
	function string
	trace    string
}

func (e *AppError) Error() string {
	return e.Message
}

// Fail adds an error to the request, to be answered as {"error": message} with status code by
// ErrorMiddleware. A 5xx is logged with the caller's file, function and stack trace.
func Fail(c *gin.Context, code int, message string) {
	appErr := &AppError{Code: code, Message: message}
	if code >= http.StatusInternalServerError {
		appErr.file, appErr.function = Logging.Caller(2)
		appErr.trace = Logging.Trace(2)
	}
	_ = c.Error(appErr) // c.Error only returns its argument wrapped
}

// ErrorMiddleware catches errors added to the context, logs server errors and sends a JSON response.
func ErrorMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next() // Process request first

		if len(c.Errors) == 0 {
			return
		}
		err := c.Errors.Last().Err

		var appErr *AppError
		if !errors.As(err, &appErr) {
			// An error added with c.Error by code that does not use Fail.
			appErr = &AppError{Code: http.StatusInternalServerError, Message: unexpectedErrorMessage}
			logRequestError(c, Logging.Entry{Code: appErr.Code, Message: err.Error(), Function: c.HandlerName()})
		} else if appErr.Code >= http.StatusInternalServerError {
			logRequestError(c, Logging.Entry{Code: appErr.Code, Message: appErr.Message, File: appErr.file, Function: appErr.function, Trace: appErr.trace})
		}
		c.JSON(appErr.Code, appErr)
	}
}

// RecoveryMiddleware answers a panicking request with a 500 and logs the panic with its trace.
// It must be the first middleware, so it covers all the others.
func RecoveryMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if recovered == http.ErrAbortHandler {
				panic(recovered) // net/http's way to abort a response on purpose
			}
			file, function, trace := Logging.PanicSite()
			logRequestError(c, Logging.Entry{
				Code:     http.StatusInternalServerError,
				Message:  fmt.Sprintf("panic: %v", recovered),
				File:     file,
				Function: function,
				Trace:    trace,
			})
			if !c.Writer.Written() {
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": unexpectedErrorMessage})
				return
			}
			c.Abort()
		}()
		c.Next()
	}
}

// logRequestError writes e as an error with the request's forum, user and the user's roles.
func logRequestError(c *gin.Context, e Logging.Entry) {
	e.Level = Logging.LevelError
	e.Message = c.Request.Method + " " + c.Request.URL.Path + ": " + e.Message
	site := Services.SiteFrom(c)
	if site == nil {
		Logging.Write(e)
		return
	}
	e.Instance = site.Name
	e.UserID = Services.GetUserIdFromContext(c)
	if e.UserID != 0 {
		roles, err := Services.GetUserRoleNames(site.DB, e.UserID)
		if err != nil {
			e.Message += " (" + err.Error() + ")"
		}
		e.UserRoles = roles
	}
	Logging.Write(e)
}
