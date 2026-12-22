# Tenant promotion — Tasks

## Implemented

- [x] 1. Preconditions — _1.1–1.4_
- [x] 2. New cell creation, registration and deploy before cut-over — _2.1, 2.2_
- [x] 3. Wait for router-reported health; abort without downtime — _2.3, 2.4_
- [x] 4. `migrating` freeze, optional data hook, single-transaction cut-over — _3.1–3.3_
- [x] 5. Verification through the router — _3.4_
- [x] 6. Rollback trap and old-namespace cleanup (`--keep-old`) — _4.1, 4.2_

## Open (known gaps)

- [ ] 7. After a rollback the new dedicated cell stays registered and running;
      offer `--cleanup-on-failure` or print the `remove-cell.sh` command.
- [ ] 8. The health wait greps the pretty-printed `/debug/registry` JSON with a
      regex; use `jq` (optional dependency) or a dedicated admin endpoint such
      as `/debug/cells/<id>` to make it robust.
- [ ] 9. The admin URL `http://127.0.0.1:9090` is hard-coded in the script;
      read it from an `ADMIN_URL` variable like `ROUTER_URL`.
- [ ] 10. Demote: move a dedicated tenant back to a shared cell.
- [ ] 11. Move a tenant between shared cells (rebalancing).
