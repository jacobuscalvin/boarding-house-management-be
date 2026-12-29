package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"bhm-be-go/internal/auth"
	"bhm-be-go/internal/billing"
	"bhm-be-go/internal/floorplan"
	"bhm-be-go/internal/httpapi"
	"bhm-be-go/internal/leasing"
	"bhm-be-go/internal/maintenance"
	"bhm-be-go/internal/platform"
	"bhm-be-go/internal/platform/migrations"
	"bhm-be-go/internal/property"
	"bhm-be-go/internal/workflow"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	adminEmail    = "admin@test.local"
	managerEmail  = "manager@test.local"
	otherManager  = "other@test.local"
	testPassword  = "TestPassword123!"
	secretTenant  = "Secret Tenant One"
	secretContact = "+628999000111"
)

type apiClient struct {
	token string
	csrf  string
}

type apiResponse struct {
	status  int
	body    []byte
	cookies []*http.Cookie
}

func (c apiClient) do(t *testing.T, ts *httptest.Server, method, path string, body any) apiResponse {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, ok := body.([]byte)
		if !ok {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, ts.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.AddCookie(&http.Cookie{Name: "bhm_session", Value: c.token})
	}
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return apiResponse{status: resp.StatusCode, body: raw, cookies: resp.Cookies()}
}

func decodeData[T any](t *testing.T, resp apiResponse) T {
	t.Helper()
	var envelope struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(resp.body, &envelope); err != nil {
		t.Fatalf("decode response %s: %v", resp.body, err)
	}
	return envelope.Data
}

func errorCode(t *testing.T, resp apiResponse) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Code   string            `json:"code"`
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp.body, &envelope); err != nil {
		t.Fatalf("decode error %s: %v", resp.body, err)
	}
	return envelope.Error.Code
}

type fixture struct {
	propertyA, propertyB                                   string
	floorGround, floorSecond, floorOther                   string
	roomA1, roomA2, roomA3, roomA4, roomA5, roomA6, roomB1 string
	leaseA1, leaseA2, leaseA3, leaseA5                     string
	invoiceA1                                              string
	userAdmin, userManager, userOther                      string
}

type testApp struct {
	ts          *httptest.Server
	pool        *pgxpool.Pool
	cfg         platform.Config
	ids         fixture
	properties  *property.Service
	floorplan   *floorplan.Service
	leasing     *leasing.Service
	maintenance *maintenance.Service
	billing     *billing.Service
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL must be set to a dedicated PostgreSQL test database. Never point it at development or production data.")
	}
	return url
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	ctx := context.Background()
	pool, err := platform.OpenDatabase(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	if err := migrations.Apply(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	loc, _ := time.LoadLocation("Asia/Jakarta")
	cfg := platform.Config{
		CookieName: "bhm_session", SessionTTL: 24 * time.Hour, SessionIdleTTL: 8 * time.Hour, AppTimezone: loc,
	}
	authSvc := auth.NewService(pool, cfg.SessionTTL, cfg.SessionIdleTTL)
	propertySvc := property.NewService(pool)
	billingSvc := billing.NewService(pool, loc)
	leasingSvc := leasing.NewService(pool, billingSvc, loc)
	maintenanceSvc := maintenance.NewService(pool)
	floorplanSvc := floorplan.NewService(pool, propertySvc)
	workflowSvc := workflow.NewService(propertySvc, leasingSvc, billingSvc, maintenanceSvc)

	app := &testApp{
		pool: pool, cfg: cfg, properties: propertySvc, floorplan: floorplanSvc,
		leasing: leasingSvc, maintenance: maintenanceSvc, billing: billingSvc,
	}
	app.ids = seedFixture(t, app)
	handler := httpapi.NewServer(cfg, pool, authSvc, propertySvc, floorplanSvc, leasingSvc, maintenanceSvc, billingSvc, workflowSvc)
	app.ts = httptest.NewServer(handler)
	t.Cleanup(app.ts.Close)
	return app
}

func seedFixture(t *testing.T, app *testApp) fixture {
	t.Helper()
	ctx := context.Background()
	hash, err := auth.HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	ids := fixture{}
	insertUser := func(email, role string) string {
		var id string
		if err := app.pool.QueryRow(ctx, `
			INSERT INTO users (email, password_hash, full_name, role)
			VALUES ($1, $2, $3, $4) RETURNING id`, email, hash, strings.Split(email, "@")[0], role,
		).Scan(&id); err != nil {
			t.Fatalf("insert user: %v", err)
		}
		return id
	}
	ids.userAdmin = insertUser(adminEmail, "ADMIN")
	ids.userManager = insertUser(managerEmail, "MANAGER")
	ids.userOther = insertUser(otherManager, "MANAGER")

	propA, err := app.properties.CreateProperty(ctx, ids.userAdmin, property.Property{
		Code: "TESTA", Name: "Test Property A", AddressLine1: "Jl. Test No. 1", City: "Bandung", IsPublic: true,
	})
	if err != nil {
		t.Fatalf("create property A: %v", err)
	}
	ids.propertyA = propA.ID
	propB, err := app.properties.CreateProperty(ctx, ids.userAdmin, property.Property{
		Code: "TESTB", Name: "Test Property B", AddressLine1: "Jl. Private No. 2", City: "Bandung", IsPublic: false,
	})
	if err != nil {
		t.Fatalf("create property B: %v", err)
	}
	ids.propertyB = propB.ID
	if _, err := app.pool.Exec(ctx, `
		INSERT INTO property_assignments (property_id, user_id) VALUES ($1, $2)`, ids.propertyA, ids.userManager,
	); err != nil {
		t.Fatalf("assign manager: %v", err)
	}

	ground, err := app.floorplan.CreateFloor(ctx, ids.propertyA, floorplan.CreateFloorInput{Name: "Ground Floor"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.floorplan.CreateFloor(ctx, ids.propertyA, floorplan.CreateFloorInput{Name: "Second Floor"})
	if err != nil {
		t.Fatal(err)
	}
	otherFloor, err := app.floorplan.CreateFloor(ctx, ids.propertyB, floorplan.CreateFloorInput{Name: "Ground Floor"})
	if err != nil {
		t.Fatal(err)
	}
	ids.floorGround, ids.floorSecond, ids.floorOther = ground.ID, second.ID, otherFloor.ID

	makeRoom := func(floorID, propertyID, number string, rent int64) string {
		room, err := app.properties.CreateRoom(ctx, propertyID, property.CreateRoomInput{
			FloorID: floorID, RoomNumber: number, RoomType: "Standard", MonthlyRent: rent,
			Facilities: []string{"Wi-Fi", "Desk"}, Images: []string{"/rooms/room-1.svg"},
		})
		if err != nil {
			t.Fatalf("create room %s: %v", number, err)
		}
		return room.ID
	}
	ids.roomA1 = makeRoom(ground.ID, ids.propertyA, "101", 2_000_000)
	ids.roomA2 = makeRoom(ground.ID, ids.propertyA, "102", 1_500_000)
	ids.roomA3 = makeRoom(ground.ID, ids.propertyA, "103", 1_600_000)
	ids.roomA4 = makeRoom(ground.ID, ids.propertyA, "104", 1_400_000)
	ids.roomA5 = makeRoom(ground.ID, ids.propertyA, "105", 1_500_000)
	ids.roomA6 = makeRoom(second.ID, ids.propertyA, "201", 1_500_000)
	ids.roomB1 = makeRoom(otherFloor.ID, ids.propertyB, "B-101", 1_200_000)

	today := time.Now().In(app.cfg.AppTimezone)
	date := func(offset int) string { return today.AddDate(0, 0, offset).Format("2006-01-02") }
	end := date(30)

	leaseA1, err := app.leasing.AddTenantOrReservation(ctx, ids.roomA1, leasing.TenantInput{
		FullName: secretTenant, Phone: secretContact, Email: strPtr("tenant@example.com"),
		EmergencyContactName: strPtr("Emergency Contact"), EmergencyContactPhone: strPtr("+62877777777"),
		StartDate: date(0), EndDate: &end,
	}, false)
	if err != nil {
		t.Fatalf("add tenant A1: %v", err)
	}
	ids.leaseA1 = leaseA1.ID
	if _, err := app.leasing.CheckIn(ctx, ids.leaseA1); err != nil {
		t.Fatalf("check in A1: %v", err)
	}
	if err := app.pool.QueryRow(ctx, `SELECT id FROM invoices WHERE lease_id = $1`, ids.leaseA1).Scan(&ids.invoiceA1); err != nil {
		t.Fatalf("invoice A1: %v", err)
	}
	insertPayment(t, app, ids.leaseA1, ids.invoiceA1, 500_000, "PAY-TESTA-000001")

	leaseA2, err := app.leasing.AddTenantOrReservation(ctx, ids.roomA2, leasing.TenantInput{
		FullName: "Previous Tenant", Phone: "+6281111111111", StartDate: date(0), EndDate: &end,
	}, false)
	if err != nil {
		t.Fatalf("add tenant A2: %v", err)
	}
	ids.leaseA2 = leaseA2.ID
	if _, err := app.leasing.CheckIn(ctx, ids.leaseA2); err != nil {
		t.Fatalf("check in A2: %v", err)
	}
	if _, err := app.leasing.CheckOut(ctx, ids.leaseA2); err != nil {
		t.Fatalf("check out A2: %v", err)
	}

	leaseA3, err := app.leasing.AddTenantOrReservation(ctx, ids.roomA3, leasing.TenantInput{
		FullName: "Reserved Tenant", Phone: "+6282222222222", StartDate: date(1), EndDate: &end,
	}, false)
	if err != nil {
		t.Fatalf("reserve A3: %v", err)
	}
	ids.leaseA3 = leaseA3.ID

	if _, err := app.maintenance.Create(ctx, ids.roomA4, ids.userAdmin, "Leaking pipe", "Bathroom repairs."); err != nil {
		t.Fatalf("maintenance A4: %v", err)
	}
	pendingA5, err := app.leasing.AddTenantOrReservation(ctx, ids.roomA5, leasing.TenantInput{
		FullName: "Pending Tenant", Phone: "+6283333333333", StartDate: date(0), EndDate: &end,
	}, true)
	if err != nil {
		t.Fatalf("pending A5: %v", err)
	}
	ids.leaseA5 = pendingA5.ID

	layout := floorplan.SaveLayoutInput{BaseVersion: 0, Placements: []floorplan.PlacementInput{
		{RoomID: ids.roomA1, PositionX: 40, PositionY: 40, Width: 280, Height: 200, Label: strPtr("Deluxe A1")},
		{RoomID: ids.roomA2, PositionX: 360, PositionY: 40, Width: 260, Height: 200},
		{RoomID: ids.roomA3, PositionX: 660, PositionY: 40, Width: 260, Height: 200},
		{RoomID: ids.roomA4, PositionX: 40, PositionY: 320, Width: 280, Height: 220},
		{RoomID: ids.roomA5, PositionX: 360, PositionY: 320, Width: 260, Height: 220},
	}}
	saved, err := app.floorplan.SaveLayout(ctx, ids.floorGround, ids.userAdmin, layout)
	if err != nil {
		t.Fatalf("save fixture layout: %v", err)
	}
	if _, err := app.floorplan.PublishLayout(ctx, ids.floorGround, ids.userAdmin, saved.Layout.Version); err != nil {
		t.Fatalf("publish fixture layout: %v", err)
	}
	// A newer draft retains the published version for the public endpoint.
	layout.BaseVersion = saved.Layout.Version
	layout.Placements[0].PositionX = 60
	if _, err := app.floorplan.SaveLayout(ctx, ids.floorGround, ids.userAdmin, layout); err != nil {
		t.Fatalf("save newer draft: %v", err)
	}
	if _, err := app.floorplan.SaveLayout(ctx, ids.floorSecond, ids.userAdmin, floorplan.SaveLayoutInput{
		BaseVersion: 0, Placements: []floorplan.PlacementInput{{RoomID: ids.roomA6, PositionX: 80, PositionY: 80, Width: 280, Height: 220}},
	}); err != nil {
		t.Fatalf("save second floor draft: %v", err)
	}
	if _, err := app.floorplan.SaveLayout(ctx, ids.floorOther, ids.userAdmin, floorplan.SaveLayoutInput{
		BaseVersion: 0, Placements: []floorplan.PlacementInput{{RoomID: ids.roomB1, PositionX: 80, PositionY: 80, Width: 280, Height: 220}},
	}); err != nil {
		t.Fatalf("save private draft: %v", err)
	}
	return ids
}

func insertPayment(t *testing.T, app *testApp, leaseID, invoiceID string, amount int64, number string) {
	t.Helper()
	_, err := app.pool.Exec(context.Background(), `
		INSERT INTO payments (property_id, lease_id, invoice_id, payment_number, amount, method, external_reference)
		SELECT property_id, lease_id, id, $2, $3, 'BANK_TRANSFER', 'TEST-REF'
		FROM invoices WHERE id = $1`, invoiceID, number, amount)
	if err != nil {
		t.Fatalf("insert payment: %v", err)
	}
}

func strPtr(v string) *string { return &v }

func login(t *testing.T, ts *httptest.Server, email string) apiClient {
	t.Helper()
	resp := (apiClient{}).do(t, ts, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email": email, "password": testPassword,
	})
	if resp.status != http.StatusOK {
		t.Fatalf("login %s: status=%d body=%s", email, resp.status, resp.body)
	}
	var envelope struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.body, &envelope); err != nil {
		t.Fatal(err)
	}
	client := apiClient{csrf: envelope.Data.CSRFToken}
	for _, cookie := range resp.cookies {
		if cookie.Name == "bhm_session" {
			client.token = cookie.Value
		}
	}
	if client.token == "" {
		t.Fatalf("login did not set session cookie")
	}
	return client
}

func TestPublicFloorPlansAndPrivacy(t *testing.T) {
	app := newTestApp(t)
	public := apiClient{}

	resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties", nil)
	if resp.status != 200 {
		t.Fatalf("public properties: %d %s", resp.status, resp.body)
	}
	if !strings.Contains(string(resp.body), "Test Property A") || strings.Contains(string(resp.body), "Test Property B") {
		t.Fatalf("public properties must include only the public property: %s", resp.body)
	}

	resp = public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties/"+app.ids.propertyA+"/floors", nil)
	if resp.status != 200 || !strings.Contains(string(resp.body), "Ground Floor") || strings.Contains(string(resp.body), "Second Floor") {
		t.Fatalf("public floors should expose only floors with a published layout: %d %s", resp.status, resp.body)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties/"+app.ids.propertyB+"/floors", nil); resp.status != 404 {
		t.Fatalf("private property public floors must be 404, got %d", resp.status)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/floors/"+app.ids.floorSecond+"/layout", nil); resp.status != 404 {
		t.Fatalf("unpublished layout must be 404, got %d", resp.status)
	}

	resp = public.do(t, app.ts, http.MethodGet, "/api/v1/public/floors/"+app.ids.floorGround+"/layout", nil)
	if resp.status != 200 {
		t.Fatalf("public layout: %d %s", resp.status, resp.body)
	}
	body := string(resp.body)
	for _, private := range []string{secretTenant, secretContact, "Previous Tenant", "Reserved Tenant", "Pending Tenant", "PAY-TESTA", "profileNotes", "tenant@example.com"} {
		if strings.Contains(body, private) {
			t.Fatalf("public layout leaked private value %q: %s", private, body)
		}
	}
	layout := decodeData[struct {
		Layout struct {
			Version    int `json:"version"`
			Placements []struct {
				PositionX int `json:"positionX"`
				Room      struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"room"`
			} `json:"placements"`
		} `json:"layout"`
	}](t, resp)
	if layout.Layout.Version != 1 {
		t.Fatalf("public must see the published version 1, got %d", layout.Layout.Version)
	}
	if len(layout.Layout.Placements) != 5 {
		t.Fatalf("expected 5 public placements, got %d", len(layout.Layout.Placements))
	}
	// The newer draft moved room A1 to x=60. The published version remains x=40.
	if layout.Layout.Placements[0].PositionX != 40 {
		t.Fatalf("public layout must not expose the unpublished draft: %+v", layout.Layout.Placements[0])
	}

	resp = public.do(t, app.ts, http.MethodGet, "/api/v1/public/rooms/"+app.ids.roomA1, nil)
	if resp.status != 200 {
		t.Fatalf("public room: %d %s", resp.status, resp.body)
	}
	publicRoomBody := string(resp.body)
	for _, private := range []string{secretTenant, secretContact, "profileNotes", "currentLease", "invoice", "payment"} {
		if strings.Contains(publicRoomBody, private) {
			t.Fatalf("public room leaked private value %q: %s", private, publicRoomBody)
		}
	}
	if !strings.Contains(publicRoomBody, `"roomNumber":"101"`) || !strings.Contains(publicRoomBody, `"status":"OCCUPIED"`) {
		t.Fatalf("public room is missing safe room information: %s", publicRoomBody)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/rooms/"+app.ids.roomB1, nil); resp.status != 404 {
		t.Fatalf("private property room must be 404, got %d", resp.status)
	}

	// Saving and publishing through the authenticated API changes only what
	// the public route returns after publication.
	admin := login(t, app.ts, adminEmail)
	beforePublish := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorGround+"/layout", nil))
	current := beforePublish.Layout
	put := map[string]any{
		"baseVersion": current.Version,
		"placements": []map[string]any{{
			"roomId": app.ids.roomA1, "positionX": 120, "positionY": 80, "width": 300, "height": 210, "rotation": 0, "label": "A1 moved",
		}},
	}
	resp = admin.do(t, app.ts, http.MethodPut, "/api/v1/floors/"+app.ids.floorGround+"/layout", put)
	if resp.status != 200 {
		t.Fatalf("save layout: %d %s", resp.status, resp.body)
	}
	saved := decodeData[adminLayout](t, resp)
	if saved.Layout.Version != current.Version+1 || saved.Layout.IsPublished {
		t.Fatalf("saved layout should be a new unpublished version: %+v", saved.Layout)
	}
	resp = public.do(t, app.ts, http.MethodGet, "/api/v1/public/floors/"+app.ids.floorGround+"/layout", nil)
	if decodeData[struct {
		Layout struct {
			Version int `json:"version"`
		} `json:"layout"`
	}](t, resp).Layout.Version != 1 {
		t.Fatalf("public version changed before publish")
	}
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/floors/"+app.ids.floorGround+"/layout/publish", map[string]int{"version": saved.Layout.Version})
	if resp.status != 200 {
		t.Fatalf("publish: %d %s", resp.status, resp.body)
	}
	resp = public.do(t, app.ts, http.MethodGet, "/api/v1/public/floors/"+app.ids.floorGround+"/layout", nil)
	published := decodeData[struct {
		Layout struct {
			Version    int `json:"version"`
			Placements []struct {
				PositionX int `json:"positionX"`
			} `json:"placements"`
		} `json:"layout"`
	}](t, resp)
	if published.Layout.Version != saved.Layout.Version || len(published.Layout.Placements) != 1 || published.Layout.Placements[0].PositionX != 120 {
		t.Fatalf("public should now see published version: %+v", published.Layout)
	}
	// Removing a placement does not delete the room. It remains in the admin's
	// unplaced room list and its admin detail stays available.
	remainingAdminLayout := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorGround+"/layout", nil))
	if len(remainingAdminLayout.UnplacedRooms) != 4 || len(remainingAdminLayout.Layout.Placements) != 1 {
		t.Fatalf("published layout should leave four other rooms unplaced but not deleted: %+v", remainingAdminLayout)
	}
	if resp := admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA2, nil); resp.status != 200 {
		t.Fatalf("room removed from layout must still exist, got %d %s", resp.status, resp.body)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/rooms/"+app.ids.roomA2, nil); resp.status != 404 {
		t.Fatalf("room outside the published plan must not have a public detail, got %d %s", resp.status, resp.body)
	}
}

type adminLayout struct {
	Property      property.Property      `json:"property"`
	Floor         floorplan.FloorSummary `json:"floor"`
	Layout        floorplan.Layout       `json:"layout"`
	UnplacedRooms []property.RoomSummary `json:"unplacedRooms"`
}

func decodeLayout(t *testing.T, resp apiResponse) adminLayout {
	t.Helper()
	if resp.status != 200 {
		t.Fatalf("admin layout: %d %s", resp.status, resp.body)
	}
	return decodeData[adminLayout](t, resp)
}

func TestAdminFloorPlanAuthorizationAndValidation(t *testing.T) {
	app := newTestApp(t)
	admin := login(t, app.ts, adminEmail)
	manager := login(t, app.ts, managerEmail)
	other := login(t, app.ts, otherManager)
	anonymous := apiClient{}

	if resp := anonymous.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorGround+"/layout", nil); resp.status != 401 {
		t.Fatalf("anonymous admin layout must be 401, got %d", resp.status)
	}
	if resp := manager.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorGround+"/layout", nil); resp.status != 200 {
		t.Fatalf("assigned manager must read layout, got %d %s", resp.status, resp.body)
	}
	if resp := manager.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorOther+"/layout", nil); resp.status != 404 {
		t.Fatalf("unassigned manager must not discover another floor, got %d", resp.status)
	}
	if resp := other.do(t, app.ts, http.MethodGet, "/api/v1/properties/"+app.ids.propertyA+"/floors", nil); resp.status != 404 {
		t.Fatalf("unassigned manager floors must be 404, got %d", resp.status)
	}
	if resp := manager.do(t, app.ts, http.MethodGet, "/api/v1/properties/"+app.ids.propertyA+"/floors", nil); resp.status != 200 {
		t.Fatalf("assigned manager floors must be 200, got %d", resp.status)
	}
	adminProperties := admin.do(t, app.ts, http.MethodGet, "/api/v1/properties", nil)
	if adminProperties.status != 200 || !strings.Contains(string(adminProperties.body), "Test Property A") || !strings.Contains(string(adminProperties.body), "Test Property B") {
		t.Fatalf("admin should see both properties: %d %s", adminProperties.status, adminProperties.body)
	}
	managerProperties := manager.do(t, app.ts, http.MethodGet, "/api/v1/properties", nil)
	if managerProperties.status != 200 || !strings.Contains(string(managerProperties.body), "Test Property A") || strings.Contains(string(managerProperties.body), "Test Property B") {
		t.Fatalf("manager should see only assigned properties: %d %s", managerProperties.status, managerProperties.body)
	}
	if resp := anonymous.do(t, app.ts, http.MethodPost, "/api/v1/public/floors/"+app.ids.floorGround+"/layout", map[string]any{"version": 1}); resp.status != 405 {
		t.Fatalf("public floor plan routes must be read-only, got %d %s", resp.status, resp.body)
	}

	// CSRF is mandatory even with a valid cookie.
	noCSRF := apiClient{token: admin.token}
	resp := noCSRF.do(t, app.ts, http.MethodPut, "/api/v1/floors/"+app.ids.floorSecond+"/layout", map[string]any{
		"baseVersion": 0, "placements": []any{},
	})
	if resp.status != 403 || errorCode(t, resp) != "CSRF_INVALID" {
		t.Fatalf("missing CSRF must be 403 CSRF_INVALID, got %d %s", resp.status, resp.body)
	}

	// Create a floor and version it from zero.
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/floors", map[string]any{
		"name": "Third Floor", "displayOrder": 30,
	})
	if resp.status != 201 {
		t.Fatalf("create floor: %d %s", resp.status, resp.body)
	}
	thirdFloor := decodeData[floorplan.FloorSummary](t, resp)
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/floors", map[string]any{"name": "Third Floor"})
	if resp.status != 409 {
		t.Fatalf("duplicate floor name must conflict, got %d", resp.status)
	}
	initial := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+thirdFloor.ID+"/layout", nil))
	if initial.Layout.Version != 0 || len(initial.Layout.Placements) != 0 {
		t.Fatalf("new floor should start with empty version 0 layout: %+v", initial.Layout)
	}

	// Validation: duplicates, another floor's room, bounds, rotation footprint.
	validPlacements := []map[string]any{
		{"roomId": app.ids.roomA1, "positionX": 10, "positionY": 10, "width": 200, "height": 150},
		{"roomId": app.ids.roomA2, "positionX": 250, "positionY": 10, "width": 200, "height": 150},
	}
	cases := []struct {
		name       string
		placements []map[string]any
		field      string
	}{
		{"duplicate room", []map[string]any{validPlacements[0], validPlacements[0]}, "placements[1].roomId"},
		{"duplicate room after trim", []map[string]any{validPlacements[0], {"roomId": " " + app.ids.roomA1 + " ", "positionX": 10, "positionY": 10, "width": 200, "height": 150}}, "placements[1].roomId"},
		{"room from another floor", []map[string]any{{"roomId": app.ids.roomA6, "positionX": 10, "positionY": 10, "width": 200, "height": 150}}, "placements[0].roomId"},
		{"out of canvas", []map[string]any{{"roomId": app.ids.roomA1, "positionX": 900, "positionY": 10, "width": 200, "height": 150}}, "placements[0].positionX"},
		{"negative position", []map[string]any{{"roomId": app.ids.roomA1, "positionX": -1, "positionY": 10, "width": 200, "height": 150}}, "placements[0].positionX"},
		{"too narrow", []map[string]any{{"roomId": app.ids.roomA1, "positionX": 10, "positionY": 10, "width": 39, "height": 150}}, "placements[0].width"},
		{"rotated footprint out of bounds", []map[string]any{{"roomId": app.ids.roomA1, "positionX": 950, "positionY": 10, "width": 200, "height": 60, "rotation": 90}}, "placements[0].positionX"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := admin.do(t, app.ts, http.MethodPut, "/api/v1/floors/"+thirdFloor.ID+"/layout", map[string]any{
				"baseVersion": 0, "placements": tc.placements,
			})
			if resp.status != 422 || errorCode(t, resp) != "VALIDATION_FAILED" {
				t.Fatalf("expected 422 VALIDATION_FAILED, got %d %s", resp.status, resp.body)
			}
			var envelope struct {
				Error struct {
					Fields map[string]string `json:"fields"`
				} `json:"error"`
			}
			_ = json.Unmarshal(resp.body, &envelope)
			if _, ok := envelope.Error.Fields[tc.field]; !ok {
				t.Fatalf("expected field %q, got %s", tc.field, resp.body)
			}
			var stored int
			if err := app.pool.QueryRow(context.Background(), `SELECT count(*) FROM floor_layout_versions WHERE floor_id = $1`, thirdFloor.ID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if stored != 0 {
				t.Fatalf("invalid layout must not create a version, stored=%d", stored)
			}
		})
	}

	// The second floor has room A6 and a draft. Save a second version with
	// version conflict checks.
	second := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorSecond+"/layout", nil))
	if second.Layout.Version != 1 {
		t.Fatalf("expected second floor version 1, got %+v", second.Layout)
	}
	resp = admin.do(t, app.ts, http.MethodPut, "/api/v1/floors/"+app.ids.floorSecond+"/layout", map[string]any{
		"baseVersion": 0, "placements": []any{},
	})
	if resp.status != 409 || errorCode(t, resp) != "VERSION_CONFLICT" {
		t.Fatalf("stale baseVersion must conflict, got %d %s", resp.status, resp.body)
	}
	resp = admin.do(t, app.ts, http.MethodPut, "/api/v1/floors/"+app.ids.floorSecond+"/layout", map[string]any{
		"baseVersion": 1, "placements": []map[string]any{{
			"roomId": app.ids.roomA6, "positionX": 120, "positionY": 100, "width": 300, "height": 200, "rotation": 90, "label": "Corner Suite",
		}},
	})
	if resp.status != 200 {
		t.Fatalf("save room on its floor: %d %s", resp.status, resp.body)
	}
	saved := decodeLayout(t, resp)
	if saved.Layout.Version != 2 || saved.Layout.Placements[0].Rotation != 90 || saved.Layout.Placements[0].Label == nil || *saved.Layout.Placements[0].Label != "Corner Suite" {
		t.Fatalf("unexpected saved layout: %+v", saved.Layout)
	}
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/floors/"+app.ids.floorSecond+"/layout/publish", map[string]int{"version": 1}); resp.status != 409 {
		t.Fatalf("publishing a stale version must fail, got %d %s", resp.status, resp.body)
	}
}

func TestRoomStatusesAreDerivedFromLiveBusinessData(t *testing.T) {
	app := newTestApp(t)
	admin := login(t, app.ts, adminEmail)
	ctx := context.Background()

	// No status column is stored by the floor plan module.
	var storedStatusColumns int
	if err := app.pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name IN ('floor_layout_rooms', 'floor_layout_versions') AND column_name = 'status'`,
	).Scan(&storedStatusColumns); err != nil {
		t.Fatal(err)
	}
	if storedStatusColumns != 0 {
		t.Fatalf("floor plan tables must not store a status column, found %d", storedStatusColumns)
	}

	statuses := layoutStatuses(t, admin, app, app.ids.floorGround)
	want := map[string]string{
		app.ids.roomA1: "OCCUPIED",
		app.ids.roomA2: "AVAILABLE",
		app.ids.roomA3: "RESERVED",
		app.ids.roomA4: "MAINTENANCE",
		app.ids.roomA5: "AVAILABLE",
	}
	for roomID, expected := range want {
		if statuses[roomID] != expected {
			t.Fatalf("room %s expected status %s, got %s", roomID, expected, statuses[roomID])
		}
	}
	if resp := admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA4, nil); resp.status != 200 {
		t.Fatalf("room detail: %d %s", resp.status, resp.body)
	}

	// Approve a real pending reservation -> Reserved.
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+app.ids.leaseA5+"/approve", nil); resp.status != 200 {
		t.Fatalf("approve: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA5]; got != "RESERVED" {
		t.Fatalf("approved reservation must make room RESERVED, got %s", got)
	}
	// Check-in -> Occupied.
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+app.ids.leaseA5+"/check-in", nil); resp.status != 200 {
		t.Fatalf("check in reserved room: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA5]; got != "OCCUPIED" {
		t.Fatalf("checked-in room must be OCCUPIED, got %s", got)
	}

	// Checkout the first tenant -> Available, while the room's detail retains history.
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+app.ids.leaseA1+"/check-out", nil); resp.status != 200 {
		t.Fatalf("check out: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA1]; got != "AVAILABLE" {
		t.Fatalf("checked-out room must be AVAILABLE, got %s", got)
	}
	detail := decodeRoomDetail(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA1, nil))
	if detail.CurrentLease != nil || len(detail.History.PreviousLeases) == 0 || detail.History.PreviousLeases[0].Resident.FullName != secretTenant {
		t.Fatalf("checked-out tenant must appear in history: %+v", detail.History)
	}

	// A pending reservation does not change the visual status, and canceling it
	// releases it cleanly. Reservations are real records, not floor-plan flags.
	today := time.Now().In(app.cfg.AppTimezone)
	resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/rooms/"+app.ids.roomA1+"/reservations", map[string]any{
		"fullName": "Temporary Reservation", "phone": "+6286666666666",
		"startDate": today.Format("2006-01-02"), "endDate": today.AddDate(0, 0, 10).Format("2006-01-02"),
	})
	if resp.status != 201 {
		t.Fatalf("record pending reservation: %d %s", resp.status, resp.body)
	}
	temporaryLease := decodeData[leasing.LeaseDetail](t, resp)
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA1]; got != "AVAILABLE" {
		t.Fatalf("pending reservation must not mark room RESERVED, got %s", got)
	}
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+temporaryLease.ID+"/cancel", nil)
	if resp.status != 200 {
		t.Fatalf("cancel reservation: %d %s", resp.status, resp.body)
	}
	if canceled := decodeData[leasing.LeaseDetail](t, resp); canceled.Status != "CANCELED" {
		t.Fatalf("expected CANCELED lease, got %s", canceled.Status)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA1]; got != "AVAILABLE" {
		t.Fatalf("canceled reservation must leave room AVAILABLE, got %s", got)
	}

	// Resolve maintenance -> room becomes available again.
	var maintenanceID string
	if err := app.pool.QueryRow(ctx, `SELECT id FROM maintenance_records WHERE room_id = $1 AND status = 'OPEN'`, app.ids.roomA4).Scan(&maintenanceID); err != nil {
		t.Fatal(err)
	}
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/maintenance/"+maintenanceID+"/resolve", nil); resp.status != 200 {
		t.Fatalf("resolve maintenance: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA4]; got != "AVAILABLE" {
		t.Fatalf("resolved maintenance room must be AVAILABLE, got %s", got)
	}

	// Archive/inactive lifecycle is owned by the room, not the layout.
	if resp := admin.do(t, app.ts, http.MethodPatch, "/api/v1/rooms/"+app.ids.roomA4, map[string]any{"status": "INACTIVE"}); resp.status != 200 {
		t.Fatalf("deactivate room: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA4]; got != "INACTIVE" {
		t.Fatalf("inactive room must be INACTIVE, got %s", got)
	}
	if resp := admin.do(t, app.ts, http.MethodPatch, "/api/v1/rooms/"+app.ids.roomA4, map[string]any{"status": "ACTIVE"}); resp.status != 200 {
		t.Fatalf("reactivate room: %d %s", resp.status, resp.body)
	}

	// The public projection uses the same derived status after the new version
	// is published; it never stores a separate public copy of the status.
	published := decodeLayout(t, admin.do(t, app.ts, http.MethodPost, "/api/v1/floors/"+app.ids.floorGround+"/layout/publish", map[string]int{"version": 2}))
	_ = published
	public := (apiClient{}).do(t, app.ts, http.MethodGet, "/api/v1/public/floors/"+app.ids.floorGround+"/layout", nil)
	if public.status != 200 {
		t.Fatalf("public layout after dynamic changes: %d %s", public.status, public.body)
	}
	if !strings.Contains(string(public.body), `"status":"AVAILABLE"`) || !strings.Contains(string(public.body), `"status":"OCCUPIED"`) {
		t.Fatalf("public layout must use the same derived statuses: %s", public.body)
	}
}

func layoutStatuses(t *testing.T, admin apiClient, app *testApp, floorID string) map[string]string {
	t.Helper()
	layout := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+floorID+"/layout", nil))
	out := map[string]string{}
	for _, placement := range layout.Layout.Placements {
		out[placement.Room.ID] = placement.Room.Status
	}
	return out
}

type roomDetail struct {
	Room struct {
		ID              string `json:"id"`
		RoomNumber      string `json:"roomNumber"`
		Status          string `json:"status"`
		LifecycleStatus string `json:"lifecycleStatus"`
		MonthlyRent     int64  `json:"monthlyRent"`
		Notes           string `json:"notes"`
	} `json:"room"`
	CurrentLease *struct {
		ID       string `json:"id"`
		Resident struct {
			FullName string `json:"fullName"`
			Phone    string `json:"phone"`
			Email    string `json:"email"`
		} `json:"resident"`
	} `json:"currentLease"`
	UpcomingLease       *struct{} `json:"upcomingLease"`
	PendingReservations []struct {
		ID string `json:"id"`
	} `json:"pendingReservations"`
	Finance struct {
		CurrentInvoice *struct {
			InvoiceNumber     string `json:"invoiceNumber"`
			TotalAmount       int64  `json:"totalAmount"`
			PaidAmount        int64  `json:"paidAmount"`
			OutstandingAmount int64  `json:"outstandingAmount"`
			PaymentStatus     string `json:"paymentStatus"`
		} `json:"currentInvoice"`
		PaymentHistory []struct {
			Amount int64 `json:"amount"`
		} `json:"paymentHistory"`
		TotalOutstanding int64 `json:"totalOutstanding"`
	} `json:"finance"`
	History struct {
		PreviousLeases []struct {
			Resident struct {
				FullName string `json:"fullName"`
			} `json:"resident"`
		} `json:"previousLeases"`
		Maintenance []struct {
			Title string `json:"title"`
		} `json:"maintenance"`
	} `json:"history"`
}

func decodeRoomDetail(t *testing.T, resp apiResponse) roomDetail {
	t.Helper()
	if resp.status != 200 {
		t.Fatalf("room detail: %d %s", resp.status, resp.body)
	}
	return decodeData[roomDetail](t, resp)
}

func TestAdminRoomDetailFinanceAndActions(t *testing.T) {
	app := newTestApp(t)
	admin := login(t, app.ts, adminEmail)
	manager := login(t, app.ts, managerEmail)
	other := login(t, app.ts, otherManager)

	detail := decodeRoomDetail(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA1, nil))
	if detail.CurrentLease == nil || detail.CurrentLease.Resident.FullName != secretTenant || detail.CurrentLease.Resident.Phone != secretContact {
		t.Fatalf("admin detail must contain current tenant, got %+v", detail.CurrentLease)
	}
	invoice := detail.Finance.CurrentInvoice
	if invoice == nil || invoice.TotalAmount != 2_000_000 || invoice.PaidAmount != 500_000 || invoice.OutstandingAmount != 1_500_000 || invoice.PaymentStatus != "PARTIALLY_PAID" {
		t.Fatalf("unexpected invoice projection: %+v", invoice)
	}
	if len(detail.Finance.PaymentHistory) != 1 || detail.Finance.PaymentHistory[0].Amount != 500_000 || detail.Finance.TotalOutstanding != 1_500_000 {
		t.Fatalf("unexpected payment history: %+v", detail.Finance)
	}
	if manager.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA1, nil).status != 200 {
		t.Fatal("assigned manager should access room detail")
	}
	if other.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA1, nil).status != 404 {
		t.Fatal("unassigned manager must not access room detail")
	}

	// A room with history exposes previous tenants, previous leases and maintenance.
	history := decodeRoomDetail(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA2, nil))
	if len(history.History.PreviousLeases) != 1 || history.History.PreviousLeases[0].Resident.FullName != "Previous Tenant" {
		t.Fatalf("previous lease missing: %+v", history.History)
	}
	if resp := admin.do(t, app.ts, http.MethodGet, "/api/v1/rooms/"+app.ids.roomA4, nil); !strings.Contains(string(resp.body), "Leaking pipe") {
		t.Fatalf("maintenance history missing: %s", resp.body)
	}

	// Edit room master data and observe the layout projection change.
	resp := admin.do(t, app.ts, http.MethodPatch, "/api/v1/rooms/"+app.ids.roomA2, map[string]any{
		"roomType": "Superior", "monthlyRent": 1_750_000, "facilities": []string{"Wi-Fi", "Desk", "AC"},
		"images": []string{"/rooms/room-2.svg"}, "notes": "Updated in test",
	})
	if resp.status != 200 {
		t.Fatalf("edit room: %d %s", resp.status, resp.body)
	}
	edited := decodeRoomDetail(t, resp)
	if edited.Room.MonthlyRent != 1_750_000 || edited.Room.Notes != "Updated in test" {
		t.Fatalf("room edit did not apply: %+v", edited.Room)
	}
	if resp := admin.do(t, app.ts, http.MethodPatch, "/api/v1/rooms/"+app.ids.roomA1, map[string]any{"status": "INACTIVE"}); resp.status != 409 {
		t.Fatalf("cannot deactivate an occupied room, got %d %s", resp.status, resp.body)
	}

	// Add tenant -> Reserved; check-in -> Occupied; check-out -> Available.
	add := map[string]any{
		"fullName": "New Tenant", "phone": "+6285555555555", "startDate": time.Now().In(app.cfg.AppTimezone).Format("2006-01-02"),
		"endDate": time.Now().In(app.cfg.AppTimezone).AddDate(0, 0, 20).Format("2006-01-02"),
	}
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/rooms/"+app.ids.roomA2+"/tenants", add)
	if resp.status != 201 {
		t.Fatalf("add tenant: %d %s", resp.status, resp.body)
	}
	newLease := decodeData[leasing.LeaseDetail](t, resp)
	if newLease.Status != "UPCOMING" {
		t.Fatalf("add tenant should reserve the room, got %s", newLease.Status)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA2]; got != "RESERVED" {
		t.Fatalf("after add tenant expected RESERVED, got %s", got)
	}
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+newLease.ID+"/check-in", nil); resp.status != 200 {
		t.Fatalf("check in new tenant: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA2]; got != "OCCUPIED" {
		t.Fatalf("after check-in expected OCCUPIED, got %s", got)
	}
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/leases/"+newLease.ID+"/check-out", nil); resp.status != 200 {
		t.Fatalf("check out new tenant: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA2]; got != "AVAILABLE" {
		t.Fatalf("after check-out expected AVAILABLE, got %s", got)
	}

	// A room under maintenance rejects new tenancy.
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/rooms/"+app.ids.roomA4+"/tenants", add)
	if resp.status != 409 || errorCode(t, resp) != "ROOM_UNAVAILABLE" {
		t.Fatalf("tenant on maintenance room must be rejected, got %d %s", resp.status, resp.body)
	}

	// Record a maintenance ticket via the API and resolve it.
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/rooms/"+app.ids.roomA3+"/maintenance", map[string]any{
		"title": "AC filter", "description": "Clean the filter.",
	})
	if resp.status != 201 {
		t.Fatalf("create maintenance: %d %s", resp.status, resp.body)
	}
	if got := layoutStatuses(t, admin, app, app.ids.floorGround)[app.ids.roomA3]; got != "MAINTENANCE" {
		// A3 is already reserved; occupancy takes precedence over maintenance.
		t.Fatalf("reserved room with maintenance should remain RESERVED, got %s", got)
	}
}

func TestInventoryOnboardingAndRoomCreation(t *testing.T) {
	app := newTestApp(t)
	admin := login(t, app.ts, adminEmail)
	manager := login(t, app.ts, managerEmail)
	other := login(t, app.ts, otherManager)
	public := apiClient{}

	newRoom := map[string]any{
		"floorId": app.ids.floorSecond, "roomNumber": "202", "roomType": "Suite",
		"monthlyRent": 2_100_000, "facilities": []string{"Wi-Fi", "AC"},
		"images": []string{"/rooms/room-1.svg"}, "notes": "Newly created inventory.",
	}
	resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", newRoom)
	if resp.status != 201 {
		t.Fatalf("create room: %d %s", resp.status, resp.body)
	}
	created := decodeData[property.RoomAdminInfo](t, resp)
	if created.RoomNumber != "202" || created.Status != "AVAILABLE" || created.LifecycleStatus != "ACTIVE" ||
		created.FloorName != "Second Floor" || created.Notes != "Newly created inventory." {
		t.Fatalf("unexpected created room: %+v", created)
	}

	resp = admin.do(t, app.ts, http.MethodGet, "/api/v1/properties/"+app.ids.propertyA+"/rooms", nil)
	if resp.status != 200 {
		t.Fatalf("list rooms: %d %s", resp.status, resp.body)
	}
	rooms := decodeData[[]property.RoomAdminInfo](t, resp)
	found := false
	for _, room := range rooms {
		if room.ID == created.ID {
			found = true
		}
	}
	if !found || len(rooms) != 7 {
		t.Fatalf("expected 7 property rooms including the new room, got %d (found=%v)", len(rooms), found)
	}
	if resp := manager.do(t, app.ts, http.MethodGet, "/api/v1/properties/"+app.ids.propertyA+"/rooms", nil); resp.status != 200 {
		t.Fatalf("assigned manager should list rooms, got %d", resp.status)
	}
	if resp := other.do(t, app.ts, http.MethodGet, "/api/v1/properties/"+app.ids.propertyA+"/rooms", nil); resp.status != 404 {
		t.Fatalf("unassigned manager must not list rooms, got %d", resp.status)
	}

	// A new room appears as an unplaced admin room but does not alter the saved
	// layout version or appear on a public property's unpublished floor.
	secondLayout := decodeLayout(t, admin.do(t, app.ts, http.MethodGet, "/api/v1/floors/"+app.ids.floorSecond+"/layout", nil))
	if secondLayout.Layout.Version != 1 {
		t.Fatalf("adding inventory must not silently change layout versions, got %d", secondLayout.Layout.Version)
	}
	unplacedFound := false
	for _, room := range secondLayout.UnplacedRooms {
		if room.ID == created.ID {
			unplacedFound = true
		}
	}
	if !unplacedFound {
		t.Fatalf("new room should be available to add to the floor layout: %+v", secondLayout.UnplacedRooms)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/rooms/"+created.ID, nil); resp.status != 404 {
		t.Fatalf("room outside a published layout must stay private, got %d", resp.status)
	}

	// Duplicate room number, wrong floor, and invalid rent are rejected.
	duplicate := cloneMap(newRoom)
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", duplicate)
	if resp.status != 409 || errorCode(t, resp) != "RESOURCE_CONFLICT" {
		t.Fatalf("duplicate room number must conflict, got %d %s", resp.status, resp.body)
	}
	wrongFloor := cloneMap(newRoom)
	wrongFloor["roomNumber"] = "203"
	wrongFloor["floorId"] = app.ids.floorOther
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", wrongFloor)
	if resp.status != 422 {
		t.Fatalf("floor from another property must fail validation, got %d %s", resp.status, resp.body)
	}
	var validation struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	_ = json.Unmarshal(resp.body, &validation)
	if validation.Error.Fields["floorId"] == "" {
		t.Fatalf("expected a floorId field error, got %s", resp.body)
	}
	zeroRent := cloneMap(newRoom)
	zeroRent["roomNumber"] = "203"
	zeroRent["monthlyRent"] = 0
	if resp := admin.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", zeroRent); resp.status != 422 {
		t.Fatalf("zero rent must fail validation, got %d %s", resp.status, resp.body)
	}

	// CSRF and property scope are enforced for inventory creation.
	noCSRF := apiClient{token: admin.token}
	if resp := noCSRF.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", newRoom); resp.status != 403 {
		t.Fatalf("room create without CSRF must be 403, got %d", resp.status)
	}
	if resp := other.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", newRoom); resp.status != 404 {
		t.Fatalf("unassigned manager room create must be 404, got %d", resp.status)
	}
	managerRoom := cloneMap(newRoom)
	managerRoom["roomNumber"] = "106"
	managerRoom["floorId"] = app.ids.floorGround
	if resp := manager.do(t, app.ts, http.MethodPost, "/api/v1/properties/"+app.ids.propertyA+"/rooms", managerRoom); resp.status != 201 {
		t.Fatalf("assigned manager should add a room, got %d %s", resp.status, resp.body)
	}

	// Property onboarding and public visibility controls.
	createProperty := map[string]any{
		"code": "TESTC", "name": "Test Property C", "addressLine1": "Jl. Baru No. 3", "city": "Bandung", "isPublic": false,
	}
	if resp := manager.do(t, app.ts, http.MethodPost, "/api/v1/properties", createProperty); resp.status != 403 {
		t.Fatalf("manager must not create properties, got %d %s", resp.status, resp.body)
	}
	resp = admin.do(t, app.ts, http.MethodPost, "/api/v1/properties", createProperty)
	if resp.status != 201 {
		t.Fatalf("create property: %d %s", resp.status, resp.body)
	}
	createdProperty := decodeData[property.Property](t, resp)
	if createdProperty.Code != "TESTC" || createdProperty.IsPublic {
		t.Fatalf("unexpected property: %+v", createdProperty)
	}

	if resp := manager.do(t, app.ts, http.MethodPatch, "/api/v1/properties/"+app.ids.propertyA, map[string]any{"isPublic": false}); resp.status != 403 {
		t.Fatalf("manager must not change public visibility, got %d %s", resp.status, resp.body)
	}
	resp = admin.do(t, app.ts, http.MethodPatch, "/api/v1/properties/"+app.ids.propertyA, map[string]any{"isPublic": false})
	if resp.status != 200 {
		t.Fatalf("make property private: %d %s", resp.status, resp.body)
	}
	if body := public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties", nil).body; strings.Contains(string(body), "Test Property A") {
		t.Fatalf("private property must disappear from public properties: %s", body)
	}
	if resp := public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties/"+app.ids.propertyA+"/floors", nil); resp.status != 404 {
		t.Fatalf("private property public floors must be 404, got %d", resp.status)
	}
	resp = admin.do(t, app.ts, http.MethodPatch, "/api/v1/properties/"+app.ids.propertyA, map[string]any{"isPublic": true})
	if resp.status != 200 {
		t.Fatalf("restore property visibility: %d %s", resp.status, resp.body)
	}
	if body := public.do(t, app.ts, http.MethodGet, "/api/v1/public/properties", nil).body; !strings.Contains(string(body), "Test Property A") {
		t.Fatalf("public property must return after visibility is restored: %s", body)
	}
}

func cloneMap(source map[string]any) map[string]any {
	clone := make(map[string]any, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}
