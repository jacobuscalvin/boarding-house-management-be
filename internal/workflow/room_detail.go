// Package workflow composes data owned by separate modules into use-case
// payloads. It never stores duplicate copies of rooms, leases, or invoices.
package workflow

import (
	"context"

	"bhm-be-go/internal/billing"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/maintenance"
	"bhm-be-go/internal/property"
)

type PreviousTenant struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
}

type RoomHistory struct {
	PreviousTenants []PreviousTenant      `json:"previousTenants"`
	PreviousLeases  []leasing.LeaseDetail `json:"previousLeases"`
	Maintenance     []maintenance.Record  `json:"maintenance"`
}

type RoomDetail struct {
	Room                property.RoomAdminInfo `json:"room"`
	CurrentLease        *leasing.LeaseDetail   `json:"currentLease"`
	UpcomingLease       *leasing.LeaseDetail   `json:"upcomingLease"`
	PendingReservations []leasing.LeaseDetail  `json:"pendingReservations"`
	Finance             billing.Finance        `json:"finance"`
	History             RoomHistory            `json:"history"`
}

type Service struct {
	rooms       *property.Service
	leasing     *leasing.Service
	billing     *billing.Service
	maintenance *maintenance.Service
}

func NewService(rooms *property.Service, leases *leasing.Service, invoices *billing.Service, maintenanceRecords *maintenance.Service) *Service {
	return &Service{rooms: rooms, leasing: leases, billing: invoices, maintenance: maintenanceRecords}
}

func (s *Service) GetRoomDetail(ctx context.Context, roomID string) (RoomDetail, error) {
	room, err := s.rooms.GetRoomAdminInfo(ctx, roomID)
	if err != nil {
		return RoomDetail{}, err
	}
	current, err := s.leasing.GetLeaseForRoomAndStatus(ctx, roomID, "ACTIVE")
	if err != nil {
		return RoomDetail{}, err
	}
	upcoming, err := s.leasing.GetLeaseForRoomAndStatus(ctx, roomID, "UPCOMING")
	if err != nil {
		return RoomDetail{}, err
	}
	pending, err := s.leasing.ListPendingForRoom(ctx, roomID)
	if err != nil {
		return RoomDetail{}, err
	}
	historyLeases, err := s.leasing.ListHistoryForRoom(ctx, roomID)
	if err != nil {
		return RoomDetail{}, err
	}
	maintenanceRecords, err := s.maintenance.ListByRoom(ctx, roomID)
	if err != nil {
		return RoomDetail{}, err
	}
	finance := billing.Finance{PaymentHistory: []billing.Payment{}}
	if current != nil {
		finance, err = s.billing.GetFinanceForLease(ctx, current.ID)
		if err != nil {
			return RoomDetail{}, err
		}
	}
	previousTenants := []PreviousTenant{}
	seen := map[string]bool{}
	for _, lease := range historyLeases {
		if !seen[lease.Resident.ID] {
			seen[lease.Resident.ID] = true
			previousTenants = append(previousTenants, PreviousTenant{ID: lease.Resident.ID, FullName: lease.Resident.FullName})
		}
	}
	return RoomDetail{
		Room:                room,
		CurrentLease:        current,
		UpcomingLease:       upcoming,
		PendingReservations: pending,
		Finance:             finance,
		History: RoomHistory{
			PreviousTenants: previousTenants,
			PreviousLeases:  historyLeases,
			Maintenance:     maintenanceRecords,
		},
	}, nil
}
