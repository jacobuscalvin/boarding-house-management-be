package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/billing"
	"bhm-be-go/internal/floorplan"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/maintenance"
	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/property"
	"bhm-be-go/internal/workflow"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	cfg         platform.Config
	pool        *pgxpool.Pool
	auth        *auth.Service
	properties  *property.Service
	floorplan   *floorplan.Service
	leasing     *leasing.Service
	maintenance *maintenance.Service
	billing     *billing.Service
	workflow    *workflow.Service
}

func NewServer(
	cfg platform.Config,
	pool *pgxpool.Pool,
	authSvc *auth.Service,
	properties *property.Service,
	floorPlanSvc *floorplan.Service,
	leasingSvc *leasing.Service,
	maintenanceSvc *maintenance.Service,
	billingSvc *billing.Service,
	workflowSvc *workflow.Service,
) http.Handler {
	s := &Server{
		cfg: cfg, pool: pool, auth: authSvc, properties: properties,
		floorplan: floorPlanSvc, leasing: leasingSvc, maintenance: maintenanceSvc,
		billing: billingSvc, workflow: workflowSvc,
	}
	r := chi.NewRouter()
	r.Use(platform.RequestID, platform.Recoverer)

	r.Get("/health/live", s.healthLive)
	r.Get("/health/ready", s.healthReady)

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/login", s.login)

		// Public guest endpoints. They are read-only and return explicit,
		// public-safe projections from the floor plan module.
		r.Get("/public/properties", s.publicProperties)
		r.Get("/public/properties/{propertyId}/floors", s.publicFloors)
		r.Get("/public/floors/{floorId}/layout", s.publicLayout)
		r.Get("/public/rooms/{roomId}", s.publicRoom)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Get("/auth/session", s.session)
			r.With(s.requireCSRF).Post("/auth/logout", s.logout)

			r.Get("/properties", s.listProperties)
			r.Get("/properties/{propertyId}/floors", s.listFloors)
			r.Get("/properties/{propertyId}/rooms", s.listRooms)
			r.Get("/floors/{floorId}/layout", s.getAdminLayout)
			r.Get("/rooms/{roomId}", s.getRoomDetail)

			r.Group(func(r chi.Router) {
				r.Use(s.requireCSRF)
				r.Post("/properties", s.createProperty)
				r.Patch("/properties/{propertyId}", s.updateProperty)
				r.Post("/properties/{propertyId}/floors", s.createFloor)
				r.Post("/properties/{propertyId}/rooms", s.createRoom)
				r.Put("/floors/{floorId}/layout", s.saveLayout)
				r.Post("/floors/{floorId}/layout/publish", s.publishLayout)
				r.Patch("/rooms/{roomId}", s.updateRoom)
				r.Post("/rooms/{roomId}/tenants", s.addTenant)
				r.Post("/rooms/{roomId}/reservations", s.addReservation)
				r.Post("/rooms/{roomId}/maintenance", s.createMaintenance)
				r.Post("/maintenance/{maintenanceId}/resolve", s.resolveMaintenance)
				r.Post("/leases/{leaseId}/approve", s.approveLease)
				r.Post("/leases/{leaseId}/check-in", s.checkInLease)
				r.Post("/leases/{leaseId}/check-out", s.checkOutLease)
				r.Post("/leases/{leaseId}/cancel", s.cancelLease)
			})
		})
	})
	return r
}

type actorContextKey struct{}

func actorFrom(r *http.Request) (auth.Actor, bool) {
	actor, ok := r.Context().Value(actorContextKey{}).(auth.Actor)
	return actor, ok
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(s.cfg.CookieName)
		if err != nil {
			s.fail(w, r, &platform.APIError{HTTPStatus: http.StatusUnauthorized, Code: "UNAUTHENTICATED", Message: "Authentication is required."})
			return
		}
		actor, err := s.auth.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorContextKey{}, actor)))
	})
}

func (s *Server) requireCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		actor, ok := actorFrom(r)
		if !ok {
			s.fail(w, r, &platform.APIError{HTTPStatus: http.StatusUnauthorized, Code: "UNAUTHENTICATED", Message: "Authentication is required."})
			return
		}
		if err := s.auth.RequireCSRF(actor, r.Header.Get("X-CSRF-Token")); err != nil {
			s.fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *platform.APIError
	if errors.As(err, &apiErr) {
		platform.WriteError(w, r, apiErr)
		return
	}
	log.Printf("request error request_id=%s: %v", w.Header().Get("X-Request-Id"), err)
	platform.WriteError(w, r, &platform.APIError{HTTPStatus: http.StatusInternalServerError, Code: "INTERNAL_ERROR", Message: "An unexpected error occurred."})
}

func (s *Server) healthLive(w http.ResponseWriter, _ *http.Request) {
	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) healthReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.pool.Ping(ctx); err != nil {
		platform.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
