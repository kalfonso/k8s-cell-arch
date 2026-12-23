-- Demo topology: two shared cells and one dedicated cell for a heavy tenant.
-- Endpoints are k3d load-balancer container names on the "cells" docker network.

INSERT INTO cells (id, kind, endpoint, kube_context, max_tenants) VALUES
    ('shared-1',       'shared',    'http://k3d-shared-1-serverlb:80',       'k3d-shared-1',       50),
    ('shared-2',       'shared',    'http://k3d-shared-2-serverlb:80',       'k3d-shared-2',       50),
    ('dedicated-acme', 'dedicated', 'http://k3d-dedicated-acme-serverlb:80', 'k3d-dedicated-acme', NULL);

INSERT INTO tenants (id, name, tier, cell_id) VALUES
    ('tenant-a', 'Tenant A Pty Ltd', 'standard',  'shared-1'),
    ('tenant-b', 'Tenant B Pty Ltd', 'standard',  'shared-1'),
    ('tenant-c', 'Tenant C Pty Ltd', 'premium',   'shared-2'),
    ('tenant-d', 'Tenant D Pty Ltd', 'standard',  'shared-2'),
    ('acme',     'Acme Corporation', 'dedicated', 'dedicated-acme');
