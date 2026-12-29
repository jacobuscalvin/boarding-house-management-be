package platform

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
)

type requestIDKey struct{}

// RequestID adds a correlation ID to the request context and response.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 128 {
			var b [16]byte
			_, _ = rand.Read(b[:])
			id = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// Recoverer converts panics to the standard error envelope.
func Recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic request_id=%s: %v", requestIDFrom(r), recovered)
				WriteError(w, r, &APIError{HTTPStatus: http.StatusInternalServerError, Code: "INTERNAL_ERROR", Message: "An unexpected error occurred."})
			}
		}()
		next.ServeHTTP(w, r)
	})
}
