# Heating source coverage and composition gaps

This operator-directed inventory is a **partial source-side contract slice** for
[eBUS heating coverage](https://github.com/Project-Helianthus/helianthus-matterreg/issues/11).
It advances [the Matter binding parent](https://github.com/Project-Helianthus/helianthus-matterreg/issues/8)
without closing it or releasing M42/M43. It inventories system, zone, circuit
and domestic hot water (DHW) facts at the binding boundary. It creates no native
facts, semantic definitions, target mappings, runtime endpoint or admission path.
Nothing here is stable before Helianthus 1.0.

Native interpretation belongs to the public protocol owner [N] and [B]; current
polling/publication belongs to the gateway driver [G]; protocol-neutral fields
belong to SemReg [S]. Accepted Matter target mappings belong to the public
semantic documentation repository named by the lock [L]. The prospective
correspondences below are reconciliation questions, not additions to that
mapping. No gateway, MCP or GraphQL interface changes are proposed. Existing
native evidence, deterministic envelopes, MCP compatibility, GraphQL parity and
partial last-known-good behavior remain requirements for any future consumer.

## Evidence axes and notation

Each row separates four decisions: native evidence, semantic representability,
adopted target-model evidence, and production admission. **Proven** means the
cited source establishes the stated code or contract behavior; it never means
an installation is qualified. **Hypothesis** means a proposed interpretation or
correspondence with a stated falsifier. **Unknown** means evidence is absent or
conflicting. Family-level scope is Vaillant eBUS controller, remote-room,
functional-module and direct-boiler families; none is a universal product claim.

All SemReg names below are in `helianthus.pack.thermal`, whose current metadata
version is `1.0.0` [S]; that metadata version is not a Helianthus stability claim.
`system`, `zone`, `circuit` and `dhw` service shorthand means respectively
`thermal.service.system`, `.zone`, `.circuit`, `.dhw`; their identity dimensions
are `thermal.dimension.system`, `.zone`, `.circuit`, `.dhw`. A service identity is
separate from a measurement FactKey and from physical topology.

**C** = source candidate; **W** = withheld; **U** = unavailable from the cited
current path. There are no currently supported heating Matter endpoints in
this inventory. Semantic representability is narrower than supported hardware.
**Q?** in every row means installation qualification Unknown: [Q] has
`evidence_status: Unknown` and `qualified_use_permitted: false`; [F] also has
`runtime_qualification_permitted: false`. Other driver paths have no supplied
accepted thermal binding proof. Successful reads or legacy publication do not
change Q?.

**T? / denied**, repeated in every row, means target device type, cluster,
feature and attribute are all **Unknown**, and this inventory does not admit
the row.
It is not a negative claim about support in the uninspected Matter schema.
Every row also requires **G0**: adopted-corpus reconciliation, evidence-backed
mandatory target composition and independent build evidence. None is supplied by
this document.

## Retained legacy target metadata, not a heating schema inspection

The legacy lock [L] still names data-model version `1.7`. Its explicit target metadata is
Electrical Sensor `0x0510` revision 2, Power Topology `0x009C` revision 2,
Electrical Power Measurement `0x0090` revision 3, and optional `ActiveCurrent`
`0x0005`. These identifiers and revisions are **lock metadata only**; no heating
row below maps to them. The complete locked connectedhomeip data model is not
available for this review. These entries neither prove nor disprove heating
support elsewhere in that corpus.

The electrical composition gaps these inventories record are Descriptor, Power
Topology, non-unknown PowerMode, positive NumberOfMeasurementTypes, non-empty
fixed Accuracy, and evidenced nullable ActivePower. They are not an inferred
list of mandatory heating clusters or attributes. Heating mandatory composition
remains Unknown in this inventory.

## Source-side matrix

In the owner column, **controller/G**, **remote/G**, **module/G** and **boiler/G**
mean the indicated family in gateway `cmd/gateway/semantic_vaillant.go` [G].
Function names and native selectors identify exact evidence within the linked
files. Except where explicitly marked otherwise, local controller rows concern
B524 local reads; selector numbers below are native register identifiers, never
Matter target identifiers. Qualifiers, codecs and observation limits remain
those of [N], [B], [M] and [F]; no wire contract is widened here.

Each row's first column is its key: the catalog element and the element's
planes from the docs-semantic element catalog. The native group, owner,
profile and source path are provenance. Thermal measurement and setpoint
elements have planes undecided and are not placed on a resource; a zone,
circuit, system or DHW scope named in the SemReg column is source scope, not a
resource placement. A row without a catalog element says so in its key.

### System and installation identity

| Key: catalog element (planes) | Fact group / disposition | Provenance: family, driver owner and source path | Native evidence / qualification | SemReg field or service; current vs proposed | Target device / cluster / feature / attribute; admission | Mandatory composition gaps beyond G0 | Direction | Loss / withholding; candidate falsifier | Proven / Hypothesis / Unknown; exact evidence locator |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `thermal.service.system` (control, diagnostic) | System service identity — C | controller/G, `refreshSystem` | Current controller snapshot identity; Q? | `system` exists in [S]; qualified asset/service binding still missing | T? / denied | Bind asset, source epoch, driver generation and service revision independently of display IDs | Read metadata | Snapshot identity cannot prove topology; falsifier: controller replacement leaves old service qualification attached | Proven source; Hypothesis binding; [G] `refreshSystem`, [M] “SemReg thermal v1 read-only Vaillant mapping”, [F] applicability |
| Absent from the catalog | Physical installation / circuit ownership — W | controller/module/G, `publishCircuits`, FM5 interpretation | System scheme and module configuration are read; ownership is topology-scoped; Q? | Service dimensions exist; no physical topology fact supplied by [S] | T? / denied | Physical routing, module-role evidence, coherent structural mode/reason/revision, endpoint parts and mandatory facts Unknown | Read metadata | Counts, zone indexes and circuit types do not identify physical equipment; unproven owners remain Unknown | Proven scoped publication; Unknown general topology; [M] circuits ownership note, [G] `publishCircuits`, `deriveFM5Interpretation` |
| `thermal.measurement.air_temperature` (planes undecided) | Outdoor instantaneous temperature — C | controller/G, `refreshSystem` | [F] exact read-only candidate, local system register `0x0073`; Q? | Current [F]: `thermal.measurement.air_temperature`, exact FactKey `thermal.dimension.temperature=temperature:outdoor_air`; separate `system` binding | T? / denied | Qualified initiator/target context, source receipt/freshness, units and target scaling/nullability | Read | No cross-family float-codec generalization; falsifier: reply context or quantity differs from [F] | Proven contract; Hypothesis qualified use; [N] system row `0x0073`, [F] `mappings[0]` |
| `thermal.measurement.water_temperature` (planes undecided) | System flow temperature — C | controller/G, `refreshSystem` | [F] exact read-only candidate, local system register `0x004B`; Q? | Current [F]: `thermal.measurement.water_temperature`, exact FactKey `thermal.dimension.temperature=temperature:system_flow`; separate `system` binding | T? / denied | Same contextual/freshness evidence as outdoor row; physical sensor role | Read | Not boiler flow or boiler return; falsifier: selector substituted with B509 or remote heat-source status | Proven contract; Hypothesis qualified use; [N] system row `0x004B`, [F] `mappings[1]` |
| Absent from the catalog | Outdoor rolling average — W | controller/G, `refreshSystem` | Local system `0x0095`, rounded average updated every three hours; Q? | Current [F] has no SemReg fact; no window/aggregate mapping | T? / denied | Aggregate window and measurement-time semantics before target reconciliation | Read | `rolling_average_window_unrepresentable`; cannot become instantaneous air temperature | Proven withholding; [N] system row `0x0095`, [F] `mappings[2]` |
| `thermal.measurement.water_temperature` (planes undecided) | Cylinder top / bottom temperatures — C | controller/G, `refreshSystem` | Separate top/bottom controller observations; Q? | Proposed `thermal.measurement.water_temperature` associated with `system` or `dhw` only after sensor/service qualification | T? / denied | Distinct sensor role FactKeys, cylinder identity, presence and service attachment | Read | Do not merge top/bottom or equate either with DHW outlet; falsifier: swapped sensor roles produce same fact identity | Proven reads; Hypothesis semantics; [M] system `state.hwc_cylinder_temperature_top/bottom`, [G] `refreshSystem`, [S] fields |
| `thermal.mode.system` (control); `thermal.status.operation` (diagnostic); `thermal.status.fault` (diagnostic) | System off / maintenance / energy-manager state — W, U for manager state | controller/G, `refreshSystem` | Off and maintenance booleans read; manager state listed in [M] but not acquired by this function; Q? | `thermal.mode.system`, `thermal.status.operation`, `thermal.status.fault` exist; no accepted binding for these source states | T? / denied | Full mode/action/fault codebook, unknown states, availability, aggregation and source acquisition for manager state | Read | Off alone does not establish all modes; maintenance is not fault; absence is not fault.clear | Proven read/listing distinction; Unknown semantic equivalence; [M] system table, [G] `refreshSystem`, [S] symbol sets |
| Absent from the catalog | System pressure / heating configuration / bounds — W | controller/G, `refreshSystem`, `SetSystemConfig` | Pressure, adaptive curve, alternative/bivalence points, emergency temperature, max desired flow and max humidity read; derived DHW bound is profile context, not register; Q? | [S] has no exact pressure, curve, bound or installer-configuration field; thresholds are not generic room setpoints | T? / denied | Source-specific quantity roles and accepted semantic definitions; profile discovery/qualification for bound | Read inventory; existing native config writes separate | No thermostat command from configuration reads or policy bounds; do not copy personal installer fields or access codes | Proven code/config contract; Unknown target equivalence; [M] system table and bound discussion, [G] `refreshSystem`, `SetSystemConfig`, [S] fields |

### Zones and remote-room observations

| Key: catalog element (planes) | Fact group / disposition | Provenance: family, driver owner and source path | Native evidence / qualification | SemReg field or service; current vs proposed | Target device / cluster / feature / attribute; admission | Mandatory composition gaps beyond G0 | Direction | Loss / withholding; candidate falsifier | Proven / Hypothesis / Unknown; exact evidence locator |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `thermal.service.zone` (control); `thermal.capability.read.zone` (control) | Zone presence / service identity / sensor assignment — C | controller/remote/G, discovery, `publishZones` | Zone assignment, room sensor mapping and remote assignment are distinct observations; Q? | `zone` and read capability exist; proposed binding needs explicit identity, not public zone name/index alone | T? / denied | Qualified presence, sparse-instance handling, sensor relationship, epoch and independent physical topology | Read metadata | No universal zone-to-circuit or zone-to-remote identity; falsifier: two service instances collapse to one key or sensor replacement retains old proof | Proven source structure; Hypothesis binding; [N] zones `0x0013`, `0x001C`, [G] `refreshZoneDiscovery`, `mappedRadioRoomStateForZoneLocked`, [S] services |
| `thermal.measurement.air_temperature` (planes undecided) | Zone room temperature — C | controller/G, `refreshState` | Local zones `0x000F` read as room temperature; Q? | Proposed `thermal.measurement.air_temperature` on `zone`; no accepted row in [F] | T? / denied | Room-specific FactKey, source sensor, units, freshness, target precision and unavailable handling | Read | Preserve distinction from outdoor and water; falsifier: room measurement published under outdoor FactKey | Proven source read; Hypothesis mapping; [N] zones `0x000F`, [M] zones table, [G] `refreshState`, [S] fields |
| `thermal.measurement.humidity` (planes undecided); `thermal.measurement.air_temperature` (planes undecided) | Zone and remote humidity / remote room temperature — C | controller/remote/G, slow config, radio refresh, `mappedRadioRoomStateForZoneLocked` | Current zone humidity read and remote fallback paths exist; connection and mapping required; Q? | Proposed `thermal.measurement.humidity` and `thermal.measurement.air_temperature` on `zone` with separate source identity | T? / denied | Qualified remote assignment, source preference/provenance, valid range and stale/disconnect behavior | Read | A connected remote is not automatically the zone sensor; falsifier: unassigned remote overwrites a zone observation | Proven code path; Hypothesis binding; [N] zones `0x0028`, [G] `refreshZoneSlowConfigFields`, `refreshRadioDevices`, `mappedRadioRoomStateForZoneLocked`, [S] fields |
| `thermal.setpoint.temperature_setpoint` (planes undecided) | Manual / effective / override zone setpoints — W | controller/G, slow config and publication | Driver uses primary `0x0022` and fallback `0x0014`; native catalog distinguishes manual from computed effective; holiday/quick-veto facts separate; Q? | `thermal.setpoint.temperature_setpoint` exists; no accepted selector/role binding in [F] | T? / denied | Preserve manual/effective/holiday/override roles, units, schedule/override precedence, limits and same-service identity | Read observations | Computed effective setpoint is not user-settable; quick-veto unit is unestablished in candidate write contract; do not normalize all roles into one writable target | Proven driver behavior and catalog distinction; Unknown lossless equivalence; [N] zones `0x0005`, `0x0008`, `0x0014`, `0x0022`, `0x0026`, [M] zones table, [G] `refreshZoneSlowConfigFields` |
| `thermal.mode.zone` (control) | Zone operating mode / preset — W | controller/G, `deriveZoneModeAndPreset` | Code derives off/auto/heat/cool plus schedule/manual/quickveto/away; public prose and code use differing derivation inputs; Q? | `thermal.mode.zone` allows auto/comfort/eco/off; no heat/cool/preset equivalence accepted | T? / denied | Family codebook, raw mode + special-function preservation, correct associated circuit and all unsupported symbols | Read derived | Manual is not comfort; away is not automatically eco; code defaults must not become new qualified facts | Proven derivation; Hypothesis native labels; Unknown semantic mapping; [N] zones and family enumerations, [M] Zone Mode Derivation, [G] `deriveZoneModeAndPreset`, `deriveManualOperatingMode`, [S] symbols |
| `thermal.action.state` (control) | Zone action / valve status — C | controller/G, `refreshState`, `deriveZoneHvacAction` | Valve status drives idle/heating/cooling projection with circuit type; Q? | Proposed `thermal.action.state` on `zone`; raw valve fact retained separately | T? / denied | Qualified valve meaning, actual action versus demand, associated circuit, Unknown raw states | Read derived | Valve open does not alone prove heat delivery; falsifier: open valve with no heating is published as qualified heating action | Proven code; Hypothesis action correspondence; [N] zones `0x0012`, [G] `deriveZoneHvacAction`, [S] action symbols |
| Absent from the catalog | Zone schedule / holiday / quick-veto lifecycle — W | controller/G, slow config and B555 schedule functions | Configuration dates, times, duration and schedules exposed; Q? | No schedule/window/preset lifecycle field in [S]; scalar temperature alone loses context | T? / denied | Calendar semantics, slot identity, override transitions, retained native source and separate effect evidence | Read inventory; native writes remain separate | No Matter schedule or override command inferred from a displayed preset or acknowledged native write | Proven functions; Unknown target correspondence; [G] `refreshZoneSlowConfigFields`, `refreshSchedules`, `SetZoneTimeProgram`, [N] zones and B524 calendar selectors |

### Circuits

| Key: catalog element (planes) | Fact group / disposition | Provenance: family, driver owner and source path | Native evidence / qualification | SemReg field or service; current vs proposed | Target device / cluster / feature / attribute; admission | Mandatory composition gaps beyond G0 | Direction | Loss / withholding; candidate falsifier | Proven / Hypothesis / Unknown; exact evidence locator |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `thermal.service.circuit` (planes undecided); `thermal.capability.read.circuit` (planes undecided) | Circuit service / type / cooling capability — C | controller/module/G, `refreshCircuits` | Type probe and cooling flag read; virtual native-water slot is not physical heating circuit; Q? | `circuit` / read capability exist; proposed identity binding only | T? / denied | Profile-specific presence, raw type vs capability, service identity and independently qualified ownership | Read metadata | Driver pseudo-circuit temperature heuristic is not native presence proof; falsifier: a raw temperature/status creates a physical circuit or type implies cooling without its flag | Proven driver behavior; Unknown generalized topology; [N] Circuits introduction and `0x0002`, `0x0006`, [G] `readDhwPseudoCircuitEvidence`, `refreshCircuits`, [S] services |
| `thermal.measurement.water_temperature` (planes undecided) | Circuit flow temperature — C | controller/G, `refreshCircuits` | Local circuits `0x0008` is circuit flow sensor observation; Q? | Proposed `thermal.measurement.water_temperature` on `circuit` | T? / denied | Per-circuit sensor FactKey, physical sensor qualification, units and freshness | Read | Never boiler return or system flow; falsifier: two circuit instances overwrite one FactKey or sensor role aliases boiler return | Proven read/catalog role; Hypothesis mapping; [N] circuits `0x0008`, [M] circuits table, [G] `refreshCircuits`, [S] fields |
| `thermal.setpoint.temperature_setpoint` (planes undecided) | Circuit flow setpoint — C | controller/G, `refreshCircuits` | Local circuits `0x0007` read-only state candidate; Q? | Proposed `thermal.setpoint.temperature_setpoint` only with explicit circuit-flow role; not zone operation | T? / denied | Qualified computed/requested role and per-circuit identity; target setpoint semantics Unknown | Read observation | No command route; falsifier: observed flow setpoint is treated as writable room target | Proven read; Hypothesis role/mapping; [N] circuits `0x0007`, [G] `refreshCircuits`, [S] setpoint and zone-operation service |
| Absent from the catalog | Circuit calculated-flow label — W | controller/G, `refreshCircuits` | Driver/prose read `0x0020` as f32 calculated flow; native catalog records a one-byte raw status; Q? | No defensible water-temperature mapping until conflict resolved | T? / denied | Correct width/codec, family context and semantic corroboration | Read raw evidence | Withhold temperature projection; raw status is not degrees Celsius | Proven source conflict; Unknown interpretation; [N] circuits `0x0020`, [M] `state.calculated_flow_temperature`, [G] `refreshCircuits` |
| `thermal.action.state` (control) | Circuit state — C | controller/G, `decodeCircuitStateToken` | `0x001E` state enumeration is naming-based Hypothesis, not correlated; unknown raw values retained as unknown tokens; Q? | Proposed `thermal.action.state` with qualified idle/heating/cooling/DHW correspondence | T? / denied | Native state correlation, circuit service, unmapped values, distinction from boiler state | Read derived | Falsifier: correlated circuit state disagrees with proposed enum or unsupported value becomes idle | Proven code; Hypothesis native and semantic meaning; [N] Circuit State Enum, [M] selector assignment note, [G] `decodeCircuitStateToken`, [S] action symbols |
| Absent from the catalog | Circuit pump status — W | controller/G, `refreshCircuits` | `0x001B` raw pump observation; nonzero-active is Hypothesis; Q? | No exact pump-status field in [S]; do not infer `thermal.status.operation` | T? / denied | Correlated circuit pump evidence and accepted semantic role | Read raw/derived | Separate from `0x001E`; cannot qualify boiler pump or system operation | Proven raw-source distinction; Hypothesis Boolean meaning; [N] circuits `0x001B`, [M] selector assignment, [G] `mergeBoilerMirrorFieldsFromSnapshots` |
| `thermal.measurement.humidity` (planes undecided) | Circuit humidity / dew point — C | controller/G, `refreshCircuits` | Separate humidity `0x0022` and dew-point `0x0023` reads; applicability depends on native configuration; Q? | Proposed `thermal.measurement.humidity`; air-temperature field only if a distinct dew-point role is accepted | T? / denied | Sensor role, cooling/room-control applicability, separate derived-temperature identity | Read | Dew point is not ambient temperature; falsifier: dew point replaces room temperature or disabled applicability yields qualified data | Proven reads; Hypothesis mapping; [N] Gate Conditions and circuit rows, [G] `refreshCircuits`, [S] fields |
| Absent from the catalog | Circuit curve / limits / influence / frost configuration — W | controller/G, `refreshCircuits` | Curve, min/max flow limits, summer limit, room influence, frost threshold read; Q? | No exact [S] configuration schema; scalar setpoint is insufficient for limits and curves | T? / denied | Role-specific fields, units, technical configuration scope; frost threshold is config rather than property | Read inventory | No installer/config mutation through generic thermostat writes; no room setpoint alias | Proven reads; Hypothesis menu correspondence where noted; [N] circuits `0x000F`, `0x0010`, `0x0012`, `0x0014`, `0x0015`, `0x001D`, [M] stale frost path note, [G] `refreshCircuits` |
| Absent from the catalog | Circuit mixer / pump counters — W | controller/G, `refreshCircuits` | Mixer position, pump hours and starts acquired; Q? | No exact mixer-position/counter fields in [S]; percent is not automatically `thermal.demand.level` | T? / denied | Counter units/reset semantics and mechanical position versus thermal demand | Read | Preserve native fields; do not substitute pump activity or position for heat demand | Proven reads; Unknown target/semantic correspondence; [N] circuits `0x0021`, `0x0024`, `0x0025`, [G] `refreshCircuits`, [S] fields |

### DHW, direct boiler boundaries and commands

| Key: catalog element (planes) | Fact group / disposition | Provenance: family, driver owner and source path | Native evidence / qualification | SemReg field or service; current vs proposed | Target device / cluster / feature / attribute; admission | Mandatory composition gaps beyond G0 | Direction | Loss / withholding; candidate falsifier | Proven / Hypothesis / Unknown; exact evidence locator |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `thermal.service.dhw` (planes undecided); `thermal.capability.read.dhw` (planes undecided) | DHW service presence / identity — C | controller/G, `refreshDHW` | Native DHW has its own presence predicate and service; Q? | `dhw` / read capability exist; proposed identity binding | T? / denied | Qualified presence result, distinct service identity, separation from virtual circuit and cylinders | Read metadata | Schema object or mirror is not presence proof; falsifier: wrong-width/failed predicate becomes absent or an independent physical cylinder | Proven native predicate contract; Hypothesis binding; [N] Native Domestic Hot Water introduction, [G] `refreshDHW`, [S] services |
| `thermal.measurement.water_temperature` (planes undecided) | DHW current temperature — C | controller/G, `refreshDHW` | Local DHW `0x0005`, read-only; Q? | Proposed `thermal.measurement.water_temperature` on `dhw`, role-qualified | T? / denied | DHW presence, sensor role, source freshness, nullable/invalid rules | Read | No alias with system cylinder top/bottom; falsifier: DHW mirror creates a second independent sensor | Proven read; Hypothesis mapping; [N] DHW `0x0005`, [M] DHW table, [G] `refreshDHW`, [S] fields |
| `thermal.setpoint.dhw_temperature_setpoint` (planes undecided) | DHW target temperature — C | controller/G, `refreshDHWSlowConfig` | Local DHW `0x0004` read observation; candidate native write reaction unconfirmed; Q? | Proposed `thermal.setpoint.dhw_temperature_setpoint` on `dhw`; no DHW write operation in [S] | T? / denied | Qualified target role, source-specific bounds, service identity and separate effect/command evidence | Read observation | Falsifier: observed target is accepted as a writable thermostat or zone operation | Proven read; Hypothesis mapping; [N] DHW `0x0004`, [G] `refreshDHWSlowConfig`, [S] operations |
| Absent from the catalog | DHW mode / special function / holiday schedule — W | controller/G, `deriveDhwModeAndPreset`, schedule functions | Operating mode and special-function observations have distinct widths/roles; code derives presets; Q? | No DHW mode, special-function or calendar definition in [S]; system mode cannot be reused by label | T? / denied | Native enum/width qualification, one-time load versus configured mode, schedule precedence, target mandatory behaviors Unknown | Read inventory; native schedule writes separate | Do not turn special-function mode into actual loading state, operation authority or target command | Proven code and catalog distinction; Hypothesis native candidate semantics; [N] DHW `0x0003`, `0x000D`, `0x000F`, [G] `deriveDhwModeAndPreset`, `SetDhwTimeProgram`, [S] services/operations |
| `thermal.measurement.water_temperature` (planes undecided) | Functional-module cylinder temperature — C | module/G, `readCylinderSnapshots`, `publishFM5Semantic` | Live decodable temperature required per instance; config-only replies cannot create cylinders; Q? | Proposed `thermal.measurement.water_temperature` on independently identified `dhw` context | T? / denied | Coherent FM5 interpretation, actual cylinder/service relationship, per-instance sensor role | Read | Preserve structural withdrawal versus transient retention; falsifier: config-only data creates a cylinder or stale data becomes a fresh sample | Proven publication rule; Hypothesis binding; [M] cylinders section, [G] `hasLiveCylinderEvidence`, `publishFM5Semantic`, [S] fields |
| Absent from the catalog | Cylinder max setpoint / hysteresis / charge offset — W | module/G, `readCylinderSnapshots` | Separate configuration quantities retained only with coherent cylinder evidence; Q? | No exact hysteresis/offset/limit binding in [S]; not interchangeable with DHW target | T? / denied | Configuration roles, absolute versus delta units, cylinder presence | Read inventory | No inferred heater capability, flow temperature or writable DHW target | Proven reads/publication; Unknown semantic equivalence; [M] cylinders table, [G] `readCylinderSnapshots`, [S] fields |
| `thermal.measurement.water_temperature` (planes undecided) | Direct-boiler flow / desired temperatures — C | boiler/G, `refreshBoilerStatusB509` | B509 flow, desired flow/DHW and configured max temperatures are separate candidate register meanings; Q? | Proposed `thermal.measurement.water_temperature` for flow; setpoint fields only after role qualification | T? / denied | Direct-boiler identity, correct selector/codec, distinct measurement/desired/limit roles | Read | Not controller system-flow or circuit-return evidence; falsifier: shared display name merges distinct selectors or limits become observed temperature | Proven driver reads; Hypothesis native/semantic correspondence; [B] Direct and Additional read candidates, [G] `refreshBoilerStatusB509`, [S] fields |
| `thermal.status.operation` (diagnostic); `thermal.action.state` (control); `thermal.status.fault` (diagnostic) | Boiler state / flame / demand / pump and diagnostics — W | boiler/G, `refreshBoilerStatusB509` | Candidate direct state number, flame/gas valve/pumps/DHW demand; separate counters and diagnostics; Q? | `thermal.status.operation`, `thermal.action.state`, `thermal.status.fault` exist; no accepted collapse of native diagnostics | T? / denied | Native codebook/sentinel semantics, fault coverage, independent boiler evidence and Unknown handling | Read | Flame/pump/off/maintenance are not universal fault or operation facts; do not equate modulation setpoint with measured demand | Proven code/catalog boundaries; Hypothesis native meanings; [B] Direct/Additional/Counter candidates, [G] `refreshBoilerStatusB509`, [S] symbols |
| `thermal.status.fault` (diagnostic) | Controller-mediated boiler faults / return / DHW status — U | controller/boiler/G, boiler refresh | Remote heat-source status/error layouts unverified; validated return and DHW raw-status source absent in [M]; Q? | No qualified `thermal.status.fault` or return-temperature binding supplied | T? / denied | Exact native response layout, correlated fault semantics and sensor role before any mapping | Read unavailable | Do not synthesize fault.clear, zero return temperature or DHW inactive from absent data | Unknown native/semantic evidence; [M] boiler section, [N] OP06 controller-mediated parameters, [G] `refreshBoilerStatusB524` |
| Absent from the catalog | Existing controller/circuit boiler mirrors — W | controller/boiler/G, `mergeBoilerMirrorFieldsFromSnapshots` | Driver still mirrors system flow and circuit state to boiler snapshot; circuit pump mirror is excluded; Q? | No independent boiler SemReg fact from these aliases; DHW mirrors retain original service provenance | T? / denied | Independent direct-boiler evidence and alias removal in owning driver scope | Read legacy mirrors | Exclude boiler/circuit aliasing from this inventory; do not promote `diagnostics.heatingStatusRaw` as boiler state | Proven current mirror; Unknown physical equivalence; [M] boiler boundary, [G] `mergeBoilerMirrorFieldsFromSnapshots`, `mergeBoilerDHWFieldsFromSnapshot` |
| `thermal.operation.set_temperature` (planes undecided); `thermal.operation.set_mode` (control) | Temperature / mode / schedule commands — W | controller/boiler/G, existing native write functions | Native config/schedule functions exist; inferred FLAGS and candidate encodings do not prove effect or accepted binding; Q? | [S] defines only `thermal.operation.set_temperature` on `zone` and `.set_mode` on `system`; neither establishes a driver operation route | T? / denied | Independent accepted operation binding, exact service/argument/effect, native limits, confirmation and full target behavior | Writes withheld from Matter | Observed setpoint/read capability never implies a writable thermostat; no new credentials, principal, permission or authorization checks | Proven definitions/functions; Unknown qualified operations; [S] operations, [N] candidate writes, [G] `SetSystemConfig`, `SetBoilerConfig`, `SetZoneTimeProgram`, `SetDhwTimeProgram` |

Energy totals, solar-only yield/collector services, ventilation and personal
installer data are outside this heating service slice. Their existence in the
same driver neither qualifies these rows nor establishes full target coverage.
In-scope ancillary pressure, humidity, configuration, counters and schedules
are retained above so representability gaps are visible rather than silently
relabelled as temperature, mode, demand or fault facts.

## Matter 1.6.1 target reconciliation

The adopted SDK is [go-fabric](https://github.com/thingfabric/go-fabric) on
**Matter 1.6.1**, as recorded in the [baseline](../SDK_BASELINE.md).
The checked-in lock, validator, mapping reference and hosted job remain legacy
Matter 1.7 artifacts pending owner-controlled replacement; they have not been
migrated. Any lock metadata below describes that retained legacy state only.
The [deferred ledger](../adoption/matter-161-deferred.md) separates Sensor
Electrical Alarm and Power Topology ElectricalCircuit deferrals from the
absent DEM PowerRangeAdjustment upstream snapshot gap.

This table applies to every existing source row and target search on this page.
**Changed** and **Unchanged** describe only the stated identity comparison;
**Unknown** retains uninspected differences. Reported source presence is Proven
only within the supplied graded inspection result, not independent replay here,
full normative-corpus inspection, native qualification or an accepted join.
Source qualification, direction, loss/withholding and incomplete mandatory
closure remain independent and unchanged. No row is deleted or promoted. In retained row text, locked target rules
mean unresolved requirements for the future reviewed adopted baseline, never
authority to publish against the legacy 1.7 model.

| Existing target references and row coverage | Adopted disposition and remaining evidence |
| --- | --- |
| Thermostat, heating/cooling, temperature and humidity searches | Unknown comparison → Thermostat revision 11 source presence; exact sensor targets, heating/cooling features and commands Unknown. |
| Water heater, hot water, pump, mixer/valve, solar/cylinder, counters and configuration searches | Unknown target definitions and joins; retain every system/zone/circuit/DHW/boiler/module row and its direction, loss and qualification. |
| Electrical Sensor / Power Topology / EPM; Descriptor and energy-management context | Changed Sensor/Topology to revision 1; unchanged EPM revision 3. DEM revision 4 source presence supplies no percent demand or native operation. |

For each candidate, obtain the retained Matter 1.6.1 normative device/cluster
corpus and inspect the adopted SDK definitions, referenced features, attributes,
commands, events, access, units, ranges, nullability and transitive mandatory
composition. Public [upstream source](https://github.com/thingfabric/go-fabric/tree/main)
locates the implementation; it does not supply the missing retained model corpus.
Reconcile generated behavior and accepted public semantic target evidence with
each native fact, direction, loss and falsifier. Do not substitute legacy
connectedhomeip samples or the sole EVSE current mapping for another family.
Actual lock migration and matching build/reporting evidence remain owner work.

Descriptor and Power Topology composition, PowerMode, NumberOfMeasurementTypes,
non-empty matching Accuracy and evidenced nullable ActivePower remain unresolved
for the electrical route. No full normative corpus, Linux arm64 build, accepted
production profile, conformance, certification or interoperability is established.
Native evidence and partial last-known-good
state, eBUS MCP compatibility and GraphQL parity remain unchanged.

## Manual contract cases and transition review

These are synthetic review cases, not executable tests or new runtime policy.
No interface or state transition is implemented here.

| Case | Current source behavior / boundary | Prospective binding disposition and falsifier | Source |
| --- | --- | --- | --- |
| Valid instantaneous outdoor observation, qualification still Unknown | Exact candidate exists; qualified use is prohibited | Retain native evidence; no endpoint. Allocating from a valid number alone falsifies the boundary | [F], [Q] |
| Rolling average has the same numeric value as instantaneous temperature | Aggregate remains withheld | Numeric equality must not erase window semantics | [F] `mappings[2]` |
| One circuit read fails while another field succeeds | Driver merges circuit fields non-destructively | Preserve partial last-known-good data and source/freshness; never zero missing fields or renew their receipt time | [G] `mergeCircuitSnapshotNonDestructive`, [M] native boundaries |
| One-byte circuit status arrives for the calculated-flow label | Native catalog contradicts old f32 projection | Keep raw evidence, withhold temperature; accepting raw status as Celsius falsifies mapping | [N] circuits `0x0020`, [G] `refreshCircuits` |
| Manual zone target equals effective target | Catalog roles remain different despite equality | No write support from either observed value; treating equality as identical capability falsifies role preservation | [N] zones `0x0014`, `0x0022`, [S] operations |
| Circuit pump runs while boiler pump does not | Circuit pump is not independent boiler evidence | No boiler pump/action fact from circuit observation | [M] selector assignment, [G] `mergeBoilerMirrorFieldsFromSnapshots` |
| FM5 acquisition degrades, then coherent absence arrives | Transient reason retains last coherent state; structural withdrawal clears affected structure | Distinguish retained data from current evidence and absence; config-only cylinder data cannot resurrect it | [M] solar/cylinders, [G] `publishFM5Semantic`, `applyFM5Acquisition` |
| Identity evidence is malformed, sparse matching, or directly conflicting | [Q] specifies reject-without-mutation, possible retention of existing direct proof, or atomic retirement respectively | These are qualification-contract transitions, not proof a current binding implements them; no supplied accepted proof exists to bootstrap from sparse input | [Q] `transition_contract` |

The source mapping [F] preserves receipt and evaluation as separate axes;
evaluation cannot replace receipt, and freshness uses elapsed monotonic time.
Future bindings must preserve native request/reply context, qualification,
evidence reference, asset/service/source identity, source epoch, driver
generation and semantic revision. They must expose loss/unavailability under
their accepted lifecycle contract, preserve usable partial state, and never
substitute another opcode, family, circuit or sensor when evidence is missing.
This binding-local review adds no application lifecycle contract to protocol or
type trees and changes no authentication/authorization behavior.

## Public evidence locators

Links use public `blob/main` destinations for inspection convenience. They are
not immutable qualification artifacts. This inventory was reviewed offline
against supplied source views; link checks establish matching repository/path
and cited content locally, not current network reachability or main freshness.

- [L] [Binding SDK lock](https://github.com/Project-Helianthus/helianthus-matterreg/blob/main/sdk/matter-sdk.lock.json): `sdk.data_model`, `target`, accepted profile pin and mapping owner.
- [D] [SDK baseline](https://github.com/Project-Helianthus/helianthus-matterreg/blob/main/docs/SDK_BASELINE.md): the pinned SDK and the hosted adapter job.
- [S] [SemReg thermal definitions](https://github.com/Project-Helianthus/helianthus-semreg/blob/main/semreg/v1/packs/thermal/definitions.go): `fields`, `services`, `capabilities`, `operations`.
- [N] [B524 register catalog](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/protocols/vaillant/ebus-vaillant-b524-register-map.md): system, native DHW, circuits, zones and family-specific evidence.
- [P] [B524 wire contract](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/protocols/vaillant/ebus-vaillant-b524.md): complete selectors, read-response correlation and inference limits on FLAGS.
- [B] [Direct boiler register catalog](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/protocols/vaillant/ebus-vaillant-b509-boiler-register-map.md): direct-boiler candidates and unresolved meanings.
- [M] [B524 semantic correspondence](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/architecture/b524-semantic-mapping.md): source/public-surface correspondence and explicit non-claims.
- [F] [Typed thermal mapping](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/architecture/fixtures/vaillant-semreg-thermal-map-v1.json): exact candidates, withholding, lifecycle and qualification.
- [Q] [Controller qualification gap](https://github.com/Project-Helianthus/helianthus-docs-ebus/blob/main/architecture/fixtures/vaillant-controller-qualification-v1.json): evidence status, permitted use and transition contract.
- [G] [Current gateway driver](https://github.com/Project-Helianthus/helianthus-gateway/blob/main/cmd/gateway/semantic_vaillant.go): functions named in each matrix row; code proves implementation shape, not native qualification.

Remaining parent acceptance includes full adopted target inventory, reconciled
mandatory composition and public target mappings, qualified native/service
bindings, accepted profile/build evidence, independent review and applicable
hosted checks. Physical/live-fabric acceptance is separate and is not performed
or authorized by this inventory. Document readability and offline link inspection
are not semantic, runtime, interoperability, certification or hardware validation.

## Domestic hot water and heat generator profiles

The values, their conversions and the declared values of both profiles are those
of the [Matter target](https://github.com/Project-Helianthus/helianthus-docs-semantic/blob/main/api/v1/targets/matter-1.6.1-v1.md).
A value or command that the target refuses requests no operation and changes no
attribute. A write or command succeeds when SemReg reports the value read back.

### Domestic hot water

`resource.domestic_hot_water` composes as Water Heater `0x050F` (revision 1). The
profile is `targets/clusters/waterheater/`. The root has Water Heater Management
`0x0094`, Water Heater Mode `0x009E` and Thermostat `0x0201` with HEAT. Identify
and the nested Power Source, Temperature Sensor, Device Energy Management and
Electrical Sensor device types are not mounted.

| Attribute | Element | Without a fact |
| --- | --- | --- |
| `HeaterTypes`, `HeatDemand`, `BoostState` | `thermal.dhw.heater_types`, `thermal.dhw.heat_demand`, `thermal.dhw.boost_state` | `Other`, no bit set, `Inactive` |
| `SupportedModes` | `thermal.mode.dhw_supported`, at least two entries | no endpoint |
| `CurrentMode` | `thermal.mode.dhw`, one of the supported modes | no endpoint |
| `LocalTemperature` | `thermal.measurement.dhw_temperature` | null |
| `OccupiedHeatingSetpoint` | `thermal.setpoint.dhw_temperature_setpoint` | no endpoint |
| `AbsMinHeatSetpointLimit`, `AbsMaxHeatSetpointLimit` | `thermal.dhw.setpoint_temperature_minimum`, `thermal.dhw.setpoint_temperature_maximum` of the setpoint record whose value is the setpoint | -50 and 150 degree Celsius |
| `SystemMode` | `thermal.mode.dhw`: `off` is Off, every other mode is Heat | no endpoint |

A circuit that publishes no heat source, no demand and no boost has an endpoint.
A published value always comes before these three rules, and a published empty set
gives a value with no bit set.

| Write or command | Operation |
| --- | --- |
| `OccupiedHeatingSetpoint`, `SetpointRaiseLower` | `thermal.operation.set_dhw_temperature`, with the limits as for a zone |
| `ChangeToMode` | `thermal.operation.set_dhw_mode`; the answer is `ChangeToModeResponse`, and a mode the circuit does not offer is refused in it |
| `SystemMode` | `thermal.operation.set_dhw_mode` with `off` or `auto`, where the circuit offers it |
| `Boost`, `CancelBoost` | `thermal.operation.set_dhw_boost` with `active` and the parameters of the request, or `inactive`; a tank percentage is refused |

### Heat generator

`resource.heat_generator` composes as Heat Pump `0x0309` (revision 1). The profile
is `targets/clusters/heatpump/`. The data model has no device type for a boiler
and no element tells a boiler from a heat pump, so every heat generator composes
as Heat Pump. The root has no cluster besides Descriptor. The parts belong to the
one resource. A generator that publishes its measured flow temperature has a
`flow_water_temperature` part. That part is the only one until the electrical
power, the electrical energy of the current day or a complete set of energy values
gives an attribute a value. A power that is already stale when it is first
published and an incomplete set bring no part beside it. The other parts then stay
while the generator publishes one of these, with null for a power or an energy
without a usable value. A generator that has the other parts before its first
usable flow keeps them beside it only where one of these has given an attribute a
value and the generator has published one of them since. Parts that have only
served null go when the flow comes. This rule also holds after the flow
measurement has ended: a generator that then has none of the other parts has no
endpoint. The `device_energy_management` part is there only while the generator
publishes every one of `energy.esa.type`, `.can_generate`, `.state`,
`.minimum_power`, `.maximum_power` and `.opt_out`, the two powers with a stated
direction. It goes when one of them is no longer published and comes back with
the number it had.

| Placement | Device type | Mounted clusters and features |
| --- | --- | --- |
| `power_source` | Power Source `0x0011` | Power Source with WIRED; Descriptor with TAGLIST and the tag Grid |
| `device_energy_management` | Device Energy Management `0x050D` | Device Energy Management with PA |
| `electrical_sensor` | Electrical Sensor `0x0510` | Electrical Power Measurement with ALTC; Electrical Energy Measurement with IMPE and PERE; Power Topology with TREE |
| `flow_water_temperature` | Temperature Sensor `0x0302` | Temperature Measurement; Identify; Descriptor with TAGLIST and the tag Common Number One, labelled `Flow water temperature` |

| Attribute | Element | Without a fact |
| --- | --- | --- |
| `MeasuredValue` | `thermal.measurement.heat_generator_flow_temperature` | see [Measured flow water temperature](#measured-flow-water-temperature) |
| `ActivePower` | `thermal.measurement.electrical_power` | null |
| `PeriodicEnergyImported` | `thermal.energy.electrical_consumed` of the current day | null |
| `EsaType`, `EsaCanGenerate`, `EsaState`, `AbsMinPower`, `AbsMaxPower`, `OptOutState` | `energy.esa.type`, `.can_generate`, `.state`, `.minimum_power`, `.maximum_power`, `.opt_out` | no `device_energy_management` part |
| `PowerAdjustmentCapability` | `energy.esa.adjustment_*`, one entry per adjustment range | null |

The Power Source values, the accuracy entries, and `Voltage` and `ActiveCurrent`
as null are declared by the target. `EndpointList` names the endpoints of the
heat pump.

The day of `PeriodicEnergyImported` starts at midnight in the time zone of the one
meter that measures the generator, `equipment.time.timezone`, and ends at the time
of the observation. A time zone is read as a name of the time zone database, an
offset such as `+02:00`, or a duration such as `PT2H`. Without one meter, a time
zone and an observation time on `clock.utc` the attribute is null.

`PowerAdjustRequest` and `CancelPowerAdjustRequest` use
`energy.operation.adjust_power`. A request that no entry admits, or whose cause
the opt-out state does not permit, is refused with `CONSTRAINT_ERROR`.

**Energy subject.** The `energy.esa.*` elements are keyed by
`energy.dimension.subject`. The SemReg catalog gives that dimension the role of a
resource. It names no resource kind for it and no relation from a heat generator
to another energy subject. The profile therefore reads these values only where the
subject is the heat generator itself. A generator whose energy values have another
subject has no `device_energy_management` part.

**Requirement not met.** The device type requires a Device Energy Management
part. A heat pump that does not publish every `energy.esa.*` value named above has
none and does not conform. As for every resource, a generator that has no endpoint
yet gets none while it publishes no value of the profile. Once its flow measurement
has begun, a lost sample alone does not remove the endpoint: the Temperature Sensor
stays and serves null while no record says that the source path has ended. A refused
input, a withdrawal, the end of the path, an absent generator and a partial cut each
have their own row in the table under
[Measured flow water temperature](#measured-flow-water-temperature). A generator
with its flow temperature alone has none of the mandatory Power Source, Electrical
Sensor and Device Energy Management parts, and does not conform either (Device
Library, 14.5.6).

#### Measured flow water temperature

**Mapping.** `MeasuredValue` (`0x0402` / `0x0000`) reads
`thermal.measurement.heat_generator_flow_temperature` of
`helianthus.pack.thermal` `1.0.0`. The one dimension of the fact key,
`thermal.dimension.heat_generator`, names the generator of the endpoint. No other
element, no other generator and no resource the generator contains feeds it: not
the return temperature, a setpoint, a circuit, hot water or store temperature.
The value is K × 100 − 27315, to the nearest hundredth of a degree Celsius and to
the even one of two that are equally near. 318.15 K reads 4500.

`MinMeasuredValue` and `MaxMeasuredValue` are null and `Tolerance` is not served,
because no element states the range or the tolerance of the sensor. The part takes
no write and no command of the equipment. Identify is the SDK's own; `IdentifyType`
is None.

**Loss.** The rounding loses at most 0.005 °C. The exact value and its lineage stay
in SemReg.

**Lifecycle.** The bridge keeps for each generator whether the measurement has
begun, the source path of its last usable value and whether its other parts have
had a value, the last also before the measurement begins, while it runs. The path
is the asset, the source, its epoch, the driver generation and the binding of the
observation. A generator with the same identity in another asset has a measurement
of its own: it takes neither the value nor the path of the first, and the other
parts of the first bring it none.

| The cut has | The part | `MeasuredValue` |
| --- | --- | --- |
| one usable value | comes, or stays | the value |
| no usable value, and no record that the path has ended | stays where the measurement has begun | null |
| no usable value, and a record that the path has ended | goes | |
| no usable value, and on the path of the last usable value only withdrawn candidates | goes | |
| withdrawn candidates on other paths alone | as for no usable value | null while the part stays |
| a conflict, several usable candidates, or a current value that is not valid or not representable | stays as it is; the report names the refusal | the last one served |
| a usable candidate beside one whose evaluation does not match, or beside one that only its validity keeps from being usable | stays as it is; the report names the refusal | the last one served |
| no generator | goes with the endpoint | |
| no snapshot of the generator's asset, in a partial cut | goes with the endpoint; the measurement, its path and its last value are kept | |

What a usable value is, [Current values from a SemReg lens](current-evaluation.md)
states. A reading that its owner publishes as `candidate` is not one. Neither is a
value with a declared origin, which a document states and no device observed: the
bridge leaves it out here, whatever its assertion. A conflict that SemReg reports
between it and an observation is still a conflict. No usable value is no fact, no
candidate, or one that is not fresh, not available or not eligible, whatever its
validity. An expired candidate on another path does not prevent the end that a
withdrawal states.

The path has ended where the snapshot of its asset in the same cut has one of
these records: the source epoch is retired or another epoch of the source is
current, the driver generation is fenced, or the identity link of the binding is
withdrawn. The end of any other path changes nothing. A usable value on a new path
in the cut that ends the old one keeps the part. A cut that cannot be read or does
not validate changes nothing.

A partial cut that leaves the asset of the generator out says nothing of the
measurement or of the other parts. When the asset is back without a value, the
part is there again with null, unless that cut states the end of the path. When it is back with a refused
input, the part is there again with the value it served last. In a complete cut without the
asset there is no generator, and the measurement has ended.

A part whose measurement has ended comes back only with a new usable value, and
with the number it had. A generator that had only this part goes and comes with it. After a
restart the measurement begins again with the first usable value.

**Limits of this reading.** A refused input leaves this one part as it is; the
target refuses the whole document. A record that is not in the cut proves nothing.
Where the fact is taken out of the graph on a path that stays current, or where the
records of an ended path have left the graph before the bridge reads it again, the
part stays with null until a listed end, a new value or the withdrawal of the
generator.

### Both kinds

Two or more endpoints of one device type under the Aggregator each carry a Common
Number tag, numbered from 1 in the order of the resource identities.

**Not served.** The Boost and power adjustment events, Device Energy Management
Mode, the optional Thermostat of a heat pump and the periodic energy event.

**Folds and loss.** The target names no fold for either kind and the profiles
declare none. Compressor and refrigerant circuit members of a heat generator are
relations the target does not adopt (`matter.relation_construct_not_adopted.v1`,
identity loss); their values stay in SemReg, MCP and GraphQL.

**Level.** The composition and the operations are shown by the node tests with
synthetic input. No hardware run is recorded.
