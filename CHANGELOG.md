# Changelog

## Unreleased

- A battery behind an inverter, a heat generator of any maker, an inverter, a
  meter or grid connection and a charger have their endpoint as soon as a driver
  publishes them. The bridge takes its devices from the captured cut: every
  current resource whose kind has a profile. The installation hierarchy still
  says what contains what; a device its roots do not lead to is read from the
  device itself. Devices of the hierarchy keep their endpoint numbers and
  values. `driver.Lenses` returns the lens requests of the bridges the factory
  constructs.

- A host checks its bridge with the program `cmd/bridge-read`: it joins one
  bridge at a loopback address with the setup passcode, reads the endpoints with
  their device types and the named attributes, and prints one JSON line for each
  value.

- A controller lists a battery, a charger, a heat pump and a hot water circuit
  that do not report each value that Matter asks for. A battery without a fault
  list has an empty one, or one `Unspecified` entry while its protection is active
  or it has an alarm. A charger and a hot water circuit have the values of the
  target's rules where they publish none. A battery without a rated capacity has
  no `BatCapacity`. A published value always comes first. The Device Energy
  Management part of a battery, a charger and a heat pump is there only while the
  device publishes all its values, the two powers with a direction, so such a heat
  generator, which had no endpoint without them, now has one. The accepted target
  and the SemReg pin move to the revisions with these rules and with empty sets.
  `composition.AttributeRow` gains `While`, `composition.FactSource` gains `Via`
  and `composition.PartSpec` gains `Complete`.

- The README and the SDK page describe the present bridge: its device types,
  what a controller changes, commissioning, the pinned lock and the arm64 and
  armv7 builds. The Go packages `feedv1`, `libraryhost` and `projection` of the
  removed gateway feed and the unused endpoint store of `publication`, with its
  reasons `ReasonExhausted` and `ReasonUnsaved`, are gone. So are the Python
  admission check, the proposal parser and the endpoint selector that called it.
  The checks of the module pin, of the profile pin and of the exclusion list
  stay. The bridge's endpoints and their numbers do not change.

- A controller reads how long a battery pack lasts and when it is full, the
  harmonic currents and harmonic phase angles of each phase of a grid connection,
  and the efficiency of the vehicle of a charger, in the units of Matter:
  seconds, milliamperes, millidegrees and metres for each kilowatt-hour. An
  attribute without a source value is null or, for harmonics, not served. The
  storage facts of a pack come before its equipment facts for the two times. The
  SemReg pin moves to the revision with the units of these quantities.
  `composition.AttributeRow` gains `FallbackSource` and `Series`,
  `composition.FeatureRule` gains `At`, and the FeatureMap of a row of
  `OriginFeatures` starts from its `Declared` bits.
- A controller writes the efficiency of the vehicle of a charger, which is sent
  as `evse.operation.set_vehicle_efficiency`. A write of null succeeds where null
  is served and fails where a value is served.

- A controller reads the alternating current power of each inverter, charger,
  battery pack and grid connection, and of their phases, with import positive:
  generation and export are negative, charging is positive and discharging
  negative. The current of a battery pack follows its power. A value whose source
  states no direction is null, and the report names it. The SemReg and Matter
  target pins move to the revisions that give each signed element one direction.

- A heating zone that publishes a cooling setpoint and a cooling mode cools: its
  Thermostat has the Cooling feature, alone or next to Heating, with the cooling
  setpoint and limits, and with AutoMode and the dead band where the zone does
  both. `SystemMode` and `ControlSequenceOfOperation` follow both sides. The
  cooling setpoint, its limits, `SystemMode` and the setpoint raise and lower
  command reach the SemReg operations of each side, and a refused request is
  reported while the attributes follow the values read back. A zone now needs the
  mode as well as the setpoint of a side to have that side. A published pair of
  setpoints is served as published. The 1.6.1 ledger no longer withholds the
  cooling items of a zone. `composition.CommandRow` gains `Other`,
  `composition.FeatureRule` gains `And`, and `composition.AttributeRow` gains
  `ByFeatures`, `Both` and the origin `OriginSides`.

- A controller sees each inverter as Solar Power, each battery pack as Battery
  Storage, each charger as Energy EVSE and each grid connection as an Electrical
  Sensor, with their power source, sensor and energy management parts and the
  values SemReg holds. Each phase of a charger or a grid connection has a sensor
  of its own. A PV system, a battery, a charging station and a meter have no
  endpoint of their own, so no device appears twice. Charging can be enabled with
  an end time and current limits, disabled and limited to a user maximum, and the
  power of a battery or charger can be adjusted, through SemReg operations with
  the value read back. A power whose source states no direction is null, and the
  report names it. A battery pack without a fault list gets no endpoint. The
  driver also reads
  `lens.energy_flow` and `lens.equipment_composition`. The Matter target pin moves
  to the current revision, whose three cooling items the 1.6.1 ledger withholds.

- A controller sees each heating zone as a Thermostat, each hot water circuit as
  a Water Heater, each pump as a Pump and each heat generator as a Heat Pump, with
  the values SemReg holds. Two or more devices of one type carry a number tag. The
  heating setpoints, the setpoint limits of a zone, the operating modes of zones,
  hot water circuits and pumps, the setpoint raise and lower command, hot water
  boost, pump on, off and toggle, and the power adjustment of a heat pump reach
  the device through SemReg operations. A write or command succeeds when SemReg
  reports the value read back. A refused one requests no operation and changes no
  attribute. The driver also reads `lens.thermal` and `lens.provenance` from the
  cut of its installation lens; `node.Config` gains `Join` for them. The Matter
  target pin moves to the revision that maps these devices, and the ledger of the
  1.6.1 projection no longer lists their elements as unmapped. Cooling is not
  served yet.

- `command.New` takes a reader of the values the endpoint shows on the captured
  cut. The number of an operation argument no longer has trailing zeros, which
  SemReg refuses: 16 A is `16` with exponent 0, not `16000` with exponent -3.

- The Matter driver uses the composition profile of every mapped device kind.
  The new package `targets/catalog` joins them, one profile per resource kind.
  The driver no longer has a profile for `resource.phase`: the facts of a phase
  or component go to the endpoint of the nearest resource that contains it and
  has a profile, through the published relation. The resource's own fact is
  preferred, and several contained facts for one attribute are not summed.
  The node encodes power, voltage, current, energy, ratio, temperature, flow,
  pressure and enumerations exactly or refuses the value with a named reason in
  `Report.Values`. It carries list and structure attributes, among them the
  measurement accuracy list and the semantic tag list. A mandatory tag list
  without a declared value now counts as a missing row. A nullable attribute
  whose fact has no usable value is null; one that is not nullable keeps its
  last value, and without one the resource gets no endpoint. No shipped device
  kind has a source for every mandatory attribute yet.

- A host of the Matter driver can choose the UDP listen address and how the
  bridge announces itself: announcement off, the announced host name and the
  announced interfaces. `driver.Options` gains `listen`, `announce_off`,
  `announce_host_name` and `announce_interfaces`, the factory adds the
  `-matter-listen`, `-matter-announce-off`, `-matter-announce-host-name` and
  `-matter-announce-interfaces` flags, and `node.Config` gains `Listen` and
  `MDNS`. The values go to the SDK's network configuration unchanged. With no
  choice made the bridge listens and announces as before. A plan with a choice
  carries a second transport claim, provider `matter.network`. The SemReg
  requirement is raised, and the synthetic test input of `node/nodetest` states
  lens relations with SemReg's element identity. The newer SemReg catalog
  adds six thermal items, which the projection ledger lists as unmapped.

- The development Matter bridge starts from SemReg’s catalog installation
  hierarchy, including when a site has no published resources.

- Breaking: the Go module and package import paths moved from
  `github.com/Project-Helianthus/helianthus-matter-binding` to
  `github.com/Project-Helianthus/helianthus-matterreg`. Go callers must change
  each import path and the `require` line in their `go.mod` to the new path,
  then run `go mod tidy`. Issue #137 corrected the commissioning fixtures. The go-fabric dependency now uses `thingfabric.dev/go-fabric` v0.25.0 under issue #140.

- Breaking: one publication rule replaces per-capability Portal selection. A
  live resource is published only when its catalog element has a
  `transformed` row on the derived Matter roster and is not named in
  `publication/exclusions.json`, whose committed list is empty; every other
  disposition, an unmapped element, an empty resource id and a relation are
  withheld with a named reason and get no number. Transformed elements of one
  resource share one endpoint. The new `publication` Go package embeds the
  list and keeps a store that gives each resource id the lowest free number,
  saves the complete document before the number is returned, never moves or
  frees a number and refuses a new id beyond 64 stored ids. The Python
  selector asks `runtime/publication_rule.py` before a resource can become
  eligible, and selection intent and its store key are removed. Readiness
  stays deny-all and no roster row is added.

- Breaking: the endpoint ledger keys each Matter endpoint number to a canonical
  resource. A record is exactly the `ResourceID`, the composition digest and
  the endpoint number; the random local identity and the per-capability record
  are removed, and a record of the earlier shape is malformed. Reconciliation
  takes the Matter target report over a named lens: each selected capability
  needs exactly one offer citing its resource, and capabilities on one
  resource share its endpoint. The number follows the `ResourceID`, so it
  survives restarts and anchor supersession, and a replaced unit gets the next
  number while the old one is never reused. Parent endpoints are derived on
  every pass from cited, coherent `contains` or `hosts` instances and are
  never persisted. The Portal catalog is never read, so withdrawing a Portal
  contribution changes nothing. Readiness stays deny-all.

- Topology and bridge candidates key each node by its resource identifier.
  An edge is admitted only when it cites the relation key of a coherent
  instance, and a cross-source edge published by the core is admitted.
  Native owner and profile stay on the record as provenance. A native-tuple
  node, an uncited edge and an incoherent relation are refused. Reservations
  follow the resource key.

- Docs: `docs/reproducible-bridge-build.md` records the bridge binary as the
  standalone gateway built without the nomatter profile. The targets are
  linux/arm64 and linux/arm with GOARM=7, each built twice from a clean state
  with trimpath, version-control stamping off and an empty build id. Each run
  carries the Go toolchain, the module checksum of this module, the module
  checksum of go-fabric, and an SBOM. This repository builds no second
  executable. The official add-on build is not this job and stays without
  Matter. A bench run cites the digest and is a separate session.

- The SDK lock pins the go-fabric module path, release tag and module zip
  checksum recorded by the module files. The hosted workflow runs the Go
  adapter job only. `scripts/checkout_sdk.sh`, `scripts/run_upstream_fixture.sh`
  and `scripts/run_owned_group.sh` are removed with that job. Admission stays
  fail closed.

- The go-fabric module requirement is v0.22.2, and the Go directive is 1.27.4,
  the version that release declares. The adapter no longer sets a reannounce
  switch: the built-in responder stays off and the periodic interface
  comparison stays off. Subscription report callbacks return the error the
  release requires. Every breaking change from v0.16.0 through this release,
  and how this repository absorbs it, is recorded in
  `docs/adoption/pin-transition.md`. The fixture lock is unchanged.

- Docs: every inventory row under `docs/target-profile/` is now keyed by its
  element in the docs-semantic element catalog and that element's plane
  membership; native owner and profile move to a provenance column. The
  metering page is not a pack: its rows sit under the planes of their
  `helianthus.pack.infrastructure` elements. Rows without a catalog element say
  so, thermal measurement and setpoint rows keep their elements with planes
  undecided and no resource placement, and cross-source relations come from
  the core relation types. Row contents, device-type and cluster choices and
  admission are unchanged.

- CI: Ruff 0.15.10 now checks every Python file for naming (`N`), complexity
  (`C90`, at most 10) and statement-count (`PLR0915`, at most 50) findings
  against the committed `scripts/python-rules-baseline.json`, in the
  `gofabric-adapter` job and in the local validation list. New findings and
  grown measured values fail, including in a file with recorded debt; records
  without a finding must leave the baseline. The six existing findings are
  recorded, not fixed. Class N: every shipped Python file is AST-identical
  without docstrings and every other existing file outside the workflow,
  `AGENTS.md` and this changelog is byte-identical.

- Breaking: the Python semantic feed reader and its tests are removed. Nothing in
  this repository reads the gateway feed; the in-process Matter driver of the
  standalone gateway projects the shared semantic data
  (Project-Helianthus/helianthus-ebusgateway#1492). No replacement reader is
  provided; readiness and allocation stay fail closed.

- CI: the hosted workflow now runs two named jobs, `gofabric-adapter` ("Go adapter
  (go-fabric, module mode)") and `legacy-sdk-fixture` ("Legacy SDK fixture
  (connectedhomeip)"), so a green legacy check is not read as go-fabric
  qualification. `AGENTS.md` lists the go-fabric commands in the required local
  baseline. Each step keeps its commands and environment; the legacy job adds
  its own pinned checkout and Python setup and keeps its 90-minute bound.
- Breaking: the injected semantic snapshot reader now requests
  `semantic_snapshot(asset_ids:)` and accepts only the canonical snake_case
  identity, provenance and time keys recursively. No aliases or migration path
  are provided. Offers remain advisory; readiness and allocation stay fail closed.
- Target profiles adopt `thermal.measurement.humidity`,
  `thermal.setpoint.temperature_setpoint` and
  `thermal.setpoint.dhw_temperature_setpoint` with their existing quantities and
  qualification boundaries, plus the coordinated lowercase native-page URLs.
- This class S artifact change requires renewal of affected security, hardware
  and candidate evidence before release; synthetic checks do not qualify devices.
