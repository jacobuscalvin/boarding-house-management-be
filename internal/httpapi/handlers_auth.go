package httpapi

import (
	"net/http"
	"strings"
	"time"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/platform"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type sessionResponse struct {
	User      auth.User `json:"user"`
	CSRFToken string    `json:"csrfToken"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	fields := map[string]string{}
	if req.Email == "" || len(req.Email) > 254 {
		fields["email"] = "Email is required."
	}
	if req.Password == "" || len(req.Password) > 256 {
		fields["password"] = "Password is required."
	}
	if len(fields) > 0 {
		s.fail(w, r, platform.ValidationError(fields))
		return
	}
	result, err := s.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cfg.CookieName, Value: result.Token, Path: "/", HttpOnly: true,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode,
		Expires: result.ExpiresAt, MaxAge: int(time.Until(result.ExpiresAt).Seconds()),
	})
	platform.WriteData(w, http.StatusOK, sessionResponse{
		User: result.User, CSRFToken: result.CSRFToken, ExpiresAt: result.ExpiresAt,
	})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	platform.WriteData(w, http.StatusOK, sessionResponse{
		User: actor.User, CSRFToken: actor.CSRFToken, ExpiresAt: actor.ExpiresAt,
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	if err := s.auth.Logout(r.Context(), actor.SessionID); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cfg.CookieName, Value: "", Path: "/", HttpOnly: true,
		Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
	w.WriteHeader(http.StatusNoContent)
}
