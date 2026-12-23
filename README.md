# Helianthus Matter Binding

This is the public runtime owner for the Helianthus Matter output boundary: the
Matter bridge that shows the equipment SemReg knows to a Matter controller. It
owns Matter SDK selection, node and endpoint composition, fabric storage,
commissioning and reporting integration, and the offline controller tests. It
does not own protocol-neutral semantics, Gateway native decoding, vendor
protocol behavior, credentials, deployed nodes, or certification.

The bridge is a development bridge: it uses test attestation and is not
certified.

## Devices

The bridge is a Matter Aggregator (`0x000E`). Each resource it serves is one
Bridged Node (`0x0013`) endpoint with the device type of its kind. The profiles
are in [`targets/catalog`](targets/catalog/catalog.go).

| Matter device type | Resource it stands for | A controller reads | A controller changes |
| --- | --- | --- | --- |
| Solar Power (`0x0017`) | inverter | alternating current power, voltage, current, frequency and generated energy | nothing |
| Battery Storage (`0x0018`) | battery pack | charge, charge state, battery times, faults, power, current and energy | power adjustment |
| Energy EVSE (`0x050C`) | charger | charger and supply state, charge current limits, session and imported energy, power | charging on and off, the user's maximum charge current, the vehicle efficiency, power adjustment |
| Electrical Sensor (`0x0510`) | grid connection | power, frequency, imported and exported energy, phase voltage, current and harmonics | nothing |
| Electrical Sensor (`0x0510`) | electrical circuit | no endpoint: the target maps no value for a circuit, and the report names the missing rows | nothing |
| Thermostat (`0x0301`) | heating or cooling zone | temperature, setpoints, limits and mode | setpoints, setpoint limits, mode, setpoint raise and lower |
| Water Heater (`0x050F`) | domestic hot water | temperature, target temperature, mode, boost state and heat demand | target temperature, mode, boost and cancel boost |
| Heat Pump (`0x0309`) | heat generator | power, energy of a period and power adjustment state | power adjustment |
| Pump (`0x0303`) | pump | running state, operation and control mode, ratings | on, off and toggle, operation mode |

Endpoints of these types have parts of the types Power Source (`0x0011`),
Electrical Sensor (`0x0510`) and Device Energy Management (`0x050D`) where
their profile requires them.

A value whose source states none is null where the attribute is nullable. A
resource that lacks a value its device type requires gets no endpoint, and the
report of the bridge names the row. The
[target-profile pages](docs/target-profile/) state per device type which
element feeds which attribute.

One [publication rule](publication/rule.go) decides what is shown: an element
is published when the target transforms it and
[`publication/exclusions.json`](publication/exclusions.json) does not name it.
The committed list is empty. See
[publication and endpoint lifecycle](docs/PORTAL_ENDPOINT_LIFECYCLE.md).

## How it runs in the gateway

The bridge is a SemReg driver of kind `matter` that runs in the gateway
process. The gateway links the factory
[`driver.NewFactory`](driver/factory.go). There is no second executable and no
gateway feed: the driver reads the shared SemReg data through the semantic input
of its session and follows each commit. It writes nothing into SemReg except the
operations a controller asks for.

The factory installs these options. The gateway's own configuration can also
enable the bridge, as the
[composition page](docs/adoption/gateway-library-composition.md) describes.

| Flag | Meaning |
| --- | --- |
| `-matter-library-enabled` | enable the bridge; default false |
| `-matter-endpoint-store` | directory of the durable endpoint and fabric store; required when the bridge is enabled |
| `-matter-listen` | UDP listen address; empty is the SDK's default |
| `-matter-announce-off` | do not announce the bridge |
| `-matter-announce-host-name` | announced host name; empty is the SDK's default |
| `-matter-announce-interfaces` | comma-separated interfaces to announce on; empty is the SDK's default |

The store directory holds the file `matter.sqlite` with the fabrics and the
endpoint numbers. Keep it across restarts: a resource then keeps its endpoint
number, also after it has been absent.

## Control

A written attribute or a command that has a mapped SemReg operation is sent
through the scoped operations of the session. It succeeds only when the
operation is confirmed by a correlated readback, and the controller then shows
the value read back. A refused or unconfirmed operation answers with a failure.

## Commissioning

A bridge whose store holds no fabric opens its commissioning window when it
starts. The SDK closes that window after 48 hours; a restart opens it again.

| Setting | Value |
| --- | --- |
| Setup passcode | `20202021` |
| Discriminator | `3840` |
| Vendor id / product id | `0xFFF1` / `0x8001` |
| Attestation | the SDK's test chain |

These are public development values. A controller pairs with the bridge only if
it accepts test attestation; see [attestation](docs/adoption/attestation.md).

## Reading a bridge from a check

[`cmd/bridge-read`](cmd/bridge-read/main.go) joins one bridge on the same
computer and prints what a controller reads there, so that a host can check its
bridge without Matter code of its own. It runs from the module cache at the
version of this module that the host pins:

```bash
go run github.com/Project-Helianthus/helianthus-matterreg/cmd/bridge-read \
    -address 127.0.0.1:5540 -passcode 20202021 -timeout 1m \
    -device-type SolarPower -attribute ElectricalPowerMeasurement/ActivePower
```

Outside such a module, append `@<version>` to the package path.

| Flag | Meaning |
| --- | --- |
| `-address` | loopback IP address and UDP port of the bridge, as `127.0.0.1:5540` or `[::1]:5540`; required. A host name and every other address are refused |
| `-passcode` | setup passcode; required |
| `-discriminator` | discriminator, 0 to 4095; accepted and not compared, because the bridge is reached by its address |
| `-timeout` | time limit of the whole call; default `1m` |
| `-device-type` | only the endpoints of this device type, by name or number, and their parts; default all endpoints |
| `-attribute` | `cluster/attribute`, each by name or number (decimal or `0x`); repeat for more than one |

Each line of the output is one JSON object, one for each value:

```json
{"endpoint":4,"device_types":[{"id":1296,"name":"ElectricalSensor"}],"part_of":{"endpoint":2,"device_types":[{"id":23,"name":"SolarPower"},{"id":19,"name":"BridgedNode"}]},"cluster":"ElectricalPowerMeasurement","cluster_id":144,"attribute":"ActivePower","attribute_id":8,"value":-4200000}
```

`part_of` names the device whose part the endpoint is. `value` is the Matter
value: a null value is `null`, and a structure is an object keyed by its field
numbers. A call without `-attribute` prints one line for each endpoint, without
a value.

The program waits until each named attribute is on at least one of the
endpoints, and asks again while nothing answers. It exits 0 after it printed the
values. It exits 1 with a message on standard error when the bridge does not
answer or refuses the passcode, or when a named attribute is on no endpoint
within the time limit, and 2 for a call it refuses.

It joins as a new controller, sends from a loopback address only, uses no DNS-SD,
trusts the SDK's test attestation chain only, and keeps its own store in a
temporary directory that it removes. The bridge keeps
the fabric of the run, and a bridge that holds a fabric opens no commissioning
window: each run needs a bridge whose store holds no fabric.

## Pinned lock

[`sdk/matter-sdk.lock.json`](sdk/matter-sdk.lock.json) pins:

- the go-fabric module, its release tag and its module zip checksum, on the
  Matter 1.6.1 data model;
- the Matter target document of helianthus-docs-semantic, by path and digest;
- the digest of
  [`targets/composition/profiles.json`](targets/composition/profiles.json), the
  Electrical Sensor composition profile.

[`tools/validate_lock.py`](tools/validate_lock.py) and the unit tests check these
pins. They are repository checks; the running bridge does not read the lock.
SemReg is pinned in [`go.mod`](go.mod).

## Builds

The bridge binary is the standalone gateway built without the `nomatter`
profile, for linux/arm64 and for linux/arm with `GOARM=7`. The official add-on
build carries no Matter code. The
[reproducible build record](docs/reproducible-bridge-build.md) states what a
recorded build run must show. This repository holds no recorded run.

## Adopted baseline

Helianthus adopts [go-fabric](https://github.com/thingfabric/go-fabric), an
Apache-2.0 pure-Go semantic port of matter.js, on its **Matter 1.6.1** data
model. SDK selection is an owner decision, not qualification or certification.

See the [SDK baseline](docs/SDK_BASELINE.md),
[full inventory reconciliation](docs/target-profile/inventory-completeness.md)
and [named deferrals and snapshot gaps](docs/adoption/matter-161-deferred.md).
Matter 1.7 remains draft direction for later pre-1.0 review; nothing is stable
before Helianthus 1.0.

## Upstream engagement

Evidence class: **Unknown**. Status: **candidate**. Provenance is not published.

> The current go-fabric dependency is the upstream v0.25.0 release. Helianthus has no go-fabric fork. Upstream contributions remain subject to the contributor agreement and an explicit Board decision.

The existing [contribution workflow](docs/adoption/upstream-contribution-workflow.md)
describes SDK consumption, local investigation and contributor rights separately;
review of applicable terms and authorization for each contribution remain pending.

## Safety and non-claims

The tests of this repository do not join a real fabric, use production
credentials, call a live Gateway or deploy a node. This repository does not
establish Matter conformance or certification, ecosystem interoperability, or
qualification of real hardware.
See [AGENTS.md](AGENTS.md) and [CONTRIBUTING.md](CONTRIBUTING.md).
