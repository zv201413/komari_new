package logger

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// GinLogger records completed requests. Query values are intentionally omitted
// because they commonly contain credentials or other sensitive data.
func GinLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		status, path := c.Writer.Status(), c.Request.URL.Path
		success := (status >= 200 && status < 300) || status == 304
		apiRequest := path == "/api" || strings.HasPrefix(path, "/api/") || path == "/ping"
		if success && len(c.Errors) == 0 && !apiRequest {
			return
		}

		message := fmt.Sprintf("%d %s %s | %s | %s",
			status, c.Request.Method, path, c.ClientIP(), time.Since(start))
		if len(c.Errors) > 0 {
			message += " | " + c.Errors.String()
		}

		switch {
		case status >= 500:
			Error("gin", message)
		case status >= 400:
			Warn("gin", message)
		default:
			Info("gin", message)
		}
	}
}

func GinRecovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if err := recover(); err != nil {
				Error("http", "panic recovered",
					"error", fmt.Sprint(err),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
				)
				c.AbortWithStatus(500)
			}
		}()
		c.Next()
	}
}
