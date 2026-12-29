package httpapi

import (
	"net/http"

	"bhm-be-go/internal/platform"
)

func (s *Server) publicProperties(w http.ResponseWriter, r *http.Request) {
	items, err := s.properties.ListPublicProperties(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, items)
}

func (s *Server) publicFloors(w http.ResponseWriter, r *http.Request) {
	propertyID := pathID(r, "propertyId")
	floors, err := s.floorplan.ListPublicFloors(r.Context(), propertyID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, floors)
}

func (s *Server) publicLayout(w http.ResponseWriter, r *http.Request) {
	floorID := pathID(r, "floorId")
	layout, err := s.floorplan.GetPublicLayout(r.Context(), floorID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, layout)
}

func (s *Server) publicRoom(w http.ResponseWriter, r *http.Request) {
	roomID := pathID(r, "roomId")
	room, err := s.floorplan.GetPublicRoom(r.Context(), roomID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	platform.WriteData(w, http.StatusOK, room)
}
