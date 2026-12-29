package floorplan

import "testing"

func TestBoundingSizeRotation(t *testing.T) {
	cases := []struct {
		width, height, rotation int
		wantW, wantH            int
	}{
		{200, 100, 0, 200, 100},
		{200, 100, 90, 100, 200},
		{200, 100, 180, 200, 100},
		{200, 100, 270, 100, 200},
	}
	for _, tc := range cases {
		gotW, gotH := BoundingSize(tc.width, tc.height, tc.rotation)
		if gotW != tc.wantW || gotH != tc.wantH {
			t.Errorf("BoundingSize(%d,%d,%d) = %d,%d; want %d,%d",
				tc.width, tc.height, tc.rotation, gotW, gotH, tc.wantW, tc.wantH)
		}
	}
}

func TestGeometryValidationRotatedFootprint(t *testing.T) {
	rotation := 90
	ok := PlacementInput{RoomID: "room", PositionX: 940, PositionY: 10, Width: 200, Height: 60, Rotation: &rotation}
	fields := map[string]string{}
	validateGeometry(&ok, "placements[0]", fields)
	if len(fields) != 0 {
		t.Fatalf("940 + rotated width 60 should fit: %v", fields)
	}

	tooWide := ok
	tooWide.PositionX = 941
	fields = map[string]string{}
	validateGeometry(&tooWide, "placements[0]", fields)
	if fields["placements[0].positionX"] == "" {
		t.Fatalf("941 + rotated width 60 must fail: %v", fields)
	}

	invalidRotation := 45
	bad := PlacementInput{RoomID: "room", PositionX: 0, PositionY: 0, Width: 200, Height: 200, Rotation: &invalidRotation}
	fields = map[string]string{}
	validateGeometry(&bad, "placements[0]", fields)
	if fields["placements[0].rotation"] == "" {
		t.Fatalf("rotation 45 must fail: %v", fields)
	}
}
