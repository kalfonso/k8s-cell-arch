# Cell provisioning — Tasks

## Implemented

- [x] 1. k3d cell template on the `cells` network with node labels — _1.2–1.5, 1.7_
- [x] 2. Idempotent `create-cells.sh` driven by the registry — _1.1_
- [x] 3. `cell-system` install with ingress-controller/rollout waits — _1.6_
- [x] 4. `add-shared-cell.sh` (create → install → register) — _2.1, 2.2_
- [x] 5. `remove-cell.sh` refusing non-empty cells — _3.1, 3.2_
- [x] 6. `make up | stop | start | clean` lifecycle — _4.1–4.3_

## Open (known gaps)

- [ ] 7. `make cell-drain|cell-down|cell-up` and `remove-cell` have no `make`
      usage guard for a missing `CELL=` (the scripts print usage, so this is cosmetic).
- [ ] 8. `make remove-cell CELL=…` target (today only the script exists).
- [ ] 9. A shellcheck target (`make lint`) for `scripts/`.
- [ ] 10. A scripted end-to-end check (e.g. `make e2e`) that runs the
      "Things to try" sequence from the README and asserts the results.
