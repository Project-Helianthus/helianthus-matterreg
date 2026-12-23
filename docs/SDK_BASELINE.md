# Matter SDK baseline

## Adopted SDK

Helianthus adopts [go-fabric](https://github.com/thingfabric/go-fabric)
under Apache-2.0: a pure-Go semantic port of matter.js using the Matter **1.6.1**
data model. This is the selected SDK, not a qualification verdict. It is not
certified. Public source links locate upstream material; source availability
alone does not establish normative coverage or qualification.

## Pinned lock

The checked-in [lock](../sdk/matter-sdk.lock.json) holds three pins:

| Lock field | Pin |
| --- | --- |
| `sdk` | `provider` `go-fabric`, `module` `thingfabric.dev/go-fabric`, `release_tag` `v0.25.0`, `checksum` (the module zip checksum on the matching `go.sum` line, not the `go.mod` checksum) and `model` Matter 1.6.1 |
| `mapping` | the Matter 1.6.1 target document of helianthus-docs-semantic, by `repository`, `path` and `sha256` |
| `accepted_runtime_composition_profile_sha256` | the digest of the canonical JSON of [`targets/composition/profiles.json`](../targets/composition/profiles.json), the Electrical Sensor composition profile |

The lock's `target` object names the identifiers of that Electrical Sensor
profile. The [validator](../tools/validate_lock.py) requires the `sdk` fields to
match the module files exactly, rejects any other identity and checks the shape
of the other pins. The unit tests require the profile digest and the mapping of
the composition profile to equal the lock. These are repository checks. The
running bridge does not read the lock.

## Device types

The bridge composes its endpoints from
[`targets/catalog`](../targets/catalog/catalog.go), on the device types of the
pinned data model:

| Device type | Id | Revision |
| --- | --- | --- |
| Solar Power | `0x0017` | 1 |
| Battery Storage | `0x0018` | 2 |
| Energy EVSE | `0x050C` | 2 |
| Electrical Sensor | `0x0510` | 1 |
| Thermostat | `0x0301` | 7 |
| Water Heater | `0x050F` | 1 |
| Heat Pump | `0x0309` | 1 |
| Pump | `0x0303` | 4 |

Power Source (`0x0011`), Electrical Sensor and Device Energy Management
(`0x050D`) appear as parts. The SDK supplies the Aggregator and Bridged Node
composition. An electrical circuit has an Electrical Sensor profile with no
mapped value, so it gets no endpoint.

## Control

The [node](../node/command_integration.go) installs on the SDK's cluster servers
a write veto and a handler for each request command that has a mapped row. The
[dispatcher](../command/dispatch.go) sends the SemReg operation the row names
through the session's scoped operations and succeeds only on a correlated
readback. A request for what the endpoint already shows can succeed without an
operation. A write to an attribute without a row is refused, except
`ControlSequenceOfOperation` and `MinSetpointDeadBand` of the Thermostat, which
the server takes and keeps its own value.

## Commissioning

The [driver factory](../driver/factory.go) gives the SDK node the development
identity: vendor id `0xFFF1`, product id `0x8001`, setup passcode `20202021`,
discriminator `3840` and the SDK's test attestation chain
([attestation](adoption/attestation.md)). An SDK node without a fabric opens its
own commissioning window at start and closes it after 48 hours; a restart opens
it again. Fabrics and endpoint numbers are kept in `matter.sqlite` in the
directory of `-matter-endpoint-store`.

## Builds

The bridge ships in the standalone gateway built without the `nomatter` profile,
for linux/arm64 and linux/arm with `GOARM=7`; see the
[reproducible build record](reproducible-bridge-build.md). This repository
builds no executable of its own and holds no recorded build run. No Linux arm64,
armv7, platform or physical qualification is recorded here.

## Source presence at adoption, separate from qualification

The table records the source inspection made when the SDK was adopted. It does
not describe the present bridge, which the profiles define. **Proven** here
means reported source presence only; the inspection was not rerun. Full
normative requirements, feature applicability, mandatory composition and target
mappings are not established by it. Public
[go-fabric source](https://github.com/thingfabric/go-fabric/tree/main) is a
locator, not retained normative-corpus evidence or independent replay.

| Component | Previously recorded identity | Adopted source identity | Disposition and limit |
| --- | --- | --- | --- |
| Electrical Sensor `0x0510` | revision 2 | revision 1 | Changed; Electrical Alarm support deferred |
| Power Topology `0x009C` | revision 2 | revision 1 | Changed; ElectricalCircuit deferred |
| Electrical Power Measurement `0x0090` | revision 3 | revision 3 | Unchanged revision |
| Electrical Energy Measurement | prior full identity Unknown | revision 2 | Unknown comparison |
| Thermostat | prior full identity Unknown | revision 11 | Unknown comparison |
| Device Energy Management (DEM) | prior full identity Unknown | revision 4 | Unknown comparison; PowerRangeAdjustment absent in inspected snapshot |
| Energy EVSE | prior full identity Unknown | revision 4 | Unknown comparison |
| Aggregator | prior full identity Unknown | revision 2 | Unknown comparison |
| Bridged Node | prior full identity Unknown | revision 3 | Unknown comparison |

These are not nine qualified targets. Sensor/Topology deferrals, the separate
DEM snapshot gap and all uninspected differences are recorded in the
[deferred ledger](adoption/matter-161-deferred.md). Every existing family and
source row remains in the [full inventory](target-profile/inventory-completeness.md).

## Hosted adapter job

`.github/workflows/sdk-baseline.yml` runs `gofabric-adapter` ("Go adapter
(go-fabric, module mode)"). That job installs the pinned Ruff, runs the lock
validator, the unit tests and the Python rule check, then runs the module-mode
adapter commands with and without the `gofabric` build tag. The commands are
listed in [AGENTS.md](../AGENTS.md). There is no second job.

The job does not check out another SDK, build a sample application or run an
external controller. A green job is Go adapter evidence for the pinned module.
It cannot qualify a Helianthus runtime, prove a real fabric path, or establish
Matter conformance or certification.
