# Tenant registry — Tasks

## Implemented

- [x] 1. Schema: `cells`, `tenants`, `tenant_events`, `cell_capacity` — _1.1–1.6_
- [x] 2. Capacity trigger with row locking — _2.1–2.3_
- [x] 3. Audit trigger — _3.1_
- [x] 4. Statement-level NOTIFY triggers — _4.1_
- [x] 5. `router_ro` read-only role — _5.1_
- [x] 6. Consistent snapshot load, atomic swap, version — _5.2, 5.3, 5.10_
- [x] 7. Startup retry with backoff — _5.4_
- [x] 8. LISTEN/NOTIFY + reconnect + periodic reload, keep last good snapshot — _5.5–5.8_
- [x] 9. Subscriber signalling for the health checker — _5.9_
- [x] 10. Integration tests: NOTIFY reload, dedicated-cell constraint

## Open (known gaps)

- [ ] 11. Integration test: shared cell `max_tenants` limit, including two
      concurrent inserts. — _2.2, 2.3_
- [ ] 12. Integration test: audit rows for created/moved/state_changed/deleted. — _3.1_
- [ ] 13. Unit test (no DB) for "reload failure keeps last snapshot" by
      putting the query behind an interface. — _5.8_
- [ ] 14. Schema migrations story (today the schema only runs on a fresh
      volume; changes need `make clean`).
- [ ] 15. Test that `router_ro` cannot write (`INSERT` is denied). — _5.1_
