# Helianthus Matter Binding

This public repository owns the Matter SDK boundary for Helianthus output
bindings: SDK revision selection, node and endpoint allocation, fabric-storage
integration, commissioning integration, reporting integration, controller
fixtures, and the publication rule for the bridge's endpoints.

It does not own protocol-neutral semantics, Gateway native decoding, vendor
protocol behavior, Matter certification, production fabrics, credentials, or
deployment. Do not infer a production endpoint, conformance, certification, or
interoperability claim from a passing SDK fixture.

## Workflow

Use a scoped issue and an `issue/<number>-<slug>` branch from the remote default
branch. Preserve concurrent work. Keep changes within the owning issue, run the
commands below, document material runtime or public-contract changes, and open a
linked PR. Do not merge until applicable hosted checks and an independent
exact-HEAD review have passed.

## Validation

The required local baseline is the lock validator, the unit tests and the
go-fabric adapter commands below:

```bash
python3 tools/validate_lock.py
python3 -m unittest discover -s tests -v
python3 scripts/check_python_rules.py --check
```

The unit tests and the Python rule check need Ruff 0.15.10 on `PATH`.
`ruff.toml` enables the naming (`N`), complexity (`C90`, at most 10) and
statement-count (`PLR0915`, at most 50) rules for every Python file, and the
check is its only accepted configuration. `scripts/python-rules-baseline.json`
records the existing findings by path, rule, symbol and measured value. A new
finding, a measured value above its record, or a record without a finding fails
the check. After removing debt, regenerate the baseline with
`python3 scripts/check_python_rules.py --regenerate` and review the diff; never
add a record to admit new debt.

Run the adapter checks from the module root, in module mode with workspace mode
disabled, without and with the `gofabric` build tag:

```bash
export GOWORK=off GO111MODULE=on
go vet ./...
go test -race -count=1 -timeout=5m ./...
go vet -tags gofabric ./...
go test -race -tags gofabric -count=1 -timeout=5m ./...
```

The `gofabric` tag selects the adopted Go adapter and its SDK-backed tests.
The tagged whole-module test command executes the adapter tests; a command such
as `go test -tags gofabric -c ./sdkfabric` only compiles a test executable and
provides no executed-test evidence. Tagged discovery and commissioning tests
require a separately authorized environment; restricted offline validation must
compile them and execute only tests verified to use in-memory operations without
discovery or sockets. See [build qualification](docs/go-fabric-build-qualification.md)
for the evidence boundary. Hosted full tagged execution remains required;
compilation or static workflow tests do not establish hosted success.

The hosted workflow "Matter Go adapter validation" runs one job.
`gofabric-adapter`, shown as "Go adapter (go-fabric, module mode)",
installs the hash-pinned Ruff and runs the lock validator, the unit tests, the
Python rule check and the adapter commands above.

Those commands are the hosted qualification of the adopted Go adapter.
Neither the unit tests nor the adapter commands establish production admission,
interoperability or certification.

Documentation is required for changed public ownership, Matter target semantics,
publication rules, fixtures, or safety boundaries. This repository has no declared
T01..T88 transport matrix. Physical or live-fabric smoke is outside normal CI.

## Safety and evidence

Never commit credentials, fabric storage, attestation material, personal network
coordinates, device identifiers, private captures, or generated local SDK state.
Do not commission a real device, join a real fabric, deploy a node, call a live
Gateway operation, or perform a safety-relevant write without explicit operator
confirmation at action time.

The lock pins the go-fabric module, the mapping and the composition profile.
`tools/validate_lock.py` and the unit tests check these pins; they are repository
checks and no runtime gate. The bridge composes endpoints from the profiles of
`targets/catalog`, behind the publication rule of `publication/`.

## Documentation destinations

Keep binding ownership, the lock, fixture procedure, and publication rule in
this repository. Put protocol-neutral semantic contracts in their explicit public
owner and Matter target mappings in the public semantic documentation repository;
do not copy private material here.
