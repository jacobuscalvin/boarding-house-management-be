package leasing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"bhm-be-go/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Resident struct {
	ID                    string  `json:"id"`
	FullName              string  `json:"fullName"`
	Phone                 string  `json:"phone"`
	Email                 *string `json:"email"`
	EmergencyContactName  *string `json:"emergencyContactName"`
	EmergencyContactPhone *string `json:"emergencyContactPhone"`
	ProfileNotes          string  `json:"profileNotes"`
}

type LeaseDetail struct {
	ID          string   `json:"id"`
	PropertyID  string   `json:"propertyId"`
	RoomID      string   `json:"roomId"`
	Status      string   `json:"status"`
	StartDate   string   `json:"startDate"`
	EndDate     *string  `json:"endDate"`
	MonthlyRent int64    `json:"monthlyRent"`
	Resident    Resident `json:"resident"`
}

type LeaseRecord struct {
	ID         string
	PropertyID string
	RoomID     string
	Status     string
}

type TenantInput struct {
	FullName              string  `json:"fullName"`
	Phone                 string  `json:"phone"`
	Email                 *string `json:"email"`
	EmergencyContactName  *string `json:"emergencyContactName"`
	EmergencyContactPhone *string `json:"emergencyContactPhone"`
	ProfileNotes          *string `json:"profileNotes"`
	StartDate             string  `json:"startDate"`
	EndDate               *string `json:"endDate"`
	MonthlyRent           *int64  `json:"monthlyRent"`
}

// InvoiceIssuer is the narrow port through which Leasing asks Billing to issue
// the first rent invoice inside the check-in transaction. Billing does not
// import Leasing, so this keeps the module dependency without a cycle.
type InvoiceIssuer interface {
	CreateRentInvoice(ctx context.Context, tx pgx.Tx, propertyID, leaseID string, monthlyRent int64, periodStart string) error
}

type Service struct {
	pool   *pgxpool.Pool
	issuer InvoiceIssuer
	loc    *time.Location
}

func NewService(pool *pgxpool.Pool, issuer InvoiceIssuer, loc *time.Location) *Service {
	return &Service{pool: pool, issuer: issuer, loc: loc}
}

func (s *Service) today() string {
	return time.Now().In(s.loc).Format("2006-01-02")
}

func (s *Service) GetLeaseRecord(ctx context.Context, leaseID string) (LeaseRecord, error) {
	var r LeaseRecord
	err := s.pool.QueryRow(ctx, `SELECT id, property_id, room_id, status FROM leases WHERE id = $1`, leaseID).
		Scan(&r.ID, &r.PropertyID, &r.RoomID, &r.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeaseRecord{}, platform.NotFound("Lease not found.")
	}
	return r, err
}

const leaseDetailSelect = `
	SELECT l.id, l.property_id, l.room_id, l.status,
	       to_char(l.start_date, 'YYYY-MM-DD'),
	       CASE WHEN l.end_date IS NULL THEN NULL ELSE to_char(l.end_date, 'YYYY-MM-DD') END,
	       l.monthly_rent,
	       r.id, r.full_name, r.phone, r.email, r.emergency_contact_name,
	       r.emergency_contact_phone, r.profile_notes
	FROM leases l
	JOIN residents r ON r.id = l.resident_id`

func scanLeaseDetail(scanner interface{ Scan(...any) error }) (LeaseDetail, error) {
	var (
		d       LeaseDetail
		endDate sql.NullString
		email   sql.NullString
		ecName  sql.NullString
		ecPhone sql.NullString
	)
	err := scanner.Scan(
		&d.ID, &d.PropertyID, &d.RoomID, &d.Status, &d.StartDate, &endDate, &d.MonthlyRent,
		&d.Resident.ID, &d.Resident.FullName, &d.Resident.Phone, &email,
		&ecName, &ecPhone, &d.Resident.ProfileNotes,
	)
	if err != nil {
		return LeaseDetail{}, err
	}
	if endDate.Valid {
		v := endDate.String
		d.EndDate = &v
	}
	d.Resident.Email = nullableString(email)
	d.Resident.EmergencyContactName = nullableString(ecName)
	d.Resident.EmergencyContactPhone = nullableString(ecPhone)
	return d, nil
}

func nullableString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func (s *Service) getLeaseDetailTx(ctx context.Context, tx pgx.Tx, leaseID string) (LeaseDetail, error) {
	return scanLeaseDetail(tx.QueryRow(ctx, leaseDetailSelect+` WHERE l.id = $1`, leaseID))
}

func (s *Service) GetLeaseDetail(ctx context.Context, leaseID string) (LeaseDetail, error) {
	d, err := scanLeaseDetail(s.pool.QueryRow(ctx, leaseDetailSelect+` WHERE l.id = $1`, leaseID))
	if errors.Is(err, pgx.ErrNoRows) {
		return LeaseDetail{}, platform.NotFound("Lease not found.")
	}
	return d, err
}

func (s *Service) GetLeaseForRoomAndStatus(ctx context.Context, roomID, status string) (*LeaseDetail, error) {
	d, err := scanLeaseDetail(s.pool.QueryRow(ctx, leaseDetailSelect+`
		WHERE l.room_id = $1 AND l.status = $2
		ORDER BY l.created_at DESC LIMIT 1`, roomID, status))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func (s *Service) ListPendingForRoom(ctx context.Context, roomID string) ([]LeaseDetail, error) {
	return s.listDetails(ctx, leaseDetailSelect+`
		WHERE l.room_id = $1 AND l.status = 'PENDING'
		ORDER BY l.start_date, l.created_at`, roomID)
}

func (s *Service) ListHistoryForRoom(ctx context.Context, roomID string) ([]LeaseDetail, error) {
	return s.listDetails(ctx, leaseDetailSelect+`
		WHERE l.room_id = $1 AND l.status = 'ENDED'
		ORDER BY l.checked_out_at DESC NULLS LAST, l.start_date DESC`, roomID)
}

func (s *Service) listDetails(ctx context.Context, query string, args ...any) ([]LeaseDetail, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []LeaseDetail{}
	for rows.Next() {
		d, err := scanLeaseDetail(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}

func (s *Service) AddTenantOrReservation(ctx context.Context, roomID string, input TenantInput, pending bool) (LeaseDetail, error) {
	normalized, fields := validateTenantInput(input, s.today())
	if len(fields) > 0 {
		return LeaseDetail{}, platform.ValidationError(fields)
	}
	startDate, _ := time.Parse("2006-01-02", normalized.StartDate)
	var endDate *string
	if normalized.EndDate != nil {
		if parsed, _ := time.Parse("2006-01-02", *normalized.EndDate); !parsed.After(startDate) {
			fields["endDate"] = "End date must be after start date."
		} else {
			endDate = normalized.EndDate
		}
	}
	if len(fields) > 0 {
		return LeaseDetail{}, platform.ValidationError(fields)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		propertyID string
		roomStatus string
		roomRent   int64
	)
	err = tx.QueryRow(ctx, `
		SELECT property_id, status, monthly_rent FROM rooms WHERE id = $1 FOR UPDATE`, roomID,
	).Scan(&propertyID, &roomStatus, &roomRent)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeaseDetail{}, platform.NotFound("Room not found.")
	}
	if err != nil {
		return LeaseDetail{}, err
	}
	if roomStatus != "ACTIVE" {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "The room is inactive.")
	}
	var blocking bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM leases WHERE room_id = $1 AND status IN ('ACTIVE', 'UPCOMING')
		)`, roomID).Scan(&blocking); err != nil {
		return LeaseDetail{}, err
	}
	if blocking {
		return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room already has an active or reserved lease.")
	}
	if !pending {
		var maintenance bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM maintenance_records
				WHERE room_id = $1 AND status IN ('OPEN', 'IN_PROGRESS')
			)`, roomID).Scan(&maintenance); err != nil {
			return LeaseDetail{}, err
		}
		if maintenance {
			return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room has open maintenance work.")
		}
	}
	monthlyRent := roomRent
	if normalized.MonthlyRent != nil {
		monthlyRent = *normalized.MonthlyRent
	}
	profileNotes := ""
	if normalized.ProfileNotes != nil {
		profileNotes = *normalized.ProfileNotes
	}
	var residentID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO residents
			(property_id, full_name, phone, email, emergency_contact_name, emergency_contact_phone, profile_notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		propertyID, normalized.FullName, normalized.Phone, normalized.Email,
		normalized.EmergencyContactName, normalized.EmergencyContactPhone, profileNotes,
	).Scan(&residentID); err != nil {
		return LeaseDetail{}, err
	}
	status := "UPCOMING"
	var approvedClause string
	if pending {
		status = "PENDING"
		approvedClause = "NULL"
	} else {
		approvedClause = "now()"
	}
	var leaseID string
	err = tx.QueryRow(ctx, fmt.Sprintf(`
		INSERT INTO leases
			(property_id, room_id, resident_id, status, start_date, end_date, monthly_rent, approved_at)
		VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, %s)
		RETURNING id`, approvedClause),
		propertyID, roomID, residentID, status, normalized.StartDate, endDate, monthlyRent,
	).Scan(&leaseID)
	if err != nil {
		if isUniqueViolation(err) {
			return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room already has an active or reserved lease.")
		}
		return LeaseDetail{}, err
	}
	detail, err := s.getLeaseDetailTx(ctx, tx, leaseID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LeaseDetail{}, err
	}
	return detail, nil
}

func validateTenantInput(input TenantInput, today string) (TenantInput, map[string]string) {
	fields := map[string]string{}
	input.FullName = strings.TrimSpace(input.FullName)
	input.Phone = strings.TrimSpace(input.Phone)
	input.StartDate = strings.TrimSpace(input.StartDate)
	input.Email = trimOptional(input.Email)
	input.EmergencyContactName = trimOptional(input.EmergencyContactName)
	input.EmergencyContactPhone = trimOptional(input.EmergencyContactPhone)
	input.ProfileNotes = trimOptional(input.ProfileNotes)
	input.EndDate = trimOptional(input.EndDate)
	if input.FullName == "" || len(input.FullName) > 120 {
		fields["fullName"] = "Full name is required and must be at most 120 characters."
	}
	if input.Phone == "" || len(input.Phone) > 30 {
		fields["phone"] = "A contact phone is required and must be at most 30 characters."
	}
	if input.Email != nil {
		if _, err := mail.ParseAddress(*input.Email); err != nil || len(*input.Email) > 254 {
			fields["email"] = "Enter a valid email address."
		}
	}
	if input.ProfileNotes != nil && len(*input.ProfileNotes) > 2000 {
		fields["profileNotes"] = "Profile notes must be at most 2000 characters."
	}
	if _, err := time.Parse("2006-01-02", input.StartDate); err != nil {
		fields["startDate"] = "Start date must be YYYY-MM-DD."
	} else if input.StartDate < today {
		fields["startDate"] = "Start date cannot be in the past."
	}
	if input.EndDate != nil {
		if _, err := time.Parse("2006-01-02", *input.EndDate); err != nil {
			fields["endDate"] = "End date must be YYYY-MM-DD."
		}
	}
	if input.MonthlyRent != nil && (*input.MonthlyRent <= 0 || *input.MonthlyRent > 1_000_000_000_000) {
		fields["monthlyRent"] = "Monthly rent must be a positive whole IDR amount."
	}
	return input, fields
}

func trimOptional(value *string) *string {
	if value == nil {
		return nil
	}
	v := strings.TrimSpace(*value)
	if v == "" {
		return nil
	}
	return &v
}

type actionLease struct {
	ID          string
	PropertyID  string
	RoomID      string
	Status      string
	RoomStatus  string
	StartDate   string
	EndDate     sql.NullString
	MonthlyRent int64
}

func (s *Service) lockLeaseAndRoom(ctx context.Context, tx pgx.Tx, leaseID string) (actionLease, error) {
	var (
		row        actionLease
		roomID     string
		propertyID string
	)
	err := tx.QueryRow(ctx, `SELECT room_id, property_id FROM leases WHERE id = $1`, leaseID).Scan(&roomID, &propertyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return actionLease{}, platform.NotFound("Lease not found.")
	}
	if err != nil {
		return actionLease{}, err
	}
	// Consistent order: room first, then lease. All room-bound lease commands
	// follow this order to avoid a lease/room lock cycle.
	var roomStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM rooms WHERE id = $1 FOR UPDATE`, roomID).Scan(&roomStatus); err != nil {
		return actionLease{}, err
	}
	err = tx.QueryRow(ctx, `
		SELECT id, property_id, room_id, status, to_char(start_date, 'YYYY-MM-DD'),
		       CASE WHEN end_date IS NULL THEN NULL ELSE to_char(end_date, 'YYYY-MM-DD') END,
		       monthly_rent
		FROM leases WHERE id = $1 FOR UPDATE`, leaseID,
	).Scan(&row.ID, &row.PropertyID, &row.RoomID, &row.Status, &row.StartDate, &row.EndDate, &row.MonthlyRent)
	if err != nil {
		return actionLease{}, err
	}
	row.RoomStatus = roomStatus
	return row, nil
}

func (s *Service) ApproveReservation(ctx context.Context, leaseID string) (LeaseDetail, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row, err := s.lockLeaseAndRoom(ctx, tx, leaseID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if row.Status != "PENDING" {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "Only a pending reservation can be approved.")
	}
	if row.RoomStatus != "ACTIVE" {
		return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room is inactive.")
	}
	if row.EndDate.Valid && row.EndDate.String <= s.today() {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "The reservation's end date has passed.")
	}
	var blocking bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM leases
			WHERE room_id = $1 AND id <> $2 AND status IN ('ACTIVE', 'UPCOMING')
		) OR EXISTS (
			SELECT 1 FROM maintenance_records
			WHERE room_id = $1 AND status IN ('OPEN', 'IN_PROGRESS')
		)`, row.RoomID, row.ID).Scan(&blocking); err != nil {
		return LeaseDetail{}, err
	}
	if blocking {
		return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room is occupied, reserved, or under maintenance.")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE leases SET status = 'UPCOMING', approved_at = now(), updated_at = now()
		WHERE id = $1`, row.ID); err != nil {
		if isUniqueViolation(err) {
			return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room already has a reserved lease.")
		}
		return LeaseDetail{}, err
	}
	detail, err := s.getLeaseDetailTx(ctx, tx, row.ID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LeaseDetail{}, err
	}
	return detail, nil
}

func (s *Service) CheckIn(ctx context.Context, leaseID string) (LeaseDetail, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row, err := s.lockLeaseAndRoom(ctx, tx, leaseID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if row.Status != "UPCOMING" {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "Only an approved reservation can be checked in.")
	}
	if row.RoomStatus != "ACTIVE" {
		return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room is inactive.")
	}
	today := s.today()
	if row.StartDate > today {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "Check-in is not allowed before the reservation start date.")
	}
	if row.EndDate.Valid && row.EndDate.String <= today {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "The reservation has already ended.")
	}
	var blocking bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM leases WHERE room_id = $1 AND id <> $2 AND status = 'ACTIVE'
		) OR EXISTS (
			SELECT 1 FROM maintenance_records
			WHERE room_id = $1 AND status IN ('OPEN', 'IN_PROGRESS')
		)`, row.RoomID, row.ID).Scan(&blocking); err != nil {
		return LeaseDetail{}, err
	}
	if blocking {
		return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room is occupied or under maintenance.")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE leases SET status = 'ACTIVE', checked_in_at = now(), updated_at = now()
		WHERE id = $1`, row.ID); err != nil {
		if isUniqueViolation(err) {
			return LeaseDetail{}, platform.Conflict("ROOM_UNAVAILABLE", "The room already has an active lease.")
		}
		return LeaseDetail{}, err
	}
	if s.issuer != nil {
		if err := s.issuer.CreateRentInvoice(ctx, tx, row.PropertyID, row.ID, row.MonthlyRent, row.StartDate); err != nil {
			return LeaseDetail{}, err
		}
	}
	detail, err := s.getLeaseDetailTx(ctx, tx, row.ID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LeaseDetail{}, err
	}
	return detail, nil
}

func (s *Service) CheckOut(ctx context.Context, leaseID string) (LeaseDetail, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row, err := s.lockLeaseAndRoom(ctx, tx, leaseID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if row.Status != "ACTIVE" {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "Only an active lease can be checked out.")
	}
	today := s.today()
	if _, err := tx.Exec(ctx, `
		UPDATE leases
		SET status = 'ENDED', checked_out_at = now(), end_date = $2::date, updated_at = now()
		WHERE id = $1`, row.ID, today); err != nil {
		return LeaseDetail{}, err
	}
	detail, err := s.getLeaseDetailTx(ctx, tx, row.ID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LeaseDetail{}, err
	}
	return detail, nil
}

// CancelReservation cancels a reservation that has not been checked in. It is
// intentionally separate from checkout: an ACTIVE lease must be checked out so
// its occupancy history and billing remain truthful.
func (s *Service) CancelReservation(ctx context.Context, leaseID string) (LeaseDetail, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LeaseDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row, err := s.lockLeaseAndRoom(ctx, tx, leaseID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if row.Status != "PENDING" && row.Status != "UPCOMING" {
		return LeaseDetail{}, platform.Conflict("INVALID_STATE", "Only a pending or reserved lease can be canceled.")
	}
	if _, err := tx.Exec(ctx, `
		UPDATE leases SET status = 'CANCELED', updated_at = now()
		WHERE id = $1`, row.ID); err != nil {
		return LeaseDetail{}, err
	}
	detail, err := s.getLeaseDetailTx(ctx, tx, row.ID)
	if err != nil {
		return LeaseDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LeaseDetail{}, err
	}
	return detail, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
