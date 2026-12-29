package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const MaxBodyBytes = 1 << 20

// APIError is the single error shape raised by domain and HTTP code. Code is
// stable for clients; Message is human-readable and may change.
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
	Fields     map[string]string
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

func ValidationError(fields map[string]string) *APIError {
	return &APIError{
		HTTPStatus: http.StatusUnprocessableEntity,
		Code:       "VALIDATION_FAILED",
		Message:    "One or more fields are invalid.",
		Fields:     fields,
	}
}

func Conflict(code, message string) *APIError {
	return &APIError{HTTPStatus: http.StatusConflict, Code: code, Message: message}
}

func NotFound(message string) *APIError {
	return &APIError{HTTPStatus: http.StatusNotFound, Code: "NOT_FOUND", Message: message}
}

func Unprocessable(code, message string) *APIError {
	return &APIError{HTTPStatus: http.StatusUnprocessableEntity, Code: code, Message: message}
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
	RequestID string            `json:"requestId"`
}

func requestIDFrom(r *http.Request) string {
	if id, ok := r.Context().Value(requestIDKey{}).(string); ok {
		return id
	}
	return ""
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func WriteData(w http.ResponseWriter, status int, data any) {
	WriteJSON(w, status, map[string]any{"data": data})
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		apiErr = &APIError{
			HTTPStatus: http.StatusInternalServerError,
			Code:       "INTERNAL_ERROR",
			Message:    "An unexpected error occurred.",
		}
	}
	if apiErr.Fields == nil {
		apiErr.Fields = nil
	}
	WriteJSON(w, apiErr.HTTPStatus, errorEnvelope{Error: errorBody{
		Code:      apiErr.Code,
		Message:   apiErr.Message,
		Fields:    apiErr.Fields,
		RequestID: requestIDFrom(r),
	}})
}

// DecodeJSON reads exactly one JSON object, rejects unknown members, and maps
// structural failures to stable API errors.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return &APIError{HTTPStatus: http.StatusRequestEntityTooLarge, Code: "PAYLOAD_TOO_LARGE", Message: "Request body is too large."}
		}
		if errors.Is(err, io.EOF) {
			return &APIError{HTTPStatus: http.StatusBadRequest, Code: "MALFORMED_REQUEST", Message: "Request body must be a JSON object."}
		}
		if strings.Contains(err.Error(), "unknown field") {
			return &APIError{HTTPStatus: http.StatusBadRequest, Code: "MALFORMED_REQUEST", Message: "Request body contains an unknown field."}
		}
		return &APIError{HTTPStatus: http.StatusBadRequest, Code: "MALFORMED_REQUEST", Message: "Request body is not valid JSON."}
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return &APIError{HTTPStatus: http.StatusBadRequest, Code: "MALFORMED_REQUEST", Message: "Request body must contain exactly one JSON object."}
	}
	return nil
}

func RequireMethod(r *http.Request, method string) error {
	if r.Method != method {
		return &APIError{HTTPStatus: http.StatusMethodNotAllowed, Code: "METHOD_NOT_ALLOWED", Message: fmt.Sprintf("Use %s for this resource.", method)}
	}
	return nil
}
