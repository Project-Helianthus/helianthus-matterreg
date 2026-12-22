// Package catalog joins the composition profiles of every device kind the
// packages under targets/clusters name, one profile per resource kind. The
// driver factory loads it. Those packages import targets/composition, so the
// index is a package of its own.
package catalog

import (
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/batterystorage"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/electricalsensor"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/evse"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/heatpump"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/pump"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/solarpower"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/waterheater"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/clusters/zone"
	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

type device struct {
	kinds      func() []string
	attributes func() []composition.AttributeRow
	parts      func() []composition.PartSpec
	folds      func() []composition.Fold
	commands   func() []composition.CommandRow
}

func noCommands() []composition.CommandRow { return []composition.CommandRow{} }

var devices = []device{
	{batterystorage.Kinds, batterystorage.Rows, batterystorage.Parts, batterystorage.Folds, batterystorage.Commands},
	{
		electricalsensor.Kinds,
		func() []composition.AttributeRow { return composition.FromPilotRows(electricalsensor.Rows()) },
		func() []composition.PartSpec { return []composition.PartSpec{} },
		func() []composition.Fold { return composition.FromPilotFolds(electricalsensor.Folds()) },
		noCommands,
	},
	{
		electricalsensor.ConnectionKinds, electricalsensor.ConnectionRows, electricalsensor.ConnectionParts,
		electricalsensor.ConnectionFolds, noCommands,
	},
	{evse.Kinds, evse.Rows, evse.Parts, evse.Folds, evse.Commands},
	{heatpump.Kinds, heatpump.Rows, heatpump.Parts, heatpump.Folds, heatpump.Commands},
	{pump.Kinds, pump.Rows, pump.Parts, pump.Folds, pump.Commands},
	{solarpower.Kinds, solarpower.Rows, solarpower.Parts, solarpower.Folds, noCommands},
	{waterheater.Kinds, waterheater.Rows, waterheater.Parts, waterheater.Folds, waterheater.Commands},
	{zone.Kinds, zone.Rows, zone.Parts, zone.Folds, zone.Commands},
}

// Load returns the profiles of all device kinds. A kind named by two packages
// is refused.
func Load() (composition.Source, error) {
	var profiles []composition.Profile
	for _, d := range devices {
		for _, kind := range d.kinds() {
			profiles = append(profiles, composition.Profile{
				Kind: kind, Attributes: d.attributes(), Commands: d.commands(), Parts: d.parts(), Folds: d.folds(),
			})
		}
	}
	return composition.NewSource(profiles)
}
