package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/billing"
	"bhm-be-go/internal/floorplan"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/maintenance"
	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/platform/migrations"
	"bhm-be-go/internal/property"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const demoPasswordHint = "Set ADMIN_EMAIL and ADMIN_PASSWORD (minimum 12 characters) to seed the demo."

func main() {
	cfg, err := platform.LoadConfig()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	email := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_EMAIL")))
	password := os.Getenv("ADMIN_PASSWORD")
	if email == "" || len(password) < 12 {
		log.Fatal(demoPasswordHint)
	}
	ctx := context.Background()
	pool, err := platform.OpenDatabase(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer pool.Close()
	if err := migrations.Apply(ctx, pool); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	adminID, err := ensureUser(ctx, pool, email, password, "Demo Administrator")
	if err != nil {
		log.Fatalf("seed admin: %v", err)
	}
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM properties WHERE code = 'MELATI')`).Scan(&exists); err != nil {
		log.Fatalf("check demo data: %v", err)
	}
	if exists {
		fmt.Println("Demo data already exists; seed skipped.")
		return
	}

	propertySvc := property.NewService(pool)
	billingSvc := billing.NewService(pool, cfg.AppTimezone)
	leasingSvc := leasing.NewService(pool, billingSvc, cfg.AppTimezone)
	maintenanceSvc := maintenance.NewService(pool)
	floorplanSvc := floorplan.NewService(pool, propertySvc)

	melati, err := propertySvc.CreateProperty(ctx, adminID, property.Property{
		Code: "MELATI", Name: "Kost Melati", AddressLine1: "Jl. Melati No. 10", City: "Bandung", IsPublic: true,
	})
	if err != nil {
		log.Fatalf("create demo property: %v", err)
	}
	anggrek, err := propertySvc.CreateProperty(ctx, adminID, property.Property{
		Code: "ANGGREK", Name: "Kost Anggrek", AddressLine1: "Jl. Anggrek No. 22", City: "Bandung", IsPublic: false,
	})
	if err != nil {
		log.Fatalf("create private property: %v", err)
	}
	ground, err := floorplanSvc.CreateFloor(ctx, melati.ID, floorplan.CreateFloorInput{Name: "Ground Floor"})
	if err != nil {
		log.Fatalf("create ground floor: %v", err)
	}
	second, err := floorplanSvc.CreateFloor(ctx, melati.ID, floorplan.CreateFloorInput{Name: "Second Floor"})
	if err != nil {
		log.Fatalf("create second floor: %v", err)
	}
	anggrekFloor, err := floorplanSvc.CreateFloor(ctx, anggrek.ID, floorplan.CreateFloorInput{Name: "Ground Floor"})
	if err != nil {
		log.Fatalf("create private floor: %v", err)
	}

	rooms := map[string]property.RoomSummary{}
	mkRoom := func(key, floorID, propertyID, number, roomType string, rent int64, status string, facilities, images []string, notes string) property.RoomSummary {
		created, err := propertySvc.CreateRoom(ctx, propertyID, property.CreateRoomInput{
			FloorID: floorID, RoomNumber: number, RoomType: roomType, MonthlyRent: rent,
			Facilities: facilities, Images: images, Notes: notes,
		})
		if err != nil {
			log.Fatalf("create room %s: %v", number, err)
		}
		summary := created.RoomSummary
		if status == "INACTIVE" {
			updated, err := propertySvc.UpdateRoom(ctx, created.ID, property.RoomUpdate{Status: &status})
			if err != nil {
				log.Fatalf("deactivate room %s: %v", number, err)
			}
			summary = updated.RoomSummary
		}
		rooms[key] = summary
		return summary
	}
	facBase := []string{"Wi-Fi", "Desk", "Wardrobe"}
	facDeluxe := []string{"AC", "Private Bathroom", "Wi-Fi", "Desk", "Wardrobe"}
	mkRoom("101", ground.ID, melati.ID, "101", "Deluxe", 2_000_000, "ACTIVE", facDeluxe, []string{"/rooms/room-1.svg", "/rooms/room-2.svg"}, "Corner room with balcony access.")
	mkRoom("102", ground.ID, melati.ID, "102", "Standard", 1_500_000, "ACTIVE", facBase, []string{"/rooms/room-2.svg"}, "Near the shared kitchen.")
	mkRoom("103", ground.ID, melati.ID, "103", "Standard", 1_600_000, "ACTIVE", facBase, []string{"/rooms/room-3.svg"}, "Quiet side of the hallway.")
	mkRoom("104", ground.ID, melati.ID, "104", "Standard", 1_400_000, "ACTIVE", facBase, []string{"/rooms/room-4.svg"}, "")
	mkRoom("201", second.ID, melati.ID, "201", "Standard", 1_500_000, "INACTIVE", facBase, []string{"/rooms/room-4.svg"}, "Temporarily inactive while being refurbished.")
	mkRoom("202", second.ID, melati.ID, "202", "Deluxe", 2_000_000, "ACTIVE", facDeluxe, []string{"/rooms/room-1.svg"}, "Corner room with city view.")
	mkRoom("203", second.ID, melati.ID, "203", "Standard", 1_500_000, "ACTIVE", facBase, []string{"/rooms/room-2.svg"}, "")
	mkRoom("204", second.ID, melati.ID, "204", "Standard", 1_500_000, "ACTIVE", facBase, []string{"/rooms/room-3.svg"}, "")
	mkRoom("301", anggrekFloor.ID, anggrek.ID, "301", "Standard", 1_300_000, "ACTIVE", facBase, []string{"/rooms/room-4.svg"}, "")

	today := time.Now().In(cfg.AppTimezone)
	todayStr := today.Format("2006-01-02")
	plus := func(days int) string { return today.AddDate(0, 0, days).Format("2006-01-02") }
	mustAdd := func(roomID string, input leasing.TenantInput, pending bool) leasing.LeaseDetail {
		lease, err := leasingSvc.AddTenantOrReservation(ctx, roomID, input, pending)
		if err != nil {
			log.Fatalf("add tenant: %v", err)
		}
		return lease
	}
	mustCheckIn := func(id string) {
		if _, err := leasingSvc.CheckIn(ctx, id); err != nil {
			log.Fatalf("check in: %v", err)
		}
	}
	mustCheckOut := func(id string) {
		if _, err := leasingSvc.CheckOut(ctx, id); err != nil {
			log.Fatalf("check out: %v", err)
		}
	}
	end := plus(30)
	tenantEmail := "budi@example.com"
	notes := "Prefers WhatsApp for payment reminders."
	lease101 := mustAdd(rooms["101"].ID, leasing.TenantInput{
		FullName: "Budi Santoso", Phone: "+6281234567890", Email: &tenantEmail,
		EmergencyContactName: strPtr("Siti Santoso"), EmergencyContactPhone: strPtr("+6281234567891"), ProfileNotes: &notes,
		StartDate: todayStr, EndDate: &end,
	}, false)
	mustCheckIn(lease101.ID)
	if err := addPayment(ctx, pool, cfg, melati, lease101.ID, 1_500_000, "BANK_TRANSFER", "TRX-77881"); err != nil {
		log.Fatalf("seed partial payment: %v", err)
	}

	lease102 := mustAdd(rooms["102"].ID, leasing.TenantInput{
		FullName: "Rina Wijaya", Phone: "+6281111111111", StartDate: todayStr, EndDate: &end,
	}, false)
	mustCheckIn(lease102.ID)
	mustCheckOut(lease102.ID)

	lease103 := mustAdd(rooms["103"].ID, leasing.TenantInput{
		FullName: "Dimas Pratama", Phone: "+6282222222222", StartDate: plus(3), EndDate: &end,
	}, false)
	_ = lease103

	lease202 := mustAdd(rooms["202"].ID, leasing.TenantInput{
		FullName: "Sari Puspita", Phone: "+6283333333333", StartDate: todayStr, EndDate: &end,
	}, false)
	mustCheckIn(lease202.ID)
	if err := addPayment(ctx, pool, cfg, melati, lease202.ID, 2_000_000, "CASH", ""); err != nil {
		log.Fatalf("seed full payment: %v", err)
	}

	pending204 := mustAdd(rooms["204"].ID, leasing.TenantInput{
		FullName: "Andi Kurniawan", Phone: "+6284444444444", StartDate: plus(7), EndDate: &end,
	}, true)
	_ = pending204

	if _, err := maintenanceSvc.Create(ctx, rooms["104"].ID, adminID, "Bathroom pipe leak", "Plumber scheduled for tomorrow morning."); err != nil {
		log.Fatalf("seed maintenance: %v", err)
	}
	historyMaintenance, err := maintenanceSvc.Create(ctx, rooms["102"].ID, adminID, "Door lock replacement", "Replaced the old lock.")
	if err != nil {
		log.Fatalf("seed maintenance history: %v", err)
	}
	if _, err := maintenanceSvc.Resolve(ctx, historyMaintenance.ID); err != nil {
		log.Fatalf("resolve maintenance history: %v", err)
	}

	layoutOne := floorplan.SaveLayoutInput{BaseVersion: 0, Placements: []floorplan.PlacementInput{
		{RoomID: rooms["101"].ID, PositionX: 60, PositionY: 60, Width: 350, Height: 230, Label: strPtr("Deluxe 101")},
		{RoomID: rooms["102"].ID, PositionX: 450, PositionY: 60, Width: 280, Height: 230},
		{RoomID: rooms["103"].ID, PositionX: 60, PositionY: 340, Width: 320, Height: 250},
		{RoomID: rooms["104"].ID, PositionX: 500, PositionY: 340, Width: 260, Height: 200, Label: strPtr("104")},
	}}
	savedOne, err := floorplanSvc.SaveLayout(ctx, ground.ID, adminID, layoutOne)
	if err != nil {
		log.Fatalf("seed ground layout: %v", err)
	}
	if _, err := floorplanSvc.PublishLayout(ctx, ground.ID, adminID, savedOne.Layout.Version); err != nil {
		log.Fatalf("publish ground layout: %v", err)
	}
	layoutTwo := floorplan.SaveLayoutInput{BaseVersion: 0, Placements: []floorplan.PlacementInput{
		{RoomID: rooms["201"].ID, PositionX: 60, PositionY: 60, Width: 280, Height: 220},
		{RoomID: rooms["202"].ID, PositionX: 390, PositionY: 60, Width: 280, Height: 220},
		{RoomID: rooms["203"].ID, PositionX: 60, PositionY: 340, Width: 280, Height: 220},
		{RoomID: rooms["204"].ID, PositionX: 390, PositionY: 340, Width: 280, Height: 220},
	}}
	if _, err := floorplanSvc.SaveLayout(ctx, second.ID, adminID, layoutTwo); err != nil {
		log.Fatalf("seed second-floor draft: %v", err)
	}
	if _, err := floorplanSvc.SaveLayout(ctx, anggrekFloor.ID, adminID, floorplan.SaveLayoutInput{
		BaseVersion: 0, Placements: []floorplan.PlacementInput{{RoomID: rooms["301"].ID, PositionX: 80, PositionY: 80, Width: 300, Height: 220}},
	}); err != nil {
		log.Fatalf("seed private draft: %v", err)
	}

	fmt.Printf("Seeded demo. Admin: %s\n", email)
	fmt.Printf("Public property: /api/v1/public/properties  (Kost Melati is public; the Second Floor starts as an unpublished draft)\n")
	fmt.Printf("Pending reservation to approve: lease %s (room 204)\n", pending204.ID)
}

func strPtr(v string) *string { return &v }

func ensureUser(ctx context.Context, pool *pgxpool.Pool, email, password, name string) (string, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	var id string
	err = pool.QueryRow(ctx, `SELECT id FROM users WHERE email = $1`, email).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	err = pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, full_name, role)
		VALUES ($1, $2, $3, 'ADMIN') RETURNING id`, email, hash, name,
	).Scan(&id)
	return id, err
}

func addPayment(ctx context.Context, pool *pgxpool.Pool, cfg platform.Config, p property.Property, leaseID string, amount int64, method, reference string) error {
	var invoiceID string
	if err := pool.QueryRow(ctx, `
		SELECT id FROM invoices WHERE lease_id = $1 AND status = 'ISSUED'
		ORDER BY created_at LIMIT 1`, leaseID).Scan(&invoiceID); err != nil {
		return err
	}
	now := time.Now().In(cfg.AppTimezone)
	year := now.Year()
	var sequence int
	if err := pool.QueryRow(ctx, `
		INSERT INTO document_sequences (property_id, document_type, year, last_number)
		VALUES ($1, 'PAYMENT', $2, 1)
		ON CONFLICT (property_id, document_type, year)
		DO UPDATE SET last_number = document_sequences.last_number + 1
		RETURNING last_number`, p.ID, year).Scan(&sequence); err != nil {
		return err
	}
	number := fmt.Sprintf("PAY-%s-%d-%06d", p.Code, year, sequence)
	_, err := pool.Exec(ctx, `
		INSERT INTO payments (property_id, lease_id, invoice_id, payment_number, amount, method, external_reference, paid_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now())
	`, p.ID, leaseID, invoiceID, number, amount, method, reference)
	return err
}
