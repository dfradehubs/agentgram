package middleware

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// responseWriter wrapper to capture status code while preserving Flusher
type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// Flush implements http.Flusher to support SSE streaming
func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Logging request logging middleware
type Logging struct {
	logger *zap.Logger
}

// NewLogging creates a new logging middleware
func NewLogging(logger *zap.Logger) *Logging {
	return &Logging{
		logger: logger,
	}
}

// Handler returns the HTTP middleware
func (l *Logging) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Wrapper to capture status code
		wrapped := &responseWriter{ResponseWriter: w, status: http.StatusOK}

		// Process request
		next.ServeHTTP(wrapped, r)

		// Log the request
		duration := time.Since(start)

		fields := []zap.Field{
			zap.String("request_id", middleware.GetReqID(r.Context())),
			zap.String("method", r.Method),
			zap.String("path", r.URL.Path),
			zap.Int("status", wrapped.status),
			zap.Duration("duration", duration),
			zap.String("remote_addr", r.RemoteAddr),
			zap.String("user_agent", r.UserAgent()),
		}
		// Ties every request of an MCP client's session together, across replicas.
		// Only the UUIDs the server issues are logged, not arbitrary client input.
		if sessionID := r.Header.Get("Mcp-Session-Id"); len(sessionID) == 36 && uuid.Validate(sessionID) == nil {
			fields = append(fields, zap.String("mcp_session_id", sessionID))
		}
		l.logger.Info("request completed", fields...)
	})
}
