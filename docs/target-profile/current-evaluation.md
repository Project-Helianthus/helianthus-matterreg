# Current values from a SemReg lens

The bridge reads each lens page from the selected cut. A current value needs
one observed, qualified, promoted, valid and available candidate with a value.
The evaluation alongside that fact must report the candidate's exact ID and
revision as fresh and effectively available. SemReg applies the candidate's
freshness policy to its original receipt for the cut's evaluation context.
The candidate's stored freshness describes publication time.
Command observations continue to require publication-time freshness.

A conflict, several eligible candidates, or an absent, mismatched, duplicate
or unusable evaluation leaves the reading unknown. The bridge applies the
target's existing handling for unknown values. It reads no earlier evaluation
for the current cut.

For Battery Storage, `storage.state.soc` is a ratio encoded as half-percent
units in `BatPercentRemaining` on the battery Power Source part.
`storage.pack.voltage` is in volts and is encoded as millivolts in `Voltage`
on the DC Electrical Sensor part.

[SemReg kernel evaluation](https://github.com/Project-Helianthus/helianthus-semreg/blob/main/semreg/v1/evaluation_selection.go),
[SemReg lens result](https://github.com/Project-Helianthus/helianthus-semreg/blob/main/semreg/v1/graph/lens_result.go),
[Matter target](https://github.com/Project-Helianthus/helianthus-docs-semantic/blob/main/api/v1/targets/matter-1.6.1-v1.md),
[Battery Storage profile](storage.md).
