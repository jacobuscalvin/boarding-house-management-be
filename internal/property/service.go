package property

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"bhm-be-go/internal/platform"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Property struct {
	ID           string `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	AddressLine1 string `json:"addressLine1"`
	City         string `json:"city"`
	IsPublic     bool   `json:"isPublic"`
}

type PublicProperty struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	AddressLine1 string `json:"addressLine1"`
	City         string `json:"city"`
}

type RoomSummary struct {
	ID              string   `json:"id"`
	PropertyID      string   `json:"propertyId"`
	FloorID         string   `json:"floorId"`
	RoomNumber      string   `json:"roomNumber"`
	RoomType        string   `json:"roomType"`
	MonthlyRent     int64    `json:"monthlyRent"`
	Facilities      []string `json:"facilities"`
	Images          []string `json:"images"`
	Status          string   `json:"status"`
	IsAvailable     bool     `json:"isAvailable"`
	LifecycleStatus string   `json:"-"`
}

type RoomAdminInfo struct {
	RoomSummary
	PropertyName    string `json:"propertyName"`
	FloorName       string `json:"floorName"`
	Notes           string `json:"notes"`
	LifecycleStatus string `json:"lifecycleStatus"`
}

type RoomUpdate struct {
	RoomNumber  *string   `json:"roomNumber"`
	RoomType    *string   `json:"roomType"`
	MonthlyRent *int64    `json:"monthlyRent"`
	Facilities  *[]string `json:"facilities"`
	Images      *[]string `json:"images"`
	Notes       *string   `json:"notes"`
	Status      *string   `json:"status"`
}

type CreateRoomInput struct {
	FloorID     string   `json:"floorId"`
	RoomNumber  string   `json:"roomNumber"`
	RoomType    string   `json:"roomType"`
	MonthlyRent int64    `json:"monthlyRent"`
	Facilities  []string `json:"facilities"`
	Images      []string `json:"images"`
	Notes       string   `json:"notes"`
}

type PropertyUpdate struct {
	Name         *string `json:"name"`
	AddressLine1 *string `json:"addressLine1"`
	City         *string `json:"city"`
	IsPublic     *bool   `json:"isPublic"`
}

type Service struct {
	pool *pgxpool.Pool
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

var propertyCodePattern = regexp.MustCompile(`^[A-Z0-9]{2,12}$`)

func (s *Service) ListProperties(ctx context.Context, actorID string, isAdmin bool) ([]Property, error) {
	query := `
		SELECT p.id, p.code, p.name, p.address_line1, p.city, p.is_public
		FROM properties p`
	args := []any{}
	if !isAdmin {
		query += `
			JOIN property_assignments pa ON pa.property_id = p.id AND pa.user_id = $1`
		args = append(args, actorID)
	}
	query += ` ORDER BY p.name, p.id`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	properties := []Property{}
	for rows.Next() {
		var p Property
		if err := rows.Scan(&p.ID, &p.Code, &p.Name, &p.AddressLine1, &p.City, &p.IsPublic); err != nil {
			return nil, err
		}
		properties = append(properties, p)
	}
	return properties, rows.Err()
}

func (s *Service) ListPublicProperties(ctx context.Context) ([]PublicProperty, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, p.name, p.address_line1, p.city
		FROM properties p
		WHERE p.is_public
		  AND EXISTS (
			SELECT 1
			FROM floors f
			JOIN floor_layout_versions v ON v.floor_id = f.id AND v.published_at IS NOT NULL
			WHERE f.property_id = p.id AND f.status = 'ACTIVE'
		  )
		ORDER BY p.name, p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []PublicProperty{}
	for rows.Next() {
		var p PublicProperty
		if err := rows.Scan(&p.ID, &p.Name, &p.AddressLine1, &p.City); err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s *Service) GetProperty(ctx context.Context, id string) (Property, error) {
	var p Property
	err := s.pool.QueryRow(ctx, `
		SELECT id, code, name, address_line1, city, is_public
		FROM properties WHERE id = $1`, id,
	).Scan(&p.ID, &p.Code, &p.Name, &p.AddressLine1, &p.City, &p.IsPublic)
	if errors.Is(err, pgx.ErrNoRows) {
		return Property{}, platform.NotFound("Property not found.")
	}
	return p, err
}

func (s *Service) CreateProperty(ctx context.Context, actorID string, p Property) (Property, error) {
	if err := validateProperty(&p); err != nil {
		return Property{}, err
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO properties (code, name, address_line1, city, is_public)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, code, name, address_line1, city, is_public`,
		p.Code, p.Name, p.AddressLine1, p.City, p.IsPublic,
	).Scan(&p.ID, &p.Code, &p.Name, &p.AddressLine1, &p.City, &p.IsPublic)
	if err != nil {
		if isUniqueViolation(err) {
			return Property{}, platform.Conflict("RESOURCE_CONFLICT", "A property with this code already exists.")
		}
		return Property{}, err
	}
	return p, nil
}

func (s *Service) UpdateProperty(ctx context.Context, id string, update PropertyUpdate) (Property, error) {
	current, err := s.GetProperty(ctx, id)
	if err != nil {
		return Property{}, err
	}
	if update.Name != nil {
		current.Name = strings.TrimSpace(*update.Name)
	}
	if update.AddressLine1 != nil {
		current.AddressLine1 = strings.TrimSpace(*update.AddressLine1)
	}
	if update.City != nil {
		current.City = strings.TrimSpace(*update.City)
	}
	if update.IsPublic != nil {
		current.IsPublic = *update.IsPublic
	}
	if err := validateProperty(&current); err != nil {
		return Property{}, err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE properties
		SET name = $2, address_line1 = $3, city = $4, is_public = $5, updated_at = now()
		WHERE id = $1`, id, current.Name, current.AddressLine1, current.City, current.IsPublic)
	return current, err
}

func validateProperty(p *Property) error {
	fields := map[string]string{}
	p.Code = strings.ToUpper(strings.TrimSpace(p.Code))
	p.Name = strings.TrimSpace(p.Name)
	p.AddressLine1 = strings.TrimSpace(p.AddressLine1)
	p.City = strings.TrimSpace(p.City)
	if !propertyCodePattern.MatchString(p.Code) {
		fields["code"] = "Use 2–12 uppercase letters or digits."
	}
	if p.Name == "" || len(p.Name) > 120 {
		fields["name"] = "Name is required and must be at most 120 characters."
	}
	if len(fields) > 0 {
		return platform.ValidationError(fields)
	}
	return nil
}

const roomSummarySelect = `
	SELECT r.id, r.property_id, r.floor_id, r.room_number, r.room_type, r.monthly_rent,
	       r.facilities, r.images, r.status, s.status
	FROM rooms r
	JOIN room_current_status s ON s.room_id = r.id`

func scanRoomSummary(scanner interface{ Scan(...any) error }) (RoomSummary, error) {
	var (
		room       RoomSummary
		facilities []byte
		images     []byte
	)
	err := scanner.Scan(
		&room.ID, &room.PropertyID, &room.FloorID, &room.RoomNumber, &room.RoomType,
		&room.MonthlyRent, &facilities, &images, &room.LifecycleStatus, &room.Status,
	)
	if err != nil {
		return RoomSummary{}, err
	}
	room.Facilities = decodeStrings(facilities)
	room.Images = decodeStrings(images)
	room.IsAvailable = room.Status == "AVAILABLE"
	return room, nil
}

func decodeStrings(raw []byte) []string {
	items := []string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &items)
	}
	if items == nil {
		items = []string{}
	}
	return items
}

func (s *Service) ListRoomSummariesByFloor(ctx context.Context, floorID string) ([]RoomSummary, error) {
	rows, err := s.pool.Query(ctx, roomSummarySelect+` WHERE r.floor_id = $1 ORDER BY r.room_number, r.id`, floorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rooms := []RoomSummary{}
	for rows.Next() {
		room, err := scanRoomSummary(rows)
		if err != nil {
			return nil, err
		}
		rooms = append(rooms, room)
	}
	return rooms, rows.Err()
}

func (s *Service) GetRoomSummary(ctx context.Context, roomID string) (RoomSummary, error) {
	room, err := scanRoomSummary(s.pool.QueryRow(ctx, roomSummarySelect+` WHERE r.id = $1`, roomID))
	if errors.Is(err, pgx.ErrNoRows) {
		return RoomSummary{}, platform.NotFound("Room not found.")
	}
	return room, err
}

func (s *Service) RoomPropertyID(ctx context.Context, roomID string) (string, error) {
	var propertyID string
	err := s.pool.QueryRow(ctx, `SELECT property_id FROM rooms WHERE id = $1`, roomID).Scan(&propertyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", platform.NotFound("Room not found.")
	}
	return propertyID, err
}

func (s *Service) GetRoomAdminInfo(ctx context.Context, roomID string) (RoomAdminInfo, error) {
	var (
		info       RoomAdminInfo
		facilities []byte
		images     []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT r.id, r.property_id, r.floor_id, r.room_number, r.room_type, r.monthly_rent,
		       r.facilities, r.images, r.status, cs.status, r.notes, p.name, f.name
		FROM rooms r
		JOIN room_current_status cs ON cs.room_id = r.id
		JOIN properties p ON p.id = r.property_id
		JOIN floors f ON f.id = r.floor_id
		WHERE r.id = $1`, roomID,
	).Scan(
		&info.ID, &info.PropertyID, &info.FloorID, &info.RoomNumber, &info.RoomType,
		&info.MonthlyRent, &facilities, &images, &info.LifecycleStatus, &info.Status,
		&info.Notes, &info.PropertyName, &info.FloorName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return RoomAdminInfo{}, platform.NotFound("Room not found.")
	}
	if err != nil {
		return RoomAdminInfo{}, err
	}
	info.Facilities = decodeStrings(facilities)
	info.Images = decodeStrings(images)
	info.IsAvailable = info.Status == "AVAILABLE"
	return info, nil
}

// ListRoomsByProperty returns every room for the property across floors. It is
// used by the authenticated inventory screen and never by a public handler.
func (s *Service) ListRoomsByProperty(ctx context.Context, propertyID string) ([]RoomAdminInfo, error) {
	if _, err := s.GetProperty(ctx, propertyID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.property_id, r.floor_id, r.room_number, r.room_type, r.monthly_rent,
		       r.facilities, r.images, r.status, cs.status, r.notes, p.name, f.name
		FROM rooms r
		JOIN room_current_status cs ON cs.room_id = r.id
		JOIN properties p ON p.id = r.property_id
		JOIN floors f ON f.id = r.floor_id
		WHERE r.property_id = $1
		ORDER BY f.display_order, f.name, r.room_number, r.id`, propertyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rooms := []RoomAdminInfo{}
	for rows.Next() {
		var (
			info       RoomAdminInfo
			facilities []byte
			images     []byte
		)
		if err := rows.Scan(
			&info.ID, &info.PropertyID, &info.FloorID, &info.RoomNumber, &info.RoomType,
			&info.MonthlyRent, &facilities, &images, &info.LifecycleStatus, &info.Status,
			&info.Notes, &info.PropertyName, &info.FloorName,
		); err != nil {
			return nil, err
		}
		info.Facilities = decodeStrings(facilities)
		info.Images = decodeStrings(images)
		info.IsAvailable = info.Status == "AVAILABLE"
		rooms = append(rooms, info)
	}
	return rooms, rows.Err()
}

func (s *Service) UpdateRoom(ctx context.Context, roomID string, update RoomUpdate) (RoomAdminInfo, error) {
	current, err := s.GetRoomAdminInfo(ctx, roomID)
	if err != nil {
		return RoomAdminInfo{}, err
	}
	fields := map[string]string{}
	if update.RoomNumber != nil {
		current.RoomNumber = strings.TrimSpace(*update.RoomNumber)
		if current.RoomNumber == "" || len(current.RoomNumber) > 20 {
			fields["roomNumber"] = "Room number is required and must be at most 20 characters."
		}
	}
	if update.RoomType != nil {
		current.RoomType = strings.TrimSpace(*update.RoomType)
		if current.RoomType == "" || len(current.RoomType) > 60 {
			fields["roomType"] = "Room type is required and must be at most 60 characters."
		}
	}
	if update.MonthlyRent != nil {
		current.MonthlyRent = *update.MonthlyRent
		if current.MonthlyRent <= 0 || current.MonthlyRent > 1_000_000_000_000 {
			fields["monthlyRent"] = "Monthly rent must be a positive whole IDR amount."
		}
	}
	if update.Facilities != nil {
		cleaned, tooLong := cleanStringList(*update.Facilities, 30)
		current.Facilities = cleaned
		if len(current.Facilities) > 30 {
			fields["facilities"] = "At most 30 facilities are allowed."
		}
		if tooLong {
			fields["facilities"] = "Each facility must be at most 30 characters."
		}
	}
	if update.Images != nil {
		cleaned, tooLong := cleanStringList(*update.Images, 500)
		current.Images = cleaned
		if len(current.Images) > 20 {
			fields["images"] = "At most 20 images are allowed."
		}
		if tooLong {
			fields["images"] = "Each image URL must be at most 500 characters."
		}
	}
	if update.Notes != nil {
		current.Notes = strings.TrimSpace(*update.Notes)
		if len(current.Notes) > 2000 {
			fields["notes"] = "Notes must be at most 2000 characters."
		}
	}
	if update.Status != nil {
		if *update.Status != "ACTIVE" && *update.Status != "INACTIVE" {
			fields["status"] = "Status must be ACTIVE or INACTIVE."
		} else if *update.Status == "INACTIVE" {
			var blocking bool
			if err := s.pool.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM leases
					WHERE room_id = $1 AND status IN ('ACTIVE', 'UPCOMING')
				)`, roomID).Scan(&blocking); err != nil {
				return RoomAdminInfo{}, err
			}
			if blocking {
				return RoomAdminInfo{}, platform.Conflict("INVALID_STATE", "Room cannot be made inactive while it has an active or reserved lease.")
			}
			current.LifecycleStatus = "INACTIVE"
		} else {
			current.LifecycleStatus = "ACTIVE"
		}
	}
	if len(fields) > 0 {
		return RoomAdminInfo{}, platform.ValidationError(fields)
	}
	facilitiesJSON, _ := json.Marshal(current.Facilities)
	imagesJSON, _ := json.Marshal(current.Images)
	_, err = s.pool.Exec(ctx, `
		UPDATE rooms
		SET room_number = $2, room_type = $3, monthly_rent = $4,
		    facilities = $5, images = $6, notes = $7, status = $8, updated_at = now()
		WHERE id = $1`,
		roomID, current.RoomNumber, current.RoomType, current.MonthlyRent,
		facilitiesJSON, imagesJSON, current.Notes, current.LifecycleStatus,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return RoomAdminInfo{}, platform.Conflict("RESOURCE_CONFLICT", "A room with this number already exists at the property.")
		}
		return RoomAdminInfo{}, err
	}
	return s.GetRoomAdminInfo(ctx, roomID)
}

func cleanStringList(values []string, maxLen int) ([]string, bool) {
	cleaned := make([]string, 0, len(values))
	seen := map[string]bool{}
	tooLong := false
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if len(value) > maxLen {
			tooLong = true
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		cleaned = append(cleaned, value)
	}
	return cleaned, tooLong
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Service) CreateRoom(ctx context.Context, propertyID string, input CreateRoomInput) (RoomAdminInfo, error) {
	if _, err := s.GetProperty(ctx, propertyID); err != nil {
		return RoomAdminInfo{}, err
	}
	input.FloorID = strings.TrimSpace(input.FloorID)
	input.RoomNumber = strings.TrimSpace(input.RoomNumber)
	input.RoomType = strings.TrimSpace(input.RoomType)
	input.Notes = strings.TrimSpace(input.Notes)
	fields := map[string]string{}

	if input.RoomNumber == "" || len(input.RoomNumber) > 20 {
		fields["roomNumber"] = "Room number is required and must be at most 20 characters."
	}
	if input.RoomType == "" || len(input.RoomType) > 60 {
		fields["roomType"] = "Room type is required and must be at most 60 characters."
	}
	if input.MonthlyRent <= 0 || input.MonthlyRent > 1_000_000_000_000 {
		fields["monthlyRent"] = "Monthly rent must be a positive whole IDR amount."
	}
	facilities, facilitiesTooLong := cleanStringList(input.Facilities, 30)
	if len(facilities) > 30 {
		fields["facilities"] = "At most 30 facilities are allowed."
	}
	if facilitiesTooLong {
		fields["facilities"] = "Each facility must be at most 30 characters."
	}
	images, imagesTooLong := cleanStringList(input.Images, 500)
	if len(images) > 20 {
		fields["images"] = "At most 20 images are allowed."
	}
	if imagesTooLong {
		fields["images"] = "Each image URL must be at most 500 characters."
	}
	if len(input.Notes) > 2000 {
		fields["notes"] = "Notes must be at most 2000 characters."
	}
	if input.FloorID == "" {
		fields["floorId"] = "A floor is required."
	} else {
		var floorExists bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM floors WHERE id = $1 AND property_id = $2)`,
			input.FloorID, propertyID,
		).Scan(&floorExists); err != nil {
			return RoomAdminInfo{}, err
		}
		if !floorExists {
			fields["floorId"] = "The floor must belong to this property."
		}
	}
	if len(fields) > 0 {
		return RoomAdminInfo{}, platform.ValidationError(fields)
	}

	facilitiesJSON, _ := json.Marshal(facilities)
	imagesJSON, _ := json.Marshal(images)
	var roomID string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO rooms (property_id, floor_id, room_number, room_type, monthly_rent, facilities, images, notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id`,
		propertyID, input.FloorID, input.RoomNumber, input.RoomType, input.MonthlyRent,
		facilitiesJSON, imagesJSON, input.Notes,
	).Scan(&roomID)
	if err != nil {
		if isUniqueViolation(err) {
			return RoomAdminInfo{}, platform.Conflict("RESOURCE_CONFLICT", "A room with this number already exists at the property.")
		}
		return RoomAdminInfo{}, err
	}
	return s.GetRoomAdminInfo(ctx, roomID)
}
