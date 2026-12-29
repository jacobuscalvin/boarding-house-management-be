-- Release slice for the interactive room floor plan. The floor plan tables only
-- store geometry and publication state. Room status and all business data are
-- read from the modules that own them.

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    full_name text NOT NULL,
    role text NOT NULL CHECK (role IN ('ADMIN', 'MANAGER')),
    status text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE,
    csrf_token text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz
);
CREATE INDEX sessions_user_id_idx ON sessions(user_id);

CREATE TABLE properties (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code text NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9]{2,12}$'),
    name text NOT NULL,
    address_line1 text NOT NULL DEFAULT '',
    city text NOT NULL DEFAULT '',
    is_public boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE property_assignments (
    property_id uuid NOT NULL REFERENCES properties(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (property_id, user_id)
);

CREATE TABLE floors (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL REFERENCES properties(id) ON DELETE CASCADE,
    name text NOT NULL,
    display_order integer NOT NULL DEFAULT 0,
    status text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'INACTIVE')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (property_id, name),
    UNIQUE (property_id, id)
);

CREATE TABLE rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL,
    floor_id uuid NOT NULL,
    room_number text NOT NULL,
    room_type text NOT NULL DEFAULT 'Standard',
    monthly_rent bigint NOT NULL CHECK (monthly_rent > 0 AND monthly_rent <= 1000000000000),
    facilities jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(facilities) = 'array'),
    images jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(images) = 'array'),
    notes text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'INACTIVE')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (property_id, floor_id) REFERENCES floors(property_id, id),
    UNIQUE (property_id, room_number),
    UNIQUE (property_id, id)
);
CREATE INDEX rooms_floor_id_idx ON rooms(floor_id);

CREATE TABLE residents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL REFERENCES properties(id) ON DELETE RESTRICT,
    full_name text NOT NULL,
    phone text NOT NULL,
    email text,
    emergency_contact_name text,
    emergency_contact_phone text,
    profile_notes text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (property_id, id)
);

CREATE TABLE leases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL,
    room_id uuid NOT NULL,
    resident_id uuid NOT NULL,
    status text NOT NULL CHECK (status IN ('PENDING', 'UPCOMING', 'ACTIVE', 'ENDED', 'CANCELED')),
    start_date date NOT NULL,
    end_date date,
    monthly_rent bigint NOT NULL CHECK (monthly_rent > 0 AND monthly_rent <= 1000000000000),
    approved_at timestamptz,
    checked_in_at timestamptz,
    checked_out_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (property_id, room_id) REFERENCES rooms(property_id, id),
    FOREIGN KEY (property_id, resident_id) REFERENCES residents(property_id, id),
    CHECK (end_date IS NULL OR end_date >= start_date),
    CHECK (
        (status = 'PENDING' AND checked_in_at IS NULL AND checked_out_at IS NULL)
        OR (status = 'UPCOMING' AND approved_at IS NOT NULL AND checked_in_at IS NULL AND checked_out_at IS NULL)
        OR (status = 'ACTIVE' AND checked_in_at IS NOT NULL AND checked_out_at IS NULL)
        OR (status = 'ENDED' AND checked_in_at IS NOT NULL AND checked_out_at IS NOT NULL)
        OR (status = 'CANCELED')
    ),
    UNIQUE (property_id, id)
);
CREATE UNIQUE INDEX leases_one_active_per_room ON leases(room_id) WHERE status = 'ACTIVE';
CREATE UNIQUE INDEX leases_one_upcoming_per_room ON leases(room_id) WHERE status = 'UPCOMING';
CREATE INDEX leases_room_status_idx ON leases(room_id, status);
CREATE INDEX leases_property_status_idx ON leases(property_id, status);

CREATE TABLE maintenance_records (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL,
    room_id uuid NOT NULL,
    title text NOT NULL,
    description text NOT NULL DEFAULT '',
    status text NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'IN_PROGRESS', 'RESOLVED')),
    opened_at timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (property_id, room_id) REFERENCES rooms(property_id, id)
);
CREATE INDEX maintenance_room_status_idx ON maintenance_records(room_id, status);

CREATE TABLE document_sequences (
    property_id uuid NOT NULL REFERENCES properties(id) ON DELETE RESTRICT,
    document_type text NOT NULL CHECK (document_type IN ('INVOICE', 'PAYMENT')),
    year smallint NOT NULL,
    last_number integer NOT NULL DEFAULT 0,
    PRIMARY KEY (property_id, document_type, year)
);

CREATE TABLE invoices (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL,
    lease_id uuid NOT NULL,
    invoice_number text NOT NULL UNIQUE,
    issue_date date NOT NULL,
    due_date date NOT NULL,
    billing_period_start date NOT NULL,
    billing_period_end date NOT NULL,
    status text NOT NULL DEFAULT 'ISSUED' CHECK (status IN ('ISSUED', 'VOID')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (property_id, lease_id) REFERENCES leases(property_id, id),
    UNIQUE (property_id, id),
    UNIQUE (lease_id, billing_period_start),
    CHECK (billing_period_end > billing_period_start)
);
CREATE INDEX invoices_lease_idx ON invoices(lease_id);

CREATE TABLE invoice_line_items (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_id uuid NOT NULL REFERENCES invoices(id) ON DELETE RESTRICT,
    line_type text NOT NULL DEFAULT 'RENT' CHECK (line_type IN ('RENT')),
    description text NOT NULL,
    amount bigint NOT NULL CHECK (amount > 0 AND amount <= 1000000000000),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX invoice_line_items_invoice_idx ON invoice_line_items(invoice_id);

CREATE TABLE payments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    property_id uuid NOT NULL,
    lease_id uuid NOT NULL,
    invoice_id uuid NOT NULL,
    payment_number text NOT NULL UNIQUE,
    amount bigint NOT NULL CHECK (amount > 0 AND amount <= 1000000000000),
    method text NOT NULL CHECK (method IN ('CASH', 'BANK_TRANSFER', 'OTHER')),
    external_reference text NOT NULL DEFAULT '',
    paid_at timestamptz NOT NULL DEFAULT now(),
    status text NOT NULL DEFAULT 'POSTED' CHECK (status IN ('POSTED', 'VOIDED')),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (property_id, lease_id) REFERENCES leases(property_id, id),
    FOREIGN KEY (invoice_id) REFERENCES invoices(id) ON DELETE RESTRICT,
    UNIQUE (property_id, id)
);
CREATE INDEX payments_lease_idx ON payments(lease_id);
CREATE INDEX payments_invoice_idx ON payments(invoice_id);

CREATE TABLE floor_layout_versions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    floor_id uuid NOT NULL REFERENCES floors(id) ON DELETE CASCADE,
    version integer NOT NULL CHECK (version > 0),
    canvas_width integer NOT NULL DEFAULT 1000 CHECK (canvas_width = 1000),
    canvas_height integer NOT NULL DEFAULT 700 CHECK (canvas_height = 700),
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    published_by uuid REFERENCES users(id) ON DELETE SET NULL,
    UNIQUE (floor_id, version)
);
CREATE UNIQUE INDEX floor_layout_one_published_per_floor
    ON floor_layout_versions(floor_id) WHERE published_at IS NOT NULL;

CREATE TABLE floor_layout_rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    layout_version_id uuid NOT NULL REFERENCES floor_layout_versions(id) ON DELETE CASCADE,
    room_id uuid NOT NULL REFERENCES rooms(id) ON DELETE RESTRICT,
    position_x integer NOT NULL,
    position_y integer NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    rotation integer NOT NULL DEFAULT 0 CHECK (rotation IN (0, 90, 180, 270)),
    label text,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (layout_version_id, room_id)
);
CREATE INDEX floor_layout_rooms_version_idx ON floor_layout_rooms(layout_version_id);

-- Derived room status. There is intentionally no status column on any floor
-- plan table. The single source of truth is the room lifecycle plus current
-- leases and open maintenance records.
CREATE VIEW room_current_status AS
SELECT
    r.id AS room_id,
    CASE
        WHEN r.status <> 'ACTIVE' THEN 'INACTIVE'
        WHEN EXISTS (
            SELECT 1 FROM leases l WHERE l.room_id = r.id AND l.status = 'ACTIVE'
        ) THEN 'OCCUPIED'
        WHEN EXISTS (
            SELECT 1 FROM maintenance_records m
            WHERE m.room_id = r.id AND m.status IN ('OPEN', 'IN_PROGRESS')
        ) THEN 'MAINTENANCE'
        WHEN EXISTS (
            SELECT 1 FROM leases l WHERE l.room_id = r.id AND l.status = 'UPCOMING'
        ) THEN 'RESERVED'
        ELSE 'AVAILABLE'
    END AS status
FROM rooms r;

-- Invoice totals and payment status are derived from immutable line items and
-- posted payments, never from floor plan data.
CREATE VIEW invoice_balances AS
SELECT
    i.id,
    i.property_id,
    i.lease_id,
    i.invoice_number,
    i.issue_date,
    i.due_date,
    i.billing_period_start,
    i.billing_period_end,
    i.status,
    COALESCE(lines.total_amount, 0)::bigint AS total_amount,
    COALESCE(paid.paid_amount, 0)::bigint AS paid_amount,
    (COALESCE(lines.total_amount, 0) - COALESCE(paid.paid_amount, 0))::bigint AS outstanding_amount,
    CASE
        WHEN i.status = 'VOID' THEN 'VOID'
        WHEN COALESCE(lines.total_amount, 0) - COALESCE(paid.paid_amount, 0) = 0 THEN 'PAID'
        WHEN COALESCE(paid.paid_amount, 0) > 0 THEN 'PARTIALLY_PAID'
        ELSE 'UNPAID'
    END AS payment_status
FROM invoices i
LEFT JOIN (
    SELECT invoice_id, SUM(amount) AS total_amount
    FROM invoice_line_items
    GROUP BY invoice_id
) lines ON lines.invoice_id = i.id
LEFT JOIN (
    SELECT invoice_id, SUM(amount) AS paid_amount
    FROM payments
    WHERE status = 'POSTED'
    GROUP BY invoice_id
) paid ON paid.invoice_id = i.id;
