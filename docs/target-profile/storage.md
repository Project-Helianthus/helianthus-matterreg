# Storage source coverage for the Matter target inventory

This binding-local inventory advances [issue #9](https://github.com/Project-Helianthus/helianthus-matterreg/issues/9) as a partial source-side slice of [parent #8](https://github.com/Project-Helianthus/helianthus-matterreg/issues/8). It cannot close the parent or release M42/M43. Full adopted-corpus target verification remains open. Nothing here is stable before Helianthus 1.0.

This document inventories existing public native evidence and candidate semantic correspondence. It creates no native fact, adapter, universal target mapping, runtime endpoint, profile admission, acquisition or command. Binding coverage belongs here; protocol-neutral contracts remain with SemReg, native contracts with their driver documentation, and accepted Matter mappings with the public semantic documentation owner. No authentication, principal or permission interface is introduced.

## Evidence and target boundary

Evidence labels are independent of qualification: **Proven** means a cited source explicitly defines the stated bounded behavior; **Hypothesis** means a proposed correspondence awaiting evidence; **Unknown** means required source or target evidence was not inspected. None means hardware qualification, interoperability or certification.

The legacy [reviewed lock][lock] still records data-model version **1.7** and these **lock metadata**, not an inspected full schema:

| Lock key | Explicit metadata |
| --- | --- |
| `target.device_type` | Electrical Sensor, `0x0510`, revision 2 |
| `target.power_topology_cluster` | Power Topology, `0x009C`, revision 2 |
| `target.electrical_power_measurement_cluster` | Electrical Power Measurement, `0x0090`, revision 3 |
| `target.active_current_attribute` | ActiveCurrent, `0x0005`, optional |

These metadata do not identify a battery target, battery feature set, SOC attribute, energy attribute, voltage attribute or status attribute. Their support is **Unknown**, not disproven. They name no battery mapping. A battery must not inherit Electrical Sensor admission from the EVSE slice. The actual mapping payload and complete adopted normative schema were not supplied.

The following codes apply to **every matrix row**, including unavailable rows:

- **U**: target device type / cluster / feature / attribute correspondence is **Unknown**. No numeric target claim beyond the lock metadata above. For pack current, ActiveCurrent is only an investigation lead; its optional lock entry proves no battery applicability, DC feature, sign convention or unit conversion.
- **G**: mandatory composition evidence is missing: a battery-appropriate device composition, exact feature and attribute rules, nullability, units, accuracy, topology and identity continuity. For the currently described Electrical Sensor route, these inventories additionally record as required: evidenced Descriptor, Power Topology, Electrical Power Measurement, non-unknown PowerMode, positive NumberOfMeasurementTypes, nonempty matching Accuracy and nullable ActivePower. This is a record of this repository, not independent verification of SDK mandates.
- **A**: this inventory does not admit the row. The mark names no check in the code: the bridge composes endpoints from the profiles of `targets/catalog`, behind the publication rule. Complete source facts or a passing sample build do not change the mark.

## Source-side matrix

All semantic IDs below belong to `helianthus.pack.storage`, version `1.1.0`, as defined in [storage definitions][semreg]. `pack`, `cell`, and `interface` mean `storage.service.pack`, `storage.service.cell`, and `storage.service.interface`; read capabilities exist in that source, but their existence proves no driver wiring. **Candidate** is a proposed representability relationship, not current publication. **Supported** below describes only an existing bounded native projection. Read direction means observation toward a possible binding, never a request entitlement. Every row explicitly retains U, G and A.

Each row's first column is its key: the catalog element and the element's
planes from the docs-semantic element catalog. The family, driver owner,
profile and source path are provenance, not part of the key. A row without a
catalog element says so in its key cell.

| Key: catalog element (planes) | Provenance: family / driver owner and source path | Native evidence and qualification | SemReg field / service; coverage disposition | Target type / cluster / feature / attribute | Mandatory composition gaps | Direction | Loss / withholding reason; concrete candidate falsifier | Proven / Hypothesis / Unknown | Production admission; exact public evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `storage.state.soc` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Revision-qualified offline projection, not hardware qualification: SOC low byte, 0–100 percent | Candidate `storage.state.soc` / pack | U | G; pack identity and percentage encoding | Read | No target encoding established. Falsifier: source percentage interpreted as a 0–1 fraction without a documented conversion | Native Proven; semantic Hypothesis; target Unknown | A; [native contract, Typed read-only fields][growatt], [typed decoder, SOCPercent][typed], [fields][semreg] |
| `storage.state.soh` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | No typed SOH member in this bounded subset | Unavailable here: `storage.state.soh` / pack exists semantically | U | G; exact native SOH evidence | Read only if later evidenced | SOC, capacity ratio and cycle count do not establish SOH; no inferred percentage | Native Unknown outside subset; semantic definition Proven; target Unknown | A; [typed status members][typed], [fields][semreg] |
| `storage.pack.voltage` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Pack voltage unsigned, 10 mV units; offline only | Candidate `storage.pack.voltage` / pack | U | G; accuracy and electrical scope | Read | Falsifier: scaling as 0.1 V instead of 0.01 V, or treating pack voltage as cell voltage | Native Proven; semantic Hypothesis; target Unknown | A; [Typed read-only fields][growatt], [PackVoltageVolts][typed], [fields][semreg] |
| `storage.pack.current` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Signed pack current, 10 mA units; offline only | Candidate `storage.pack.current` / pack | U; ActiveCurrent lead only | G; DC applicability and sign interpretation | Read | Falsifier: negative two’s-complement current becomes positive, or charge direction is invented from sign | Native Proven; semantic Hypothesis; target Unknown | A; [Typed read-only fields][growatt], [PackCurrentAmps][typed], [fields][semreg] |
| `storage.pack.power` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | No typed measured pack-power member | Withheld `storage.pack.power` / pack | U | G; measured or explicitly contracted derived power | Read | Voltage times current would create a derived fact without accuracy, sampling or derivation contract | Native measured power unavailable in subset; derivation Hypothesis; target Unknown | A; [typed status members][typed], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Remaining and full-charge capacities, 10 mAh units | Supported native projection; semantic mapping withheld, no exact remaining/full-capacity field listed | U | G; capacity meaning and lifecycle | Read | `storage.capacity.charge` / pack is not proven to mean either remaining or full capacity; no silent relabeling | Native Proven; semantic correspondence Unknown; target Unknown | A; [Typed read-only fields][growatt], [RemainingCapacityAmpHours / FullChargeCapacityAmpHours][typed], [fields][semreg] |
| `storage.capacity.charge` (energy); `storage.capacity.discharge` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Cumulative charge/discharge capacities, 0.1 Ah units | Candidate `storage.capacity.charge`, `storage.capacity.discharge` / pack | U | G; accumulation interval, reset and identity continuity | Read | Ampere-hours are not kilowatt-hours. Falsifier: cumulative counter resets silently change meaning, or Ah is relabeled kWh | Native Proven; semantic Hypothesis pending counter contract; target Unknown | A; [Typed read-only fields][growatt], [CumulativeChargeAmpHours / CumulativeDischargeAmpHours][typed], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Current-cycle charge capacity, 0.1 Ah | Supported native projection; withheld from cumulative capacity fields | U | G; explicit cycle boundary | Read | Cycle-local and cumulative quantities cannot share a key without an interval contract | Native Proven; semantic correspondence Unknown; target Unknown | A; [CurrentCycleChargeAmpHours][typed], [Typed read-only fields][growatt], [fields][semreg] |
| `storage.energy.charged` (energy); `storage.energy.discharged` (energy) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | No typed charged/discharged energy in kWh | Unavailable here: `storage.energy.charged`, `storage.energy.discharged` / pack | U | G; independent energy measurement or derivation contract | Read only if evidenced | Charge capacity is not energy; voltage multiplication/integration is not established by these sources | Native energy Unknown outside subset; semantic definition Proven; target Unknown | A; [typed status members][typed], [fields][semreg] |
| `storage.temperature.pack` (diagnostic) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Signed temperature in Celsius, bounded -127 through 127 | Candidate `storage.temperature.pack` / pack; no cell temperature claim | U | G; sensor location evidence | Read | Falsifier: temperature is a different sensor scope; native generic TemperatureCelsius alone does not prove pack location | Native Proven; pack scope Hypothesis; target Unknown | A; [Typed read-only fields][growatt], [TemperatureCelsius][typed], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Average cell voltage in mV | Supported native projection; no exact average-cell field in listed pack | U | G; average population and missing cell values | Read | Average cannot substitute `storage.cell.voltage_minimum` or `storage.cell.voltage_maximum` | Native Proven; semantic correspondence Unknown; target Unknown | A; [AverageCellVoltageVolts][typed], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Floating pack voltage, 0.1 V | Supported native projection; withheld from measured pack voltage | U | G; distinction from instantaneous voltage | Read | No evidence that this value is interchangeable with `storage.pack.voltage` | Native Proven; semantic correspondence Unknown; target Unknown | A; [FloatingPackVoltageVolts][typed], [Typed read-only fields][growatt], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Unsigned cycle count and continuous charge seconds | Supported native projection; no exact listed SemReg fields | U | G; cycle/time semantics and reset scope | Read | Counts and elapsed seconds are neither energy nor SOC | Native Proven; semantic correspondence Unknown; target Unknown | A; [CycleCount / ContinuousChargeSeconds][typed], [fields][semreg] |
| `storage.status.operating` (diagnostic) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Native soft-starting / standby / charging / discharging; offline only; encoding discrepancy below | Withheld candidate `storage.status.operating` / pack: active / idle / standby | U | G; explicit enum correspondence and validation reconciliation | Read | Falsifier: soft-starting collapses into idle or charge/discharge direction is lost without native retention; reserved low bits accepted despite documentary rejection | Native states Proven; validation disputed; semantic Hypothesis; target Unknown | A; [Typed read-only fields][growatt], [growattBMSOperatingState][typed], [fields][semreg] |
| `storage.status.alarm` (diagnostic); `storage.status.protection` (diagnostic); `storage.status.warning` (diagnostic) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Warnings, errors and company-specific statuses remain opaque | Withheld `storage.status.alarm`, `.protection`, `.warning` (full `storage.status` prefix); pack | U | G; exact native bit meanings and dimensions | Read | Opaque zero is not alarm-clear; protection and warning are not operating state; no guessed decode | Native retention Proven; semantic correspondence Unknown; target Unknown | A; [Values and unknown retention / Typed read-only fields][growatt], [fields][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | Revision, software/gauge versions, company/generation, raw slices | Supported evidence context; not a storage measurement/service identity adapter | U | G; complete revision tuple and explicit topology continuity | Read | Readability, vendor code or version alone cannot qualify; preserve raw slice order and offsets | Native Proven; semantic identity binding Unknown; target Unknown | A; [Offline identity tuple / MCP native observation projection][growatt], [NativeObservation][typed] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_multigroup.go` | Opt-in diagnostic: reported battery/group words after valid base | Supported native diagnostic; repeated pack/service binding withheld | U | G; explicit stable pack identity across observations | Read | Group word is not a selector or discovery key; stateless decoder proves no lifecycle continuity | Native Proven; repeated semantic identity Unknown; target Unknown | A; [Opt-in fixed multi-group diagnostic / Pack topology][growatt], [DecodeGrowattBMSMultiGroupDiagnostic][multi] |
| `storage.service.cell` (physical, energy, diagnostic); `storage.capability.read.cell` (physical, energy, diagnostic) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_multigroup.go` | Two fixed blocks of sixteen cell-voltage mV words, with raw offsets | Supported native diagnostic; candidate read.cell service; extrema fields withheld | U | G; cell identity, population completeness and aggregation contract | Read | No listed arbitrary per-cell voltage field. Falsifier for cell-service association: block ordinal is used as pack identity or missing cells silently renumber others; extrema need an explicit derivation contract | Native Proven; cell service Hypothesis; target Unknown | A; [Opt-in fixed multi-group diagnostic][growatt], [CellVoltageGroups / RawSlices][multi], [fields and services][semreg] |
| Absent from the catalog | Growatt RS-485 / modbusreg, `growatt_bms_rs485_multigroup.go` | Native sixteen off/on balance bits, raw word retained | Supported native diagnostic; semantic status mapping withheld | U | G; exact balance-to-status meaning | Read | Balance bit is neither protection status, health nor active-balancer command authority | Native Proven; semantic correspondence Unknown; target Unknown | A; [Opt-in fixed multi-group diagnostic][growatt], [NativeBalanceStates][multi], [fields][semreg] |
| `storage.limit.charge_power` (energy, control); `storage.limit.discharge_power` (energy, control); `storage.temperature.cell` (diagnostic) | Growatt RS-485 / modbusreg, `growatt_bms_rs485_typed.go` | No typed charge/discharge power limits or cell temperature in subset | Unavailable here: `storage.limit.charge_power`, `storage.limit.discharge_power` / interface; `storage.temperature.cell` / cell | U | G; exact native definitions and scope | Read only if evidenced | Semantic field availability establishes no native value and no write path | Native Unknown outside subset; semantic definition Proven; target Unknown | A; [typed status members][typed], [fields][semreg] |
| `storage.operation.set_charge_limit` (energy, control); `storage.operation.set_discharge_limit` (energy, control) | Growatt RS-485 / modbusreg, typed and diagnostic sources | OutboundAllowed is false; native contract enumerates no command | Withheld `storage.operation.set_charge_limit`, `storage.operation.set_discharge_limit` / interface | U | G; separate exact native operation contract | No outbound operation | Read observations and semantic operation definitions never imply command support | Native no-authority boundary Proven; target Unknown | A; [Writes and controls][growatt], [OutboundAllowed][typed], [OutboundAllowed][multi], [operations][semreg] |
| `storage.state.soc` (energy); `storage.state.soh` (energy) | LUNA optional battery group / documentary native owner, docs-modbus `protocols/huawei/inverter-battery-readonly-v1.md` | SOC/SOH registers, scales and identity Unknown; no qualified profile | Unavailable: potential `storage.state.soc`, `storage.state.soh` / pack are definitions only | U | G; pinned native map and identity/monitoring evidence | No acquisition; possible future read | No decoder or emitted facts; absent optional group is Unknown, never zero | Documentary disposition Proven; native values Unknown; target Unknown | A; [Evidence status / LUNA decision rows][luna], [fields][semreg] |
| `storage.energy.charged` (energy); `storage.energy.discharged` (energy); `storage.capacity.charge` (energy); `storage.capacity.discharge` (energy) | LUNA optional battery group / same documentary owner and path | Energy/capacity map Unknown | Unavailable: potential energy and capacity fields / pack | U | G; units, interval, resets and exact monitoring map | No acquisition | Parent inverter or child inventory cannot supply battery energy identity | Disposition Proven; native/semantic correspondence Unknown; target Unknown | A; [Detection contract / Optional groups][luna], [fields][semreg] |
| `storage.pack.voltage` (energy); `storage.pack.current` (energy); `storage.pack.power` (energy); `storage.temperature.pack` (diagnostic) | LUNA optional battery group / same documentary owner and path | Electrical/temperature map Unknown | Unavailable: potential pack voltage/current/power and temperature fields | U | G; exact native encodings and sensor scopes | No acquisition | No register inferred from another Huawei class | Disposition Proven; native/semantic correspondence Unknown; target Unknown | A; [Scope / Evidence status][luna], [fields][semreg] |
| `storage.status.alarm` (diagnostic); `storage.status.operating` (diagnostic); `storage.status.protection` (diagnostic); `storage.status.warning` (diagnostic); `storage.operation.set_charge_limit` (energy, control); `storage.operation.set_discharge_limit` (energy, control) | LUNA optional battery group / same documentary owner and path | Status and command map Unknown; writes default denied | Unavailable status fields; operations withheld | U | G; native monitoring contract; separate operation contract for any future write | No acquisition or write | Optional exception does not negate identified parent; retain last-known-good only where a future profile permits | Disposition Proven; actual native support Unknown; target Unknown | A; [Optional groups / Safety / Reopen requirements][luna], [fields and operations][semreg] |
| `storage.state.soc` (energy); `storage.state.soh` (energy) | CAN battery / named canbusreg owner; source path not supplied | SOC/SOH evidence and qualification Unknown | Unavailable for assessment: potential state fields / pack | U | G; public native contract, exact owner file, identity and decoder evidence | Unknown; no authority created | Missing source is not absent support; no brand, frame or scale inferred | Native/semantic correspondence/target Unknown | A; no exact public native file locator supplied; [semantic definitions only][semreg] |
| `storage.energy.charged` (energy); `storage.energy.discharged` (energy); `storage.capacity.charge` (energy); `storage.capacity.discharge` (energy) | CAN battery / named canbusreg owner; source path not supplied | Energy/capacity evidence and qualification Unknown | Unavailable for assessment: potential energy/capacity fields / pack | U | G; units, counters and reset evidence plus native contract | Unknown; no authority created | No Ah/kWh equivalence or CAN observation invented | Native/semantic correspondence/target Unknown | A; native locator unavailable; [semantic definitions only][semreg] |
| `storage.pack.voltage` (energy); `storage.pack.current` (energy); `storage.pack.power` (energy); `storage.cell.voltage_maximum` (energy); `storage.cell.voltage_minimum` (energy); `storage.temperature.pack` (diagnostic); `storage.temperature.cell` (diagnostic) | CAN battery / named canbusreg owner; source path not supplied | Electrical, cell and temperature evidence/qualification Unknown | Unavailable for assessment: potential pack/cell fields and services | U | G; electrical scope, topology and exact native evidence | Unknown; no authority created | Cannot conclude either supported or unsupported hardware from missing views | Native/semantic correspondence/target Unknown | A; native locator unavailable; [semantic definitions only][semreg] |
| `storage.status.alarm` (diagnostic); `storage.status.operating` (diagnostic); `storage.status.protection` (diagnostic); `storage.status.warning` (diagnostic); `storage.limit.charge_power` (energy, control); `storage.limit.discharge_power` (energy, control) | CAN battery / named canbusreg owner; source path not supplied | Status, limits and command evidence/qualification Unknown | Unavailable for assessment: status/limit fields; command correspondence withheld | U | G; native states, limits and separate operation contract | Unknown; no outbound operation inferred | Observation must never imply write capability; obtain named owner source before mapping | Native/semantic correspondence/target Unknown | A; native locator unavailable; [semantic definitions only][semreg] |

“Unavailable here” is a bounded inventory result, never a universal native or Matter negative-support claim. The CAN owner is named only as canbusreg: no source filename, repository spelling, family applicability or native contract was supplied. An exact public native locator is a remaining blocker, rather than a fabricated link.

## Current behavior versus proposed correspondence

Current Growatt code decodes a complete bounded base observation, retains native evidence, and separately evaluates the opt-in diagnostic. It does not acquire data, merge repeated packs, or expose these proposed SemReg/Matter relationships. A failed diagnostic yields no partial diagnostic and does not erase qualified base telemetry. A future lifecycle consumer must reject missing, duplicate, changing or contradictory repeated identity without renumbering survivors or discarding unaffected last-known-good state. The native document requires MCP projections to retain exact native slices; this inventory adds no interface and claims no implemented MCP/GraphQL adapter or parity result. Any future adapter must preserve native evidence and equivalent facts and withholding across both surfaces.

There is a source discrepancy requiring reconciliation before the operating-state candidate can be accepted: the native document says other state encodings reject, but the typed decoder checks the high byte and then switches on `bits & 0x03`. Extra low-byte bits can therefore be masked. The typed base keeps the balance word opaque; the separately qualified diagnostic interprets that word. Neither distinction justifies broadening base telemetry or changing unowned code here.

Manual synthetic claim review (reasoned examples, not executed decoder tests):

| Synthetic case | Source-backed current behavior or proposed withholding |
| --- | --- |
| A SOC of 50 percent | Candidate percentage remains 50 percent; target encoding Unknown, not assumed 0.5 |
| A negative signed pack-current word | Current decoder uses signed conversion; polarity meaning still needs evidence |
| Cumulative capacity of 12 Ah | Capacity remains Ah; no 12 kWh energy fact |
| Missing one fixed diagnostic block after a valid base | Diagnostic rejects; valid base telemetry remains independently available |
| Native soft-starting or reserved low state bit | Preserve native state; no accepted semantic collapse; reserved-bit behavior is disputed as described above |
| Absent or excepting optional LUNA group | Documentary contract withholds values, never substitutes zero or disqualifies an identified parent solely for that exception |
| CAN owner has no supplied source | Unknown, no negative hardware-support claim and no constructed facts |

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
| Electrical Sensor / Power Topology / EPM; pack current, voltage and power leads | Changed Sensor/Topology to revision 1; unchanged EPM revision 3; optional ActiveCurrent remains only a lead. DC, sign, scope and mandatory closure Unknown. |
| Battery, Storage, Power Source, StateOfCharge; SOC/SOH, cell and pack status, capacity, limits, temperature, identity | Unknown target correspondence; no battery target, feature or attribute inferred. Native RS-485, optional battery and unavailable CAN rows retained. |
| Energy, counters and storage/energy-management operations | Unknown joins; EEM revision 2 and DEM revision 4 source presence does not supply Ah-to-energy conversion, lifecycle, limits or command authority. |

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

[lock]: https://github.com/Project-Helianthus/helianthus-matterreg/blob/main/sdk/matter-sdk.lock.json
[semreg]: https://github.com/Project-Helianthus/helianthus-semreg/blob/main/semreg/v1/packs/storage/definitions.go
[typed]: https://github.com/Project-Helianthus/helianthus-modbusreg/blob/main/growatt_bms_rs485_typed.go
[multi]: https://github.com/Project-Helianthus/helianthus-modbusreg/blob/main/growatt_bms_rs485_multigroup.go
[growatt]: https://github.com/Project-Helianthus/helianthus-docs-modbus/blob/main/protocols/growatt/bms-rs485-1xsxxp-v202.md
[luna]: https://github.com/Project-Helianthus/helianthus-docs-modbus/blob/main/protocols/huawei/inverter-battery-readonly-v1.md

Separately obtain the exact public CAN battery owner contract and implementation,
reconcile the Growatt state-validation discrepancy, and provide explicit semantic
adapter, identity, counter-reset and lifecycle evidence. Optional battery
reopening still needs a vendor definition version, synthetic/public identity
and monitoring fixtures, negative overlap evidence and a revised native
applicability contract. No new native profile or qualification is supplied.

## Battery Storage profile

`resource.battery_pack` composes as Battery Storage `0x0018` (revision 2). The
profile is `targets/clusters/batterystorage/`. A battery and a storage system
have no endpoint of their own, so a pack appears once. The root has no cluster
besides Descriptor. The parts belong to the one resource.

| Part role | Device type | Mounted clusters and features |
| --- | --- | --- |
| `power_source_1` | Power Source `0x0011` | Power Source with WIRED |
| `power_source_2` | Power Source `0x0011` | Power Source with BAT and RECHG |
| `electrical_sensor_1` | Electrical Sensor `0x0510` | Electrical Power Measurement with ALTC; Electrical Energy Measurement with EXPE and CUME; Power Topology with TREE |
| `electrical_sensor_2` | Electrical Sensor `0x0510` | Electrical Power Measurement with DIRC; Electrical Energy Measurement with IMPE, EXPE and CUME; Power Topology with TREE |
| `device_energy_management` | Device Energy Management `0x050D` | Device Energy Management with PA |

The `device_energy_management` part is there only while the pack publishes every
one of `energy.esa.type`, `.can_generate`, `.state`, `.minimum_power`,
`.maximum_power` and `.opt_out`, the two powers with a stated direction. It goes
when one of them is no longer published and comes back with the number it had.

The sensors and the power sources carry the Common Number tags 1 and 2. Identify,
Solar Power and Temperature Sensor are not mounted.

| Attribute | Element | Without a fact |
| --- | --- | --- |
| `BatPercentRemaining` | `storage.state.soc` | null |
| `BatVoltage`, `BatChargingCurrent` | `equipment.power.battery_voltage`, `.battery_charging_current` | null |
| `BatTimeRemaining`, `BatTimeToFullCharge`, in seconds | `storage.state.time_remaining`, `.time_to_full` of the pack; where the pack publishes none, `equipment.power.battery_time_remaining`, `.battery_time_to_full` | null |
| `BatCapacity` | `equipment.power.battery_capacity` | attribute not served |
| `BatChargeLevel`, `BatReplacementNeeded` | `storage.status.charge_level`, `storage.status.replacement_needed` | `OK`, false |
| `ActiveBatFaults` | `storage.status.faults` | one entry `Unspecified` while `storage.status.protection` is active or `storage.status.alarm` is present, else empty |
| `ActiveBatChargeFaults` | `storage.status.charge_faults` | empty |
| `BatReplaceability`, `BatChargeState`, `BatFunctionalWhileCharging` | `equipment.power.battery_replaceability`, `.battery_charge_state`, `.battery_functional_while_charging` | `Unspecified`, `Unknown`, true |
| `ActivePower` of `electrical_sensor_1` | `storage.interface.ac_power` of the one interface of the pack | null |
| `ActivePower`, `Voltage`, `ActiveCurrent` of `electrical_sensor_2` | `storage.pack.power`, `storage.pack.voltage`, `storage.pack.current` | null |
| `CumulativeEnergyImported`, `CumulativeEnergyExported` of `electrical_sensor_2` | `storage.energy.charged`, `storage.energy.discharged` | null |
| `Accuracy` of `electrical_sensor_2` | `storage.accuracy.*` of the pack, by measurement type | the widest range the data model admits |
| `EsaType`, `EsaCanGenerate`, `EsaState`, `AbsMinPower`, `AbsMaxPower`, `OptOutState` | `energy.esa.type`, `.can_generate`, `.state`, `.minimum_power`, `.maximum_power`, `.opt_out` | no `device_energy_management` part |
| `PowerAdjustmentCapability` | `energy.esa.adjustment_*`, one entry per adjustment range | null |

The target declares `Voltage`, `ActiveCurrent` and `CumulativeEnergyExported` of
the alternating current sensor as null. `PowerAdjustRequest` and
`CancelPowerAdjustRequest` use `energy.operation.adjust_power`.

A published value always comes before a rule, and a published empty set gives an
empty list. A pack that publishes only its state of charge, voltage, current and
power has an endpoint. `storage.status.protection` and `storage.status.alarm` are
read only for the fault list. While one of them is published without a usable
value and neither gives the entry, the list keeps what it had, and is empty
where it had nothing.

**Sign.** Charging is positive in Matter. `storage.interface.ac_power`,
`storage.pack.power` and `storage.pack.current` are positive for charging, with
the sign reference `storage.relation.interface_supply`, so each keeps its sign
and a discharging battery reads negative. A value that its source publishes with
`quality.reason.direction_unstated` is null, and the report of the bridge names
it.

**Requirement not met.** The Battery Storage device type asks for `BatCapacity`.
A pack that publishes no rated capacity has the attribute left out, and its
battery endpoint does not conform. `storage.capacity.full_charge` does not say
that it is a rating and does not stand in.

**Hypothesis.** The device type names BAT as the only required feature of the
battery Power Source, but it requires attributes that the data model conforms to
RECHG (`BatTimeToFullCharge`, `BatChargingCurrent`, `ActiveBatChargeFaults`). The
profile sets RECHG.

**Loss.** Cells, modules and strings of a pack have no endpoint. Their values stay
in SemReg, MCP and GraphQL.

The conversions and declared values are those of the
[Matter target](https://github.com/Project-Helianthus/helianthus-docs-semantic/blob/main/api/v1/targets/matter-1.6.1-v1.md).
The evidence is synthetic; no hardware run is recorded.
