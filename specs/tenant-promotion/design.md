# Tenant promotion — Design

## Flow (`scripts/promote-tenant.sh <tenant> [--keep-old]`, `make promote T=`)

```
 1 read tenant + cell; check preconditions
 2 create_cell dedicated-<t> 2 ; apply_cell_system
 3 INSERT cells (dedicated) ON CONFLICT → status=active
 4 apply_tenant <t> dedicated-<t> … dedicated      ── traffic still on old cell
 5 poll /debug/registry until new cell healthy     ── abort here = no downtime
 6 trap rollback EXIT
 7 UPDATE tenants SET state='migrating'            ── 503 + Retry-After
 8 hooks/migrate-data.sh (optional)
 9 BEGIN; UPDATE tenants SET cell_id=new, tier='dedicated', state='active'; COMMIT
10 probe via router until 200 and X-Cell-ID = new  ── failure → rollback
11 finished=true; trap - EXIT
12 kubectl delete namespace <t> in old cell (unless --keep-old)
```

The capacity trigger allows step 9 because the new dedicated cell is empty; the
move frees a slot in the shared cell.

## Components and code

| Item | Location |
|---|---|
| Promotion | `scripts/promote-tenant.sh` |
| Data hook example | `scripts/hooks/migrate-data.sh.example` (copy to `migrate-data.sh`, git-ignored) |
| Health wait | greps `/debug/registry` on `127.0.0.1:9090` |
| Verification | `probe` in `scripts/lib.sh` |

## Decisions

| Decision | Reason |
|---|---|
| Prepare fully before freezing traffic | The common failure (cell won't come up) causes no downtime |
| Explicit `migrating` state | Clients get a retryable 503 instead of writes landing on two cells |
| Pluggable data hook | Demo app is stateless; real tenants need a data copy step |
| Rollback via `trap EXIT` | Any failure after freeze restores the old placement |
| Old namespace deleted only after verification | Rollback target stays intact until the move is proven |

## Testing

Manual / end to end: `make promote T=tenant-c`, `make registry`, `make events`.
Failure path: stop the new cell during step 5 → script aborts, tenant untouched.
