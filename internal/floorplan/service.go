package floorplan

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/property"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	CanvasWidth  = 1000
	CanvasHeight = 700
	MinRoomSize  = 40
	MaxRooms     = 200
)

type Service struct {
	pool  *pgxpool.Pool
	rooms *property.Service
}

func NewService(pool *pgxpool.Pool, rooms *property.Service) *Service {
	return &Service{pool: pool, rooms: rooms}
}

type FloorSummary struct {
	ID               string `json:"id"`
	PropertyID       string `json:"propertyId"`
	Name             string `json:"name"`
	DisplayOrder     int    `json:"displayOrder"`
	Status           string `json:"status"`
	RoomCount        int    `json:"roomCount"`
	LatestVersion    *int   `json:"latestVersion"`
	PublishedVersion *int   `json:"publishedVersion"`
}

type PublicFloor struct {
	ID               string `json:"id"`
	PropertyID       string `json:"propertyId"`
	Name             string `json:"name"`
	DisplayOrder     int    `json:"displayOrder"`
	PublishedVersion int    `json:"publishedVersion"`
}

type Placement struct {
	RoomID    string               `json:"roomId"`
	Label     *string              `json:"label"`
	PositionX int                  `json:"positionX"`
	PositionY int                  `json:"positionY"`
	Width     int                  `json:"width"`
	Height    int                  `json:"height"`
	Rotation  int                  `json:"rotation"`
	Room      property.RoomSummary `json:"room"`
}

type Layout struct {
	Version          int         `json:"version"`
	PublishedVersion *int        `json:"publishedVersion"`
	IsPublished      bool        `json:"isPublished"`
	CanvasWidth      int         `json:"canvasWidth"`
	CanvasHeight     int         `json:"canvasHeight"`
	UpdatedAt        *time.Time  `json:"updatedAt"`
	PublishedAt      *time.Time  `json:"publishedAt"`
	Placements       []Placement `json:"placements"`
}

type AdminLayout struct {
	Property      property.Property      `json:"property"`
	Floor         FloorSummary           `json:"floor"`
	Layout        Layout                 `json:"layout"`
	UnplacedRooms []property.RoomSummary `json:"unplacedRooms"`
}

type PublicLayout struct {
	Version      int         `json:"version"`
	PublishedAt  time.Time   `json:"publishedAt"`
	CanvasWidth  int         `json:"canvasWidth"`
	CanvasHeight int         `json:"canvasHeight"`
	Placements   []Placement `json:"placements"`
}

type PublicLayoutResponse struct {
	Property property.PublicProperty `json:"property"`
	Floor    PublicFloor             `json:"floor"`
	Layout   PublicLayout            `json:"layout"`
}

type PublicRoom struct {
	ID              string   `json:"id"`
	PropertyID      string   `json:"propertyId"`
	PropertyName    string   `json:"propertyName"`
	PropertyAddress string   `json:"propertyAddress"`
	City            string   `json:"city"`
	FloorID         string   `json:"floorId"`
	FloorName       string   `json:"floorName"`
	RoomNumber      string   `json:"roomNumber"`
	RoomType        string   `json:"roomType"`
	MonthlyRent     int64    `json:"monthlyRent"`
	Facilities      []string `json:"facilities"`
	Images          []string `json:"images"`
	Status          string   `json:"status"`
	IsAvailable     bool     `json:"isAvailable"`
}

type PlacementInput struct {
	RoomID    string  `json:"roomId"`
	Label     *string `json:"label"`
	PositionX int     `json:"positionX"`
	PositionY int     `json:"positionY"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Rotation  *int    `json:"rotation"`
}

type SaveLayoutInput struct {
	BaseVersion int              `json:"baseVersion"`
	Placements  []PlacementInput `json:"placements"`
}

type floorContext struct {
	ID           string
	PropertyID   string
	Name         string
	DisplayOrder int
	Status       string
	Property     property.Property
}

func (s *Service) floorContext(ctx context.Context, floorID string, tx pgx.Tx) (floorContext, error) {
	query := `
		SELECT f.id, f.property_id, f.name, f.display_order, f.status,
		       p.id, p.code, p.name, p.address_line1, p.city, p.is_public
		FROM floors f
		JOIN properties p ON p.id = f.property_id
		WHERE f.id = $1`
	if tx != nil {
		query += ` FOR UPDATE OF f`
	}
	var fc floorContext
	scanner := s.pool.QueryRow
	if tx != nil {
		scanner = tx.QueryRow
	}
	err := scanner(ctx, query, floorID).Scan(
		&fc.ID, &fc.PropertyID, &fc.Name, &fc.DisplayOrder, &fc.Status,
		&fc.Property.ID, &fc.Property.Code, &fc.Property.Name,
		&fc.Property.AddressLine1, &fc.Property.City, &fc.Property.IsPublic,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return floorContext{}, platform.NotFound("Floor not found.")
	}
	return fc, err
}

func (s *Service) FloorPropertyID(ctx context.Context, floorID string) (string, error) {
	var propertyID string
	err := s.pool.QueryRow(ctx, `SELECT property_id FROM floors WHERE id = $1`, floorID).Scan(&propertyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", platform.NotFound("Floor not found.")
	}
	return propertyID, err
}

func (s *Service) ListAdminFloors(ctx context.Context, propertyID string) ([]FloorSummary, error) {
	if _, err := s.rooms.GetProperty(ctx, propertyID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT f.id, f.property_id, f.name, f.display_order, f.status,
		       (SELECT count(*) FROM rooms r WHERE r.floor_id = f.id)::int,
		       (SELECT max(v.version) FROM floor_layout_versions v WHERE v.floor_id = f.id),
		       (SELECT max(v.version) FROM floor_layout_versions v WHERE v.floor_id = f.id AND v.published_at IS NOT NULL)
		FROM floors f
		WHERE f.property_id = $1
		ORDER BY f.display_order, f.name, f.id`, propertyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	floors := []FloorSummary{}
	for rows.Next() {
		var (
			f         FloorSummary
			latest    sql.NullInt64
			published sql.NullInt64
		)
		if err := rows.Scan(&f.ID, &f.PropertyID, &f.Name, &f.DisplayOrder, &f.Status, &f.RoomCount, &latest, &published); err != nil {
			return nil, err
		}
		if latest.Valid {
			v := int(latest.Int64)
			f.LatestVersion = &v
		}
		if published.Valid {
			v := int(published.Int64)
			f.PublishedVersion = &v
		}
		floors = append(floors, f)
	}
	return floors, rows.Err()
}

type CreateFloorInput struct {
	Name         string `json:"name"`
	DisplayOrder *int   `json:"displayOrder"`
}

func (s *Service) CreateFloor(ctx context.Context, propertyID string, input CreateFloorInput) (FloorSummary, error) {
	name := strings.TrimSpace(input.Name)
	fields := map[string]string{}
	if name == "" || len(name) > 60 {
		fields["name"] = "Floor name is required and must be at most 60 characters."
	}
	if input.DisplayOrder != nil && (*input.DisplayOrder < 0 || *input.DisplayOrder > 10000) {
		fields["displayOrder"] = "Display order must be between 0 and 10000."
	}
	if len(fields) > 0 {
		return FloorSummary{}, platform.ValidationError(fields)
	}
	if _, err := s.rooms.GetProperty(ctx, propertyID); err != nil {
		return FloorSummary{}, err
	}
	displayOrder := 0
	if input.DisplayOrder != nil {
		displayOrder = *input.DisplayOrder
	} else {
		if err := s.pool.QueryRow(ctx, `
			SELECT COALESCE(MAX(display_order), 0) + 10 FROM floors WHERE property_id = $1`, propertyID,
		).Scan(&displayOrder); err != nil {
			return FloorSummary{}, err
		}
	}
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO floors (property_id, name, display_order)
		VALUES ($1, $2, $3) RETURNING id`, propertyID, name, displayOrder,
	).Scan(&id)
	if err != nil {
		if isUnique(err) {
			return FloorSummary{}, platform.Conflict("RESOURCE_CONFLICT", "A floor with this name already exists at the property.")
		}
		return FloorSummary{}, err
	}
	return FloorSummary{
		ID: id, PropertyID: propertyID, Name: name, DisplayOrder: displayOrder,
		Status: "ACTIVE", RoomCount: 0,
	}, nil
}

func (s *Service) ListPublicFloors(ctx context.Context, propertyID string) ([]PublicFloor, error) {
	var public bool
	err := s.pool.QueryRow(ctx, `SELECT is_public FROM properties WHERE id = $1`, propertyID).Scan(&public)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !public) {
		return nil, platform.NotFound("Property not found.")
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT f.id, f.property_id, f.name, f.display_order, pv.version
		FROM floors f
		JOIN LATERAL (
			SELECT max(v.version) AS version
			FROM floor_layout_versions v
			WHERE v.floor_id = f.id AND v.published_at IS NOT NULL
		) pv ON pv.version IS NOT NULL
		WHERE f.property_id = $1 AND f.status = 'ACTIVE'
		ORDER BY f.display_order, f.name, f.id`, propertyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	floors := []PublicFloor{}
	for rows.Next() {
		var f PublicFloor
		if err := rows.Scan(&f.ID, &f.PropertyID, &f.Name, &f.DisplayOrder, &f.PublishedVersion); err != nil {
			return nil, err
		}
		floors = append(floors, f)
	}
	return floors, rows.Err()
}

func (s *Service) latestVersions(ctx context.Context, floorID string) (latest, published sql.NullInt64, latestID sql.NullString, latestCreated, latestPublished, publishedAt sql.NullTime, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT
			(SELECT max(version) FROM floor_layout_versions WHERE floor_id = $1),
			(SELECT max(version) FROM floor_layout_versions WHERE floor_id = $1 AND published_at IS NOT NULL),
			(SELECT id::text FROM floor_layout_versions WHERE floor_id = $1 ORDER BY version DESC LIMIT 1),
			(SELECT created_at FROM floor_layout_versions WHERE floor_id = $1 ORDER BY version DESC LIMIT 1),
			(SELECT published_at FROM floor_layout_versions WHERE floor_id = $1 ORDER BY version DESC LIMIT 1),
			(SELECT published_at FROM floor_layout_versions WHERE floor_id = $1 AND published_at IS NOT NULL ORDER BY version DESC LIMIT 1)`,
		floorID,
	).Scan(&latest, &published, &latestID, &latestCreated, &latestPublished, &publishedAt)
	return
}

func (s *Service) placements(ctx context.Context, versionID string) ([]Placement, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT pr.room_id, pr.label, pr.position_x, pr.position_y, pr.width, pr.height, pr.rotation,
		       r.id, r.property_id, r.floor_id, r.room_number, r.room_type, r.monthly_rent,
		       r.facilities, r.images, r.status, cs.status
		FROM floor_layout_rooms pr
		JOIN rooms r ON r.id = pr.room_id
		JOIN room_current_status cs ON cs.room_id = r.id
		WHERE pr.layout_version_id = $1
		ORDER BY r.room_number, r.id`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Placement{}
	for rows.Next() {
		var (
			p          Placement
			facilities []byte
			images     []byte
		)
		err := rows.Scan(
			&p.RoomID, &p.Label, &p.PositionX, &p.PositionY, &p.Width, &p.Height, &p.Rotation,
			&p.Room.ID, &p.Room.PropertyID, &p.Room.FloorID, &p.Room.RoomNumber, &p.Room.RoomType, &p.Room.MonthlyRent,
			&facilities, &images, &p.Room.LifecycleStatus, &p.Room.Status,
		)
		if err != nil {
			return nil, err
		}
		p.Room.Facilities = decodeStrings(facilities)
		p.Room.Images = decodeStrings(images)
		p.Room.IsAvailable = p.Room.Status == "AVAILABLE"
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s *Service) GetAdminLayout(ctx context.Context, floorID string) (AdminLayout, error) {
	fc, err := s.floorContext(ctx, floorID, nil)
	if err != nil {
		return AdminLayout{}, err
	}
	latest, published, latestID, latestCreated, _, publishedAt, err := s.latestVersions(ctx, floorID)
	if err != nil {
		return AdminLayout{}, err
	}
	allRooms, err := s.rooms.ListRoomSummariesByFloor(ctx, floorID)
	if err != nil {
		return AdminLayout{}, err
	}
	placements := []Placement{}
	if latestID.Valid {
		placements, err = s.placements(ctx, latestID.String)
		if err != nil {
			return AdminLayout{}, err
		}
	}
	placed := map[string]bool{}
	for _, p := range placements {
		placed[p.RoomID] = true
	}
	unplaced := []property.RoomSummary{}
	for _, room := range allRooms {
		if !placed[room.ID] {
			unplaced = append(unplaced, room)
		}
	}
	layout := Layout{
		Version: 0, CanvasWidth: CanvasWidth, CanvasHeight: CanvasHeight,
		Placements: placements,
	}
	if latest.Valid {
		layout.Version = int(latest.Int64)
		if latestCreated.Valid {
			t := latestCreated.Time
			layout.UpdatedAt = &t
		}
	}
	if published.Valid {
		v := int(published.Int64)
		layout.PublishedVersion = &v
		if publishedAt.Valid {
			t := publishedAt.Time
			layout.PublishedAt = &t
		}
		layout.IsPublished = latest.Valid && latest.Int64 == published.Int64
	}
	return AdminLayout{
		Property: fc.Property,
		Floor: FloorSummary{
			ID: fc.ID, PropertyID: fc.PropertyID, Name: fc.Name, DisplayOrder: fc.DisplayOrder,
			Status: fc.Status, RoomCount: len(allRooms), LatestVersion: nullableInt(latest), PublishedVersion: nullableInt(published),
		},
		Layout:        layout,
		UnplacedRooms: unplaced,
	}, nil
}

func nullableInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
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

func (s *Service) SaveLayout(ctx context.Context, floorID, actorID string, input SaveLayoutInput) (AdminLayout, error) {
	if input.BaseVersion < 0 {
		return AdminLayout{}, platform.ValidationError(map[string]string{"baseVersion": "Base version must be zero or greater."})
	}
	if len(input.Placements) > MaxRooms {
		return AdminLayout{}, platform.ValidationError(map[string]string{"placements": fmt.Sprintf("At most %d rooms may be placed.", MaxRooms)})
	}
	roomList, err := s.rooms.ListRoomSummariesByFloor(ctx, floorID)
	if err != nil {
		return AdminLayout{}, err
	}
	roomsByID := map[string]property.RoomSummary{}
	for _, r := range roomList {
		roomsByID[r.ID] = r
	}
	seen := map[string]bool{}
	fields := map[string]string{}
	normalized := make([]PlacementInput, 0, len(input.Placements))
	for i, p := range input.Placements {
		p.RoomID = strings.TrimSpace(p.RoomID)
		prefix := fmt.Sprintf("placements[%d]", i)
		if p.RoomID == "" {
			fields[prefix+".roomId"] = "A room is required."
		} else if _, ok := roomsByID[p.RoomID]; !ok {
			fields[prefix+".roomId"] = "Room does not belong to this floor."
		} else if seen[p.RoomID] {
			fields[prefix+".roomId"] = "A room may appear only once in a layout."
		}
		seen[p.RoomID] = true
		if p.Rotation == nil {
			zero := 0
			p.Rotation = &zero
		}
		validateGeometry(&p, prefix, fields)
		if p.Label != nil {
			label := strings.TrimSpace(*p.Label)
			if len([]rune(label)) > 60 {
				fields[prefix+".label"] = "Label must be at most 60 characters."
			}
			if label == "" {
				p.Label = nil
			} else {
				p.Label = &label
			}
		}
		normalized = append(normalized, p)
	}
	if len(fields) > 0 {
		return AdminLayout{}, platform.ValidationError(fields)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AdminLayout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	fc, err := s.floorContext(ctx, floorID, tx)
	if err != nil {
		return AdminLayout{}, err
	}
	var current sql.NullInt64
	if err := tx.QueryRow(ctx, `SELECT max(version) FROM floor_layout_versions WHERE floor_id = $1`, floorID).Scan(&current); err != nil {
		return AdminLayout{}, err
	}
	currentVersion := 0
	if current.Valid {
		currentVersion = int(current.Int64)
	}
	if input.BaseVersion != currentVersion {
		return AdminLayout{}, platform.Conflict("VERSION_CONFLICT", "The floor plan was changed by someone else. Reload and try again.")
	}
	newVersion := currentVersion + 1
	var versionID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO floor_layout_versions (floor_id, version, created_by)
		VALUES ($1, $2, $3) RETURNING id`, fc.ID, newVersion, actorID,
	).Scan(&versionID); err != nil {
		return AdminLayout{}, err
	}
	for _, p := range normalized {
		if _, err := tx.Exec(ctx, `
			INSERT INTO floor_layout_rooms
				(layout_version_id, room_id, position_x, position_y, width, height, rotation, label)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			versionID, p.RoomID, p.PositionX, p.PositionY, p.Width, p.Height, *p.Rotation, p.Label,
		); err != nil {
			if isUnique(err) {
				return AdminLayout{}, platform.ValidationError(map[string]string{"placements": "A room may appear only once in a layout."})
			}
			return AdminLayout{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return AdminLayout{}, err
	}
	return s.GetAdminLayout(ctx, floorID)
}

func (s *Service) PublishLayout(ctx context.Context, floorID, actorID string, version int) (AdminLayout, error) {
	if version <= 0 {
		return AdminLayout{}, platform.ValidationError(map[string]string{"version": "Version must be positive."})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AdminLayout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := s.floorContext(ctx, floorID, tx); err != nil {
		return AdminLayout{}, err
	}
	var current sql.NullInt64
	if err := tx.QueryRow(ctx, `SELECT max(version) FROM floor_layout_versions WHERE floor_id = $1`, floorID).Scan(&current); err != nil {
		return AdminLayout{}, err
	}
	if !current.Valid || int(current.Int64) != version {
		return AdminLayout{}, platform.Conflict("VERSION_CONFLICT", "Only the latest saved layout version can be published.")
	}
	var alreadyPublished bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM floor_layout_versions
			WHERE floor_id = $1 AND version = $2 AND published_at IS NOT NULL
		)`, floorID, version).Scan(&alreadyPublished); err != nil {
		return AdminLayout{}, err
	}
	if !alreadyPublished {
		if _, err := tx.Exec(ctx, `
			UPDATE floor_layout_versions
			SET published_at = NULL, published_by = NULL
			WHERE floor_id = $1 AND published_at IS NOT NULL`, floorID); err != nil {
			return AdminLayout{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE floor_layout_versions
			SET published_at = now(), published_by = $3
			WHERE floor_id = $1 AND version = $2`, floorID, version, actorID); err != nil {
			return AdminLayout{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return AdminLayout{}, err
	}
	return s.GetAdminLayout(ctx, floorID)
}

func (s *Service) GetPublicLayout(ctx context.Context, floorID string) (PublicLayoutResponse, error) {
	var (
		fc          floorContext
		version     sql.NullInt64
		versionID   sql.NullString
		publishedAt sql.NullTime
	)
	err := s.pool.QueryRow(ctx, `
		SELECT f.id, f.property_id, f.name, f.display_order, f.status,
		       p.id, p.code, p.name, p.address_line1, p.city, p.is_public
		FROM floors f JOIN properties p ON p.id = f.property_id
		WHERE f.id = $1`, floorID,
	).Scan(&fc.ID, &fc.PropertyID, &fc.Name, &fc.DisplayOrder, &fc.Status,
		&fc.Property.ID, &fc.Property.Code, &fc.Property.Name, &fc.Property.AddressLine1, &fc.Property.City, &fc.Property.IsPublic)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (!fc.Property.IsPublic || fc.Status != "ACTIVE")) {
		return PublicLayoutResponse{}, platform.NotFound("Floor plan not found.")
	}
	if err != nil {
		return PublicLayoutResponse{}, err
	}
	err = s.pool.QueryRow(ctx, `
		SELECT version, id, published_at
		FROM floor_layout_versions
		WHERE floor_id = $1 AND published_at IS NOT NULL
		ORDER BY version DESC LIMIT 1`, floorID,
	).Scan(&version, &versionID, &publishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicLayoutResponse{}, platform.NotFound("Floor plan not found.")
	}
	if err != nil {
		return PublicLayoutResponse{}, err
	}
	placements, err := s.placements(ctx, versionID.String)
	if err != nil {
		return PublicLayoutResponse{}, err
	}
	return PublicLayoutResponse{
		Property: property.PublicProperty{ID: fc.Property.ID, Name: fc.Property.Name, AddressLine1: fc.Property.AddressLine1, City: fc.Property.City},
		Floor:    PublicFloor{ID: fc.ID, PropertyID: fc.PropertyID, Name: fc.Name, DisplayOrder: fc.DisplayOrder, PublishedVersion: int(version.Int64)},
		Layout: PublicLayout{
			Version: int(version.Int64), PublishedAt: publishedAt.Time,
			CanvasWidth: CanvasWidth, CanvasHeight: CanvasHeight, Placements: placements,
		},
	}, nil
}

func (s *Service) GetPublicRoom(ctx context.Context, roomID string) (PublicRoom, error) {
	var (
		room       PublicRoom
		facilities []byte
		images     []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT r.id, p.id, p.name, p.address_line1, p.city, f.id, f.name,
		       r.room_number, r.room_type, r.monthly_rent, r.facilities, r.images,
		       cs.status
		FROM rooms r
		JOIN properties p ON p.id = r.property_id
		JOIN floors f ON f.id = r.floor_id
		JOIN room_current_status cs ON cs.room_id = r.id
		WHERE r.id = $1
		  AND p.is_public AND f.status = 'ACTIVE'
		  AND EXISTS (
			SELECT 1
			FROM floor_layout_rooms flr
			JOIN floor_layout_versions flv ON flv.id = flr.layout_version_id
			WHERE flr.room_id = r.id AND flv.floor_id = r.floor_id AND flv.published_at IS NOT NULL
		  )`, roomID,
	).Scan(&room.ID, &room.PropertyID, &room.PropertyName, &room.PropertyAddress, &room.City,
		&room.FloorID, &room.FloorName, &room.RoomNumber, &room.RoomType, &room.MonthlyRent,
		&facilities, &images, &room.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicRoom{}, platform.NotFound("Room not found.")
	}
	if err != nil {
		return PublicRoom{}, err
	}
	room.Facilities = decodeStrings(facilities)
	room.Images = decodeStrings(images)
	room.IsAvailable = room.Status == "AVAILABLE"
	return room, nil
}

func validateGeometry(p *PlacementInput, prefix string, fields map[string]string) {
	if p.Width < MinRoomSize || p.Width > CanvasWidth {
		fields[prefix+".width"] = "Width must be between 40 and 1000 units."
	}
	if p.Height < MinRoomSize || p.Height > CanvasHeight {
		fields[prefix+".height"] = "Height must be between 40 and 700 units."
	}
	rotation := 0
	if p.Rotation != nil {
		rotation = *p.Rotation
	}
	if rotation != 0 && rotation != 90 && rotation != 180 && rotation != 270 {
		fields[prefix+".rotation"] = "Rotation must be 0, 90, 180, or 270 degrees."
	}
	if p.PositionX < 0 {
		fields[prefix+".positionX"] = "Position must be zero or greater."
	}
	if p.PositionY < 0 {
		fields[prefix+".positionY"] = "Position must be zero or greater."
	}
	bw, bh := BoundingSize(p.Width, p.Height, rotation)
	if p.PositionX >= 0 && p.PositionY >= 0 && p.PositionX+bw > CanvasWidth {
		fields[prefix+".positionX"] = "The room block must stay inside the 1000-unit canvas width."
	}
	if p.PositionX >= 0 && p.PositionY >= 0 && p.PositionY+bh > CanvasHeight {
		fields[prefix+".positionY"] = "The room block must stay inside the 700-unit canvas height."
	}
}

// BoundingSize returns the axis-aligned footprint occupied by a room block
// after its rotation is applied around its centre.
func BoundingSize(width, height, rotation int) (int, int) {
	if rotation == 90 || rotation == 270 {
		return height, width
	}
	return width, height
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
