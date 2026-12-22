-- Tenant registry: which cell (Kubernetes cluster) serves which tenant.
-- Runs automatically on first start of the postgres container.

BEGIN;

CREATE TABLE cells (
    id            TEXT PRIMARY KEY CHECK (id ~ '^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$'),
    kind          TEXT NOT NULL CHECK (kind IN ('shared', 'dedicated')),
    -- URL the router proxies to, e.g. http://k3d-shared-1-serverlb:80
    endpoint      TEXT NOT NULL,
    -- kubectl context used by the ops scripts, e.g. k3d-shared-1
    kube_context  TEXT NOT NULL,
    -- active: serving + accepts placements | draining: serving, no new tenants | down: 503
    status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'draining', 'down')),
    -- placement limit for shared cells; dedicated cells always hold exactly one
    max_tenants   INT  CHECK (max_tenants IS NULL OR max_tenants > 0),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE tenants (
    -- doubles as the Kubernetes namespace and the hostname label
    id            TEXT PRIMARY KEY CHECK (id ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    name          TEXT NOT NULL,
    tier          TEXT NOT NULL DEFAULT 'standard' CHECK (tier IN ('standard', 'premium', 'dedicated')),
    cell_id       TEXT NOT NULL REFERENCES cells(id) ON UPDATE CASCADE ON DELETE RESTRICT,
    -- active: routed | migrating: 503 while moving cells | suspended: 403
    state         TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'migrating', 'suspended')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX tenants_cell_id_idx ON tenants (cell_id);

-- Audit trail of placements and moves.
CREATE TABLE tenant_events (
    id         BIGSERIAL PRIMARY KEY,
    tenant_id  TEXT NOT NULL,
    event      TEXT NOT NULL,            -- created | moved | state_changed | deleted
    from_cell  TEXT,
    to_cell    TEXT,
    from_state TEXT,
    to_state   TEXT,
    at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX tenant_events_tenant_idx ON tenant_events (tenant_id, at DESC);

-- Shared cells with free capacity, least loaded first: used for placement.
CREATE VIEW cell_capacity AS
SELECT c.id, c.kind, c.status, c.max_tenants,
       count(t.id)::INT AS tenant_count,
       CASE WHEN c.max_tenants IS NULL THEN NULL ELSE c.max_tenants - count(t.id) END AS free_slots
FROM cells c
LEFT JOIN tenants t ON t.cell_id = c.id
GROUP BY c.id;

-- ---------------------------------------------------------------------------
-- Invariants
-- ---------------------------------------------------------------------------

-- A dedicated cell holds at most one tenant; a shared cell respects max_tenants.
CREATE FUNCTION enforce_cell_capacity() RETURNS trigger AS $$
DECLARE
    c        cells%ROWTYPE;
    occupied INT;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.cell_id = OLD.cell_id THEN
        RETURN NEW;
    END IF;
    -- Lock the cell row so concurrent placements cannot both squeeze in.
    SELECT * INTO c FROM cells WHERE id = NEW.cell_id FOR UPDATE;
    SELECT count(*) INTO occupied FROM tenants WHERE cell_id = NEW.cell_id AND id <> NEW.id;

    IF c.kind = 'dedicated' AND occupied >= 1 THEN
        RAISE EXCEPTION 'cell % is dedicated and already has a tenant', NEW.cell_id
            USING ERRCODE = 'check_violation';
    END IF;
    IF c.kind = 'shared' AND c.max_tenants IS NOT NULL AND occupied >= c.max_tenants THEN
        RAISE EXCEPTION 'cell % is full (% tenants)', NEW.cell_id, c.max_tenants
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tenants_capacity
    BEFORE INSERT OR UPDATE OF cell_id ON tenants
    FOR EACH ROW EXECUTE FUNCTION enforce_cell_capacity();

CREATE FUNCTION touch_updated_at() RETURNS trigger AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tenants_touch BEFORE UPDATE ON tenants FOR EACH ROW EXECUTE FUNCTION touch_updated_at();
CREATE TRIGGER cells_touch   BEFORE UPDATE ON cells   FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- ---------------------------------------------------------------------------
-- Audit + change notification for the router
-- ---------------------------------------------------------------------------

CREATE FUNCTION audit_tenant() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO tenant_events (tenant_id, event, to_cell, to_state)
        VALUES (NEW.id, 'created', NEW.cell_id, NEW.state);
    ELSIF TG_OP = 'DELETE' THEN
        INSERT INTO tenant_events (tenant_id, event, from_cell, from_state)
        VALUES (OLD.id, 'deleted', OLD.cell_id, OLD.state);
    ELSE
        IF NEW.cell_id IS DISTINCT FROM OLD.cell_id THEN
            INSERT INTO tenant_events (tenant_id, event, from_cell, to_cell, from_state, to_state)
            VALUES (NEW.id, 'moved', OLD.cell_id, NEW.cell_id, OLD.state, NEW.state);
        ELSIF NEW.state IS DISTINCT FROM OLD.state THEN
            INSERT INTO tenant_events (tenant_id, event, from_cell, to_cell, from_state, to_state)
            VALUES (NEW.id, 'state_changed', NEW.cell_id, NEW.cell_id, OLD.state, NEW.state);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tenants_audit
    AFTER INSERT OR UPDATE OR DELETE ON tenants
    FOR EACH ROW EXECUTE FUNCTION audit_tenant();

-- One NOTIFY per statement; Postgres also folds identical notifications
-- within a transaction, so bulk changes cause a single router reload.
CREATE FUNCTION notify_registry_changed() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('registry_changed', TG_TABLE_NAME);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER tenants_notify AFTER INSERT OR UPDATE OR DELETE ON tenants
    FOR EACH STATEMENT EXECUTE FUNCTION notify_registry_changed();
CREATE TRIGGER cells_notify AFTER INSERT OR UPDATE OR DELETE ON cells
    FOR EACH STATEMENT EXECUTE FUNCTION notify_registry_changed();

-- ---------------------------------------------------------------------------
-- Least-privilege role for the router: read-only access to the registry.
-- ---------------------------------------------------------------------------
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'router_ro') THEN
        CREATE ROLE router_ro LOGIN PASSWORD 'router_ro';
    END IF;
END
$$;
GRANT CONNECT ON DATABASE registry TO router_ro;
GRANT USAGE ON SCHEMA public TO router_ro;
GRANT SELECT ON cells, tenants, cell_capacity TO router_ro;

COMMIT;
