package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"itsjool.com/code-review/internal/logging"
)

func (s *Server) requestLoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := fmt.Sprintf("req-%08d", s.requestSequence.Add(1))
		ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout)
		defer cancel()
		ctx = logging.WithLogger(ctx, s.logger)
		ctx = logging.WithRequestID(ctx, requestID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", requestID)

		started := time.Now()
		response := &responseLoggingWriter{ResponseWriter: w}
		next.ServeHTTP(response, r)
		s.logger.InfoContext(ctx, "http request",
			"request_id", requestID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", response.statusCode(),
			"bytes", response.bytes,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

type responseLoggingWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *responseLoggingWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseLoggingWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	w.bytes += n
	return n, err
}

func (w *responseLoggingWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *responseLoggingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseLoggingWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func requestIDFromContext(ctx context.Context) string {
	return logging.RequestID(ctx)
}
