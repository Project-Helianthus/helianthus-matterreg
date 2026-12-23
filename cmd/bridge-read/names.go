package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"thingfabric.dev/go-fabric/schema"
)

// attribute is one attribute of a cluster.
type attribute struct{ cluster, id uint32 }

func (a attribute) String() string {
	cluster, ok := schema.ClusterName(a.cluster)
	if !ok {
		cluster = fmt.Sprintf("0x%04X", a.cluster)
	}
	name, ok := schema.AttributeName(a.cluster, a.id)
	if !ok {
		name = fmt.Sprintf("0x%04X", a.id)
	}
	return cluster + "/" + name
}

// parseAttribute takes cluster/attribute, each a name of the Matter data model
// (without regard to case) or a number, decimal or with the prefix 0x.
func parseAttribute(text string) (attribute, error) {
	clusterText, attributeText, ok := strings.Cut(text, "/")
	if !ok {
		return attribute{}, errors.New("want cluster/attribute")
	}
	cluster, err := resolve("cluster", clusterText, schema.ClusterName)
	if err != nil {
		return attribute{}, err
	}
	id, err := resolve("attribute", attributeText, func(id uint32) (string, bool) { return schema.AttributeName(cluster, id) })
	if err != nil {
		return attribute{}, err
	}
	return attribute{cluster: cluster, id: id}, nil
}

func parseDeviceType(text string) (uint32, error) {
	return resolve("device type", text, func(id uint32) (string, bool) { return schema.DeviceTypeName(schema.DeviceTypeID(id)) })
}

// resolve gives the number a text states, or the number of the standard element
// of that name. The standard identifiers are those below 0x10000.
func resolve(what, text string, name func(uint32) (string, bool)) (uint32, error) {
	digits, base := text, 10
	if hex, ok := strings.CutPrefix(strings.ToLower(text), "0x"); ok {
		digits, base = hex, 16
	}
	if number, err := strconv.ParseUint(digits, base, 32); err == nil {
		return uint32(number), nil
	}
	for id := range uint32(0x10000) {
		if known, ok := name(id); ok && strings.EqualFold(known, text) {
			return id, nil
		}
	}
	return 0, fmt.Errorf("unknown %s %q", what, text)
}
