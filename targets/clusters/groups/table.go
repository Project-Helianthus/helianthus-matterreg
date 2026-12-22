// Package groups is the Groups cluster table of Matter 1.6.1: identity, feature map,
// attributes and commands with their conformance. The target maps no attribute of this cluster and declares its
// values, so the table carries no transformed row, no encoder and no operation.
package groups

import "github.com/Project-Helianthus/helianthus-matterreg/targets/clusters"

// Table returns a copy of the cluster table.
func Table() clusters.Table {
	return clusters.Table{
		ClusterID: 0x0004, Name: "Groups", Revision: 4,
		Features: []clusters.Feature{
			{Bit: 0, Code: "GN", Name: "GroupNames", Conformance: "O"},
		},
		Attributes: []clusters.Attribute{
			{ID: 0x0000, Name: "NameSupport", MatterType: "NameSupportBitmap", Nullable: false, Conformance: "M", Access: "R V", Quality: "F", Mandatory: true},
			{ID: 0xFFFC, Name: "FeatureMap", MatterType: "bitmap32", Conformance: "M", Access: "R V", Mandatory: true},
			{ID: 0xFFFD, Name: "ClusterRevision", MatterType: "uint16", Conformance: "M", Access: "R V", Mandatory: true},
		},
		Commands: []clusters.Command{
			{ID: 0x00, Name: "AddGroup", Direction: "request → AddGroupResponse", Conformance: "M"},
			{ID: 0x01, Name: "ViewGroup", Direction: "request → ViewGroupResponse", Conformance: "M"},
			{ID: 0x02, Name: "GetGroupMembership", Direction: "request → GetGroupMembershipResponse", Conformance: "M"},
			{ID: 0x03, Name: "RemoveGroup", Direction: "request → RemoveGroupResponse", Conformance: "M"},
			{ID: 0x04, Name: "RemoveAllGroups", Direction: "request → status", Conformance: "M"},
			{ID: 0x05, Name: "AddGroupIfIdentifying", Direction: "request → status", Conformance: "M"},
		},
	}
}
