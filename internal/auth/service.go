package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"bhm-be-go/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
)

type User struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	FullName string `json:"fullName"`
	Role     string `json:"role"`
}

type Actor struct {
	User      User
	SessionID string
	CSRFToken string
	ExpiresAt time.Time
}

func (a Actor) IsAdmin() bool { return a.User.Role == "ADMIN" }

type Service struct {
	pool    *pgxpool.Pool
	ttl     time.Duration
	idleTTL time.Duration
}

func NewService(pool *pgxpool.Pool, ttl, idleTTL time.Duration) *Service {
	return &Service{pool: pool, ttl: ttl, idleTTL: idleTTL}
}

type LoginResult struct {
	User      User      `json:"user"`
	CSRFToken string    `json:"csrfToken"`
	ExpiresAt time.Time `json:"expiresAt"`
	Token     string    `json:"-"`
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var (
		user   User
		hash   string
		status string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, email, full_name, role, status, password_hash
		FROM users WHERE email = $1`, email,
	).Scan(&user.ID, &user.Email, &user.FullName, &user.Role, &status, &hash)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LoginResult{}, invalidCredentials()
		}
		return LoginResult{}, err
	}
	if status != "ACTIVE" || !VerifyPassword(password, hash) {
		return LoginResult{}, invalidCredentials()
	}
	tokenRaw, err := randomToken(32)
	if err != nil {
		return LoginResult{}, err
	}
	csrf, err := randomToken(32)
	if err != nil {
		return LoginResult{}, err
	}
	expiresAt := time.Now().Add(s.ttl)
	tokenHash := sha256.Sum256([]byte(tokenRaw))
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (user_id, token_hash, csrf_token, expires_at)
		VALUES ($1, $2, $3, $4)`, user.ID, tokenHash[:], csrf, expiresAt); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{User: user, CSRFToken: csrf, ExpiresAt: expiresAt, Token: tokenRaw}, nil
}

func (s *Service) Authenticate(ctx context.Context, tokenRaw string) (Actor, error) {
	if tokenRaw == "" {
		return Actor{}, unauthenticated()
	}
	tokenHash := sha256.Sum256([]byte(tokenRaw))
	var (
		actor     Actor
		lastSeen  time.Time
		expiresAt time.Time
		status    string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.csrf_token, s.last_seen_at, s.expires_at,
		       u.id, u.email, u.full_name, u.role, u.status
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()`, tokenHash[:],
	).Scan(
		&actor.SessionID, &actor.CSRFToken, &lastSeen, &expiresAt,
		&actor.User.ID, &actor.User.Email, &actor.User.FullName, &actor.User.Role, &status,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Actor{}, unauthenticated()
		}
		return Actor{}, err
	}
	now := time.Now()
	if status != "ACTIVE" || now.After(expiresAt) || now.After(lastSeen.Add(s.idleTTL)) {
		return Actor{}, unauthenticated()
	}
	if now.Sub(lastSeen) > 5*time.Minute {
		_, _ = s.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now() WHERE id = $1`, actor.SessionID)
	}
	actor.ExpiresAt = expiresAt
	return actor, nil
}

func (s *Service) Logout(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, sessionID)
	return err
}

// CanAccessProperty implements the property scope check. ADMIN has access to
// every property; MANAGER access is granted only by an assignment row.
func (s *Service) CanAccessProperty(ctx context.Context, actor Actor, propertyID string) (bool, error) {
	if actor.IsAdmin() {
		return true, nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM property_assignments
			WHERE property_id = $1 AND user_id = $2
		)`, propertyID, actor.User.ID,
	).Scan(&exists)
	return exists, err
}

func (s *Service) RequirePropertyAccess(ctx context.Context, actor Actor, propertyID string) error {
	ok, err := s.CanAccessProperty(ctx, actor, propertyID)
	if err != nil {
		return err
	}
	if !ok {
		return platform.NotFound("Resource not found.")
	}
	return nil
}

func (s *Service) RequireCSRF(actor Actor, provided string) error {
	if subtle.ConstantTimeCompare([]byte(actor.CSRFToken), []byte(provided)) != 1 {
		return &platform.APIError{HTTPStatus: http.StatusForbidden, Code: "CSRF_INVALID", Message: "The CSRF token is missing or invalid."}
	}
	return nil
}

func invalidCredentials() error {
	return &platform.APIError{HTTPStatus: http.StatusUnauthorized, Code: "INVALID_CREDENTIALS", Message: "Invalid email or password."}
}

func unauthenticated() error {
	return &platform.APIError{HTTPStatus: http.StatusUnauthorized, Code: "UNAUTHENTICATED", Message: "Authentication is required."}
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

const (
	argonMemory      = 19 * 1024
	argonIterations  = 2
	argonParallelism = 1
	argonSaltLength  = 16
	argonKeyLength   = 32
)

func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLength)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonIterations, argonParallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

func VerifyPassword(password, encoded string) bool {
	var memory uint32
	var iterations uint32
	var parallelism uint8
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}
