# Publication rule and endpoint lifecycle

This page states which live resources the bridge publishes, how endpoint numbers
follow those resources and what the fabric lifecycle is. It introduces no
protocol facts or target mappings.

## Ownership

The binding owns SDK integration, node and endpoint composition, commissioning,
fabric storage and reporting. Protocol-neutral semantics and Matter target
mappings remain with their public owners, identified by the
[reviewed lock](../sdk/matter-sdk.lock.json) and the
[repository overview](../README.md). Native protocol facts must first be
documented in the public native contract and accepted through the semantic
evidence path; the publication rule cannot invent or upgrade them. The design is
not stable before 1.0; no MCP namespace or GraphQL contract changes here.

## Publication rule

There is no per-capability selection and no per-resource switch. One rule
decides, implemented by the [Go publication package](../publication/rule.go),
which the bridge uses, and by the
[Python publication rule](../runtime/publication_rule.py):

- A live resource is published only when its catalog element has the
  disposition `transformed` on the derived Matter roster and that element is
  not named in the exclusion list.
- `unknown`, `unsupported` and `withheld` rows, a row without a disposition, an
  element without a roster row and an empty or malformed resource id are not
  published. Each is withheld with a named reason.
- Several transformed elements of one resource are one endpoint, not one
  endpoint per element. One element on two resources is two endpoints.
- A relation allocates no endpoint.

The exclusion list is [`publication/exclusions.json`](../publication/exclusions.json),
one JSON object with one array `elements`. The committed array is empty. The
Go package embeds that file and the Python rule reads the same file; there is
no second list. A malformed list is refused. The rule adds no mapped row and
never upgrades a roster disposition.

The devices are the current resources of the captured cut whose kind has a
profile, whatever their relations. The installation hierarchy says what contains
what. A device that its roots do not lead to is read from the device itself,
through the hierarchy lens and then every joined lens. A resource that is retired
or no longer in the cut loses its endpoint with the update that reads that.

A published resource gets an endpoint when its kind has a profile and every
mandatory row of the profile has a source element or a declared value. Otherwise
the report of the bridge names the reason and the missing rows. A resource whose
kind has no profile, such as a connector, has no endpoint; the facts a profile
row names go to the nearest containing resource that has one.

The report of the last update lists the endpoints, the withheld elements, the
refused resources and the values that were not encoded.

## Endpoint numbers

The SDK store of the node keeps the endpoint numbers. The bridge keys each
endpoint to the canonical `ResourceID`, and each part of it to the `ResourceID`
and the role of the part.

| Event | Endpoint number |
| --- | --- |
| Restart | same |
| The resource leaves and later returns | same; the number stays reserved while it is absent |
| The composition of the endpoint changes | same; the endpoint is replaced under its key |
| Equipment replaced by another unit, with a new `ResourceID` | a new number |
| A value changes | same; subscribers get a report |

New resources are added with equipment and function resources before component
resources, then by their depth and `ResourceID`. Portal labels, device-family
names and transient values are not keys. The bridge does not read the Portal
catalog.

A resource that leaves stops being served. This erases no native evidence or
partial last-known-good semantic state, and retained values are not presented as
fresh measurements.

## Fabric lifecycle

Fabrics are kept by the SDK in the same store as the endpoint numbers,
`matter.sqlite` in the directory of `-matter-endpoint-store`. Stopping the bridge
keeps both. Publication decisions create no commissioned state, credentials or
fabric material, and taking a resource off the bridge removes no fabric.

A node without a fabric opens its commissioning window when it starts, and the
SDK manages the removal of a fabric. The bridge offers no reset operation.

Commissioning a real device or joining a real fabric requires explicit operator
confirmation at action time under [the repository safety rules](../AGENTS.md).
Fabric material must use protected runtime storage and must never enter this
repository, reports or public fixtures.

## Evidence

The tests of `publication/` and `node/` exercise the rule, the endpoint numbers
and the lifecycle with synthetic resources. They establish no interoperability,
certification or physical qualification.
