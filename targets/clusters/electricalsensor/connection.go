package electricalsensor

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalenergymeasurement"
	epm "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalpowermeasurement"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/partrows"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/powertopology"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/pilot"
)

// RolePhase is the role of the sensor of one phase of a grid connection.
const RolePhase = "phase"

// ConnectionKinds returns the resource kinds the profile of a grid connection
// composes.
func ConnectionKinds() []string { return []string{"resource.grid_connection"} }

func subject(dimension string, via ...composition.Hop) partrows.Subject {
	return partrows.Subject{Pack: "helianthus.pack.infrastructure", Version: "1.0.0", Dimension: dimension, Via: via}
}

var (
	connection = subject("infrastructure.dimension.grid_connection")
	phase      = subject("infrastructure.dimension.phase")
	meter      = subject("infrastructure.dimension.meter", composition.Hop{Relation: "infrastructure.relation.grid_connection_meter"})
	accuracy   = partrows.Accuracy{Subject: meter, Prefix: "infrastructure"}
	// entering is the sign reference of a power of the connection and of its
	// phases: positive flow is from the public grid into the premises.
	entering = []string{"infrastructure.relation.grid_connection_feeder"}
)

// ConnectionRows returns the rows of the sensor of a whole grid connection.
func ConnectionRows() []composition.AttributeRow {
	rows := append(partrows.Descriptor("", DeviceTypeID, uint32(DeviceTypeRevision), []uint32{0x001D, 0x0090, 0x0091, 0x009C},
		false, []string{RolePhase}), partrows.Ordinal(""))
	rows = append(rows, epm.Sensor{
		Types: []uint16{epm.ActivePower, epm.Frequency}, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(connection, "infrastructure.power.pcc"), entering), epm.FrequencyOf(connection, "infrastructure.ac.frequency"),
		},
	}.Rows("")...)
	totals := append(electricalenergymeasurement.Total(electricalenergymeasurement.Imported, meter, "infrastructure.energy.import"),
		electricalenergymeasurement.Total(electricalenergymeasurement.Exported, meter, "infrastructure.energy.export")...)
	rows = append(rows, electricalenergymeasurement.Rows("", []string{"IMPE", "EXPE"}, accuracy, totals...)...)
	return append(rows, powertopology.TreeRows("")...)
}

// ConnectionParts returns the sensor of each phase of the connection. The phases
// are those the connection contains; where the source states none, those of the
// one circuit behind the connection.
func ConnectionParts() []composition.PartSpec {
	rows := epm.Sensor{
		Types: []uint16{epm.ActivePower, epm.Voltage, epm.ActiveCurrent}, Accuracy: accuracy,
		Values: []composition.AttributeRow{
			epm.Signed(epm.PowerOf(phase, "infrastructure.ac.active_power"), entering),
			epm.VoltageOf(phase, "infrastructure.ac.voltage"), epm.CurrentOf(phase, "infrastructure.ac.current"),
		},
		Harmonics: epm.Harmonics{
			Of: phase, Order: "infrastructure.dimension.harmonic_order",
			Current: "infrastructure.ac.harmonic_current", Phase: "infrastructure.ac.harmonic_phase",
		},
	}.Rows(RolePhase)
	rows = append(rows, powertopology.TreeRows(RolePhase)...)
	part := partrows.Part(RolePhase, DeviceTypeID, uint32(DeviceTypeRevision), 0, append(rows, partrows.Ordinal(RolePhase)),
		epm.Table(), powertopology.Table())
	part.Each = &composition.Each{Kind: pilot.ResourceKind, Path: []composition.Hop{
		{Relation: "infrastructure.relation.grid_connection_feeder"}, {Relation: "infrastructure.relation.feeder_circuit"},
		{Relation: "infrastructure.relation.circuit_phase"},
	}}
	return []composition.PartSpec{part}
}

// ConnectionFolds returns the declared losses of a grid connection: its meter has
// no endpoint of its own.
func ConnectionFolds() []composition.Fold {
	return []composition.Fold{{
		Name: "meter", Kind: "identity", SourceItems: []string{"infrastructure.dimension.meter"}, Declared: true,
		Description: "the meter folds into the endpoint of the grid connection it measures; the meter qualifier is not retained as an endpoint identity",
	}}
}
