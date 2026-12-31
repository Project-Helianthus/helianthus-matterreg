// Package temperaturemeasurement is the Temperature Measurement cluster table of Matter 1.6.1: identity, feature map
// and attributes with their conformance. The cluster has no feature and no command. The profile that mounts it states
// the rows the target maps, so the table carries no transformed row, no encoder and no operation.
package temperaturemeasurement

import "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters"

// Table returns a copy of the cluster table.
func Table() clusters.Table {
	return clusters.Table{
		ClusterID: 0x0402, Name: "Temperature Measurement", Revision: 6,
		Attributes: []clusters.Attribute{
			{ID: 0x0000, Name: "MeasuredValue", MatterType: "temperature", Nullable: true, Conformance: "M", Access: "R V", Quality: "X", Mandatory: true},
			{ID: 0x0001, Name: "MinMeasuredValue", MatterType: "temperature", Nullable: true, Conformance: "M", Access: "R V", Quality: "X F", Mandatory: true},
			{ID: 0x0002, Name: "MaxMeasuredValue", MatterType: "temperature", Nullable: true, Conformance: "M", Access: "R V", Quality: "X F", Mandatory: true},
			{ID: 0x0003, Name: "Tolerance", MatterType: "uint16", Nullable: false, Conformance: "O", Access: "R V", Quality: "F", Mandatory: false},
			{ID: 0xFFFC, Name: "FeatureMap", MatterType: "bitmap32", Conformance: "M", Access: "R V", Mandatory: true},
			{ID: 0xFFFD, Name: "ClusterRevision", MatterType: "uint16", Conformance: "M", Access: "R V", Mandatory: true},
		},
	}
}
