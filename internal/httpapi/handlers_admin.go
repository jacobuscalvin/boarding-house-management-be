package httpapi

import (
	"net/http"

	"bhm-be-go/internal/floorplan"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/property"
)

func (s *Server) listProperties(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	items, err := s.properties.ListProperties(r.Context(), actor.User.ID, actor.IsAdmin())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, items)
}

type createPropertyRequest struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	AddressLine1 string `json:"addressLine1"`
	City         string `json:"city"`
	IsPublic     bool   `json:"isPublic"`
}

func (s *Server) createProperty(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	if err := s.requireAdmin(actor); err != nil {
		s.fail(w, r, err)
		return
	}
	var req createPropertyRequest
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	created, err := s.properties.CreateProperty(r.Context(), actor.User.ID, property.Property{
		Code: req.Code, Name: req.Name, AddressLine1: req.AddressLine1, City: req.City, IsPublic: req.IsPublic,
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusCreated, created)
}

func (s *Server) updateProperty(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	if err := s.requireAdmin(actor); err != nil {
		s.fail(w, r, err)
		return
	}
	propertyID := pathID(r, "propertyId")
	var req property.PropertyUpdate
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	updated, err := s.properties.UpdateProperty(r.Context(), propertyID, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, updated)
}

func (s *Server) listFloors(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	propertyID := pathID(r, "propertyId")
	if err := s.auth.RequirePropertyAccess(r.Context(), actor, propertyID); err != nil {
		s.fail(w, r, err)
		return
	}
	floors, err := s.floorplan.ListAdminFloors(r.Context(), propertyID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, floors)
}

func (s *Server) listRooms(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	propertyID := pathID(r, "propertyId")
	if err := s.auth.RequirePropertyAccess(r.Context(), actor, propertyID); err != nil {
		s.fail(w, r, err)
		return
	}
	rooms, err := s.properties.ListRoomsByProperty(r.Context(), propertyID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, rooms)
}

func (s *Server) createFloor(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	propertyID := pathID(r, "propertyId")
	if err := s.auth.RequirePropertyAccess(r.Context(), actor, propertyID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req floorplan.CreateFloorInput
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	floor, err := s.floorplan.CreateFloor(r.Context(), propertyID, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusCreated, floor)
}

func (s *Server) createRoom(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	propertyID := pathID(r, "propertyId")
	if err := s.auth.RequirePropertyAccess(r.Context(), actor, propertyID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req property.CreateRoomInput
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	room, err := s.properties.CreateRoom(r.Context(), propertyID, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusCreated, room)
}

func (s *Server) getAdminLayout(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	floorID := pathID(r, "floorId")
	if err := s.requireFloorAccess(r.Context(), actor, floorID); err != nil {
		s.fail(w, r, err)
		return
	}
	layout, err := s.floorplan.GetAdminLayout(r.Context(), floorID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, layout)
}

func (s *Server) saveLayout(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	floorID := pathID(r, "floorId")
	if err := s.requireFloorAccess(r.Context(), actor, floorID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req floorplan.SaveLayoutInput
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	layout, err := s.floorplan.SaveLayout(r.Context(), floorID, actor.User.ID, req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, layout)
}

type publishLayoutRequest struct {
	Version int `json:"version"`
}

func (s *Server) publishLayout(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	floorID := pathID(r, "floorId")
	if err := s.requireFloorAccess(r.Context(), actor, floorID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req publishLayoutRequest
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	layout, err := s.floorplan.PublishLayout(r.Context(), floorID, actor.User.ID, req.Version)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, layout)
}

func (s *Server) getRoomDetail(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	roomID := pathID(r, "roomId")
	if err := s.requireRoomAccess(r.Context(), actor, roomID); err != nil {
		s.fail(w, r, err)
		return
	}
	detail, err := s.workflow.GetRoomDetail(r.Context(), roomID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, detail)
}

func (s *Server) updateRoom(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	roomID := pathID(r, "roomId")
	if err := s.requireRoomAccess(r.Context(), actor, roomID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req property.RoomUpdate
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.properties.UpdateRoom(r.Context(), roomID, req); err != nil {
		s.fail(w, r, err)
		return
	}
	detail, err := s.workflow.GetRoomDetail(r.Context(), roomID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, detail)
}

func (s *Server) addTenant(w http.ResponseWriter, r *http.Request) {
	s.addTenantOrReservation(w, r, false)
}

func (s *Server) addReservation(w http.ResponseWriter, r *http.Request) {
	s.addTenantOrReservation(w, r, true)
}

func (s *Server) addTenantOrReservation(w http.ResponseWriter, r *http.Request, pending bool) {
	actor, _ := actorFrom(r)
	roomID := pathID(r, "roomId")
	if err := s.requireRoomAccess(r.Context(), actor, roomID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req leasing.TenantInput
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	lease, err := s.leasing.AddTenantOrReservation(r.Context(), roomID, req, pending)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusCreated, lease)
}

func (s *Server) approveLease(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	leaseID := pathID(r, "leaseId")
	if err := s.requireLeaseAccess(r.Context(), actor, leaseID); err != nil {
		s.fail(w, r, err)
		return
	}
	lease, err := s.leasing.ApproveReservation(r.Context(), leaseID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, lease)
}

func (s *Server) checkInLease(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	leaseID := pathID(r, "leaseId")
	if err := s.requireLeaseAccess(r.Context(), actor, leaseID); err != nil {
		s.fail(w, r, err)
		return
	}
	lease, err := s.leasing.CheckIn(r.Context(), leaseID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, lease)
}

func (s *Server) checkOutLease(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	leaseID := pathID(r, "leaseId")
	if err := s.requireLeaseAccess(r.Context(), actor, leaseID); err != nil {
		s.fail(w, r, err)
		return
	}
	lease, err := s.leasing.CheckOut(r.Context(), leaseID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, lease)
}

func (s *Server) cancelLease(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	leaseID := pathID(r, "leaseId")
	if err := s.requireLeaseAccess(r.Context(), actor, leaseID); err != nil {
		s.fail(w, r, err)
		return
	}
	lease, err := s.leasing.CancelReservation(r.Context(), leaseID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, lease)
}

type maintenanceRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

func (s *Server) createMaintenance(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	roomID := pathID(r, "roomId")
	if err := s.requireRoomAccess(r.Context(), actor, roomID); err != nil {
		s.fail(w, r, err)
		return
	}
	var req maintenanceRequest
	if err := platform.DecodeJSON(w, r, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	record, err := s.maintenance.Create(r.Context(), roomID, actor.User.ID, req.Title, req.Description)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusCreated, record)
}

func (s *Server) resolveMaintenance(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFrom(r)
	maintenanceID := pathID(r, "maintenanceId")
	if err := s.requireMaintenanceAccess(r.Context(), actor, maintenanceID); err != nil {
		s.fail(w, r, err)
		return
	}
	record, err := s.maintenance.Resolve(r.Context(), maintenanceID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, record)
}
