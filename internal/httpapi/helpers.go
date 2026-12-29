package httpapi

import (
	"context"
	"net/http"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/platform"

	"github.com/go-chi/chi/v5"
)

func pathID(r *http.Request, name string) string {
	return chi.URLParam(r, name)
}

func (s *Server) requireFloorAccess(ctx context.Context, actor auth.Actor, floorID string) error {
	propertyID, err := s.floorplan.FloorPropertyID(ctx, floorID)
	if err != nil {
		return err
	}
	return s.auth.RequirePropertyAccess(ctx, actor, propertyID)
}

func (s *Server) requireRoomAccess(ctx context.Context, actor auth.Actor, roomID string) error {
	propertyID, err := s.properties.RoomPropertyID(ctx, roomID)
	if err != nil {
		return err
	}
	return s.auth.RequirePropertyAccess(ctx, actor, propertyID)
}

func (s *Server) requireLeaseAccess(ctx context.Context, actor auth.Actor, leaseID string) error {
	record, err := s.leasing.GetLeaseRecord(ctx, leaseID)
	if err != nil {
		return err
	}
	return s.auth.RequirePropertyAccess(ctx, actor, record.PropertyID)
}

func (s *Server) requireMaintenanceAccess(ctx context.Context, actor auth.Actor, maintenanceID string) error {
	record, err := s.maintenance.Get(ctx, maintenanceID)
	if err != nil {
		return err
	}
	if err := s.requireRoomAccess(ctx, actor, record.RoomID); err != nil {
		return err
	}
	return nil
}

func (s *Server) requireAdmin(actor auth.Actor) error {
	if !actor.IsAdmin() {
		return &platform.APIError{HTTPStatus: http.StatusForbidden, Code: "FORBIDDEN", Message: "Administrator access is required."}
	}
	return nil
}
