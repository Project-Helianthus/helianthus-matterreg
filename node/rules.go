package node

import (
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"github.com/Project-Helianthus/helianthus-semreg/semreg/v1/graph"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// matterEpoch is the start of the epoch-s and epoch-us types.
var matterEpoch = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

const clockUTC semreg.DefinitionID = "clock.utc"

// facts are the facts one resource is served from: its own and those of the
// resources it contains. zone reads the time zone of the resource's meter from
// the element a row names. via holds the facts of the resource at the end of the
// hops of a row, by hopsKey, and parts those of the resource each repeated part
// stands for, by its role.
type facts struct {
	own, contained []graph.LensFact
	zone           func(element string) (*time.Location, bool)
	via, parts     map[string][]graph.LensFact
}

// at returns the facts that feed the rows of a part.
func (f facts) at(role string) facts {
	if own, ok := f.parts[role]; ok {
		f.own, f.contained = own, nil
	}
	return f
}

// published reports whether the resource itself publishes a fact of element.
func (f facts) published(element string) bool {
	return slices.ContainsFunc(f.own, func(fact graph.LensFact) bool { return string(fact.Key.FactID) == element })
}

// value is the one usable value of the resource's own facts of element.
func (f facts) value(element string) (semreg.Value, bool) {
	candidate, ok := currentCandidate(matching(composition.AttributeRow{Element: element}, f.own))
	if !ok {
		return semreg.Value{}, false
	}
	return *candidate.Value, true
}

// stating returns the facts that state a row. Only a row that none of the
// resource's own facts states is read from the resources it contains, and
// several contained facts state nothing usable.
func (f facts) stating(row composition.AttributeRow) (found []graph.LensFact, usable bool) {
	if len(row.Via) > 0 {
		return matching(row, f.via[hopsKey(row.Via)]), true
	}
	if found = matching(row, f.own); len(found) > 0 || row.Own {
		return found, true
	}
	found = matching(row, f.contained)
	return found, len(found) < 2
}

// source returns the row with the element that feeds it: its Fallback where no
// fact of its Element is published.
func (f facts) source(row composition.AttributeRow) composition.AttributeRow {
	if row.Fallback == "" {
		return row
	}
	if found, _ := f.stating(row); len(found) == 0 {
		return row.FromFallback()
	}
	return row
}

func selectorOf(role string, row composition.AttributeRow) Selector {
	return Selector{PartRole: role, ClusterID: row.ClusterID, AttributeID: row.AttributeID, Field: row.Field}
}

// encodeCandidate encodes one usable candidate for a row, with the rules that
// read more than its value.
func (f facts) encodeCandidate(row composition.AttributeRow, candidate semreg.FactCandidate) (any, error) {
	switch row.Encoder {
	case encoderLocalMidnight, encoderObservationTime:
		return f.encodeTime(row, candidate.Times)
	case encoderKelvinToDeciKelvin:
		// A difference of temperatures, so without the offset of a temperature.
		return scale("unit.kelvin", 10, 1).encode(*candidate.Value, row.Round)
	}
	if row.Choices != "" {
		choices, ok := f.value(row.Choices)
		if !ok || candidate.Value.Symbol == nil || !offers(choices, *candidate.Value.Symbol) {
			return nil, ErrChoice
		}
	}
	return encode(row, *candidate.Value)
}

// signed takes the value of a row with a sign rule to the sign of its attribute,
// by the sign reference the catalog gives the fact. A candidate whose source
// states no direction is not in the direction of that reference.
func signed(row composition.AttributeRow, fact graph.LensFact, candidate semreg.FactCandidate) (semreg.FactCandidate, error) {
	if row.Sign == nil {
		return candidate, nil
	}
	if fact.Sign == nil || fact.Sign.Relation == nil || candidate.Quality.DirectionUnstated() {
		return candidate, ErrSign
	}
	relation := string(fact.Sign.Relation.ID)
	switch {
	case slices.Contains(row.Sign.Import, relation):
		return candidate, nil
	case !slices.Contains(row.Sign.Export, relation):
		return candidate, fmt.Errorf("%w: %s", ErrSign, relation)
	case candidate.Value.Kind != semreg.ValueQuantity || candidate.Value.Quantity == nil:
		return candidate, fmt.Errorf("%w: want a quantity", ErrKind)
	}
	quantity := *candidate.Value.Quantity
	coefficient, ok := new(big.Int).SetString(quantity.Number.Coefficient, 10)
	if !ok {
		return candidate, fmt.Errorf("%w: coefficient", ErrNumber)
	}
	quantity.Number.Coefficient = coefficient.Neg(coefficient).String()
	candidate.Value = &semreg.Value{Kind: semreg.ValueQuantity, Quantity: &quantity}
	return candidate, nil
}

// holds reports whether one of the conditions of a rule holds. decided is false
// where none holds and the published fact of one does not tell.
func (f facts) holds(while composition.While) (holds, decided bool) {
	decided = true
	for _, condition := range while.Any {
		found, usable := f.stating(condition.Fact)
		if len(found) == 0 {
			continue
		}
		candidate, ok := currentCandidate(found)
		if !ok || !usable {
			decided = false
			continue
		}
		is, known := isValue(*candidate.Value, condition.Is)
		if is {
			return true, true
		}
		decided = decided && known
	}
	return false, decided
}

// isValue compares a fact value with that of a condition: a known symbol with its
// full name, or a quantity with an integer in its unit. known is false for a
// value that cannot be compared.
func isValue(value semreg.Value, want any) (is, known bool) {
	switch want := want.(type) {
	case string:
		if value.Kind != semreg.ValueSymbol || value.Symbol == nil || !value.Symbol.Known {
			return false, false
		}
		return symbolName(*value.Symbol) == want, true
	case int:
		if value.Kind != semreg.ValueQuantity || value.Quantity == nil {
			return false, false
		}
		number, err := decimal(value.Quantity.Number)
		if err != nil {
			return false, false
		}
		return number.Cmp(big.NewRat(int64(want), 1)) == 0, true
	}
	return false, false
}

func lastPart(name string) string { return name[strings.LastIndex(name, ".")+1:] }

// offers reports whether a symbol set holds a symbol, by the last part of their
// names.
func offers(set semreg.Value, symbol semreg.Symbol) bool {
	return set.Kind == semreg.ValueSymbols && slices.ContainsFunc(set.Symbols, func(s semreg.Symbol) bool {
		return s.Known && lastPart(symbolName(s)) == lastPart(symbolName(symbol))
	})
}

// encodeTime returns the time of the observation, or the start of its day in the
// time zone of the meter, in seconds of the Matter epoch.
func (f facts) encodeTime(row composition.AttributeRow, times semreg.Times) (any, error) {
	at := times.ReceivedAt
	switch {
	case times.PhenomenonAt != nil:
		at = *times.PhenomenonAt
	case times.SourceAt != nil:
		at = *times.SourceAt
	}
	nanoseconds, err := strconv.ParseInt(string(at.UnixNanoseconds), 10, 64)
	if at.ClockID != clockUTC || err != nil {
		return nil, ErrTime
	}
	if row.Zone == "" && row.Encoder == encoderObservationTime {
		return epochSeconds(time.Unix(0, nanoseconds).Unix())
	}
	zone, ok := f.zone(row.Zone)
	if !ok {
		return nil, ErrTime
	}
	observed := time.Unix(0, nanoseconds).In(zone)
	midnight := time.Date(observed.Year(), observed.Month(), observed.Day(), 0, 0, 0, 0, zone)
	end, start := observed.Unix()-matterEpoch.Unix(), midnight.Unix()-matterEpoch.Unix()
	if start < 0 || end <= start {
		return nil, ErrTime
	}
	if row.Encoder == encoderObservationTime {
		return end, nil
	}
	return start, nil
}

var offsetDuration = regexp.MustCompile(`^([+-]?)PT(?:(\d{1,2})H)?(?:(\d{1,2})M)?$`)

// zoneOf reads a time zone from its text: a name of the time zone database, an
// offset such as +02:00, or an offset as a duration such as PT2H.
func zoneOf(text string) (*time.Location, bool) {
	if at, err := time.Parse("Z07:00", text); err == nil {
		_, offset := at.Zone()
		return time.FixedZone(text, offset), true
	}
	if m := offsetDuration.FindStringSubmatch(text); m != nil && m[2]+m[3] != "" {
		hours, _ := strconv.Atoi("0" + m[2])
		minutes, _ := strconv.Atoi("0" + m[3])
		offset := hours*3600 + minutes*60
		if m[1] == "-" {
			offset = -offset
		}
		return time.FixedZone(text, offset), true
	}
	if text == "" || text == "Local" {
		return nil, false
	}
	zone, err := time.LoadLocation(text)
	return zone, err == nil
}

// zonesOf returns the reader of the time zone of the one meter that measures a
// resource. It finds nothing without a meter or with several.
func zonesOf(id string, site *site) func(string) (*time.Location, bool) {
	return func(element string) (*time.Location, bool) {
		meters := map[string]struct{}{}
		for _, relation := range site.relations {
			if !relation.InPlane || relation.CoreType != graph.CoreMeasures {
				continue
			}
			meter, measured := string(relation.From), string(relation.To)
			if relation.Orientation == graph.OrientationInverse {
				meter, measured = measured, meter
			}
			if measured == id {
				meters[meter] = struct{}{}
			}
		}
		if len(meters) != 1 {
			return nil, false
		}
		var own []graph.LensFact
		for _, fact := range site.facts {
			if _, ok := meters[string(fact.Subject)]; ok {
				own = append(own, fact)
			}
		}
		value, ok := facts{own: own}.value(element)
		if !ok || value.Kind != semreg.ValueText || value.Text == nil {
			return nil, false
		}
		return zoneOf(*value.Text)
	}
}

// dimensionText is the value of a dimension as a qualifier states it: the last
// part of a symbol or the decimal text of an integer.
func dimensionText(value semreg.Value) (string, bool) {
	switch {
	case value.Kind == semreg.ValueSymbol && value.Symbol != nil && value.Symbol.Known:
		return strings.TrimPrefix(value.Symbol.Token, string(value.Symbol.Namespace)+"."), true
	case value.Kind == semreg.ValueQuantity && value.Quantity != nil:
		number, err := decimal(value.Quantity.Number)
		if err != nil || !number.IsInt() {
			return "", false
		}
		return number.Num().String(), true
	}
	return "", false
}

func dimensionOf(key semreg.FactKey, id string) (string, bool) {
	for _, dimension := range key.Dimensions {
		if string(dimension.ID) == id {
			return dimensionText(dimension.Value)
		}
	}
	return "", false
}

// recordFacts returns the facts of a row that belong to the one record the row
// selects, and none when no record or several match.
func (f facts) recordFacts(row composition.AttributeRow, values map[Selector]Value, role string) []graph.LensFact {
	equals := Selector{PartRole: role, ClusterID: row.ClusterID, AttributeID: row.Record.Equals}
	want, ok := values[equals]
	if !ok {
		return nil
	}
	key := row
	key.Element = row.Record.Element
	records := map[string]struct{}{}
	for _, fact := range matching(key, f.own) {
		record, ok := dimensionOf(fact.Key, row.Record.Dimension)
		if !ok {
			continue
		}
		candidate, ok := currentCandidate([]graph.LensFact{fact})
		if !ok {
			continue
		}
		if got, err := encode(row, *candidate.Value); err == nil && reflect.DeepEqual(got, want.Value) {
			records[record] = struct{}{}
		}
	}
	if len(records) != 1 {
		return nil
	}
	return slices.DeleteFunc(matching(row, f.own), func(fact graph.LensFact) bool {
		record, ok := dimensionOf(fact.Key, row.Record.Dimension)
		_, selected := records[record]
		return !ok || !selected
	})
}

// listMember splits the field of a row that is a member of a list with one entry
// per dimension value: the list and the member of an entry.
func listMember(row composition.AttributeRow) (list, member string) {
	list, member, _ = strings.Cut(row.Field, "[].")
	return list, member
}

// collectLists builds each list that has one entry per value of a dimension. An
// entry without a usable value for one of its members is left out. A Series
// without a usable entry has no value while the resource publishes a fact of it,
// which leaves it null.
func (f facts) collectLists(resource *Resource, role string, rows []composition.AttributeRow) {
	members := map[Selector][]composition.AttributeRow{}
	for _, row := range rows {
		if row.Each != "" {
			selector := selectorOf(role, row)
			selector.Field, _ = listMember(row)
			members[selector] = append(members[selector], row)
		}
	}
	for selector, rows := range members {
		list := f.entriesOf(resource, role, rows)
		switch {
		case len(list) == 0 && rows[0].Series != nil && len(matching(rows[0], f.own)) > 0:
		case len(list) == 0:
			resource.Absent[selector] = struct{}{}
		case len(list) > rows[0].Maximum:
			resource.refuse(role, rows[0], ErrEntries)
		default:
			resource.Values[selector] = Value{Value: list}
		}
	}
}

func (f facts) entriesOf(resource *Resource, role string, rows []composition.AttributeRow) []any {
	entries := map[string]map[string]any{}
	for _, row := range rows {
		_, member := listMember(row)
		if row.Series != nil {
			member = row.Series.Value
		}
		byIndex := map[string][]graph.LensFact{}
		for _, fact := range matching(row, f.own) {
			if index, ok := dimensionOf(fact.Key, row.Each); ok {
				byIndex[index] = append(byIndex[index], fact)
			}
		}
		for index, found := range byIndex {
			candidate, ok := currentCandidate(found)
			if !ok {
				continue
			}
			value, err := encode(row, *candidate.Value)
			if err != nil {
				resource.refuse(role, row, err)
				continue
			}
			if entries[index] == nil {
				entries[index] = map[string]any{}
			}
			entries[index][member] = value
		}
	}
	var indexes []*big.Int
	for index, entry := range entries {
		if n, ok := new(big.Int).SetString(index, 10); ok && len(entry) == len(rows) {
			indexes = append(indexes, n)
		}
	}
	sort.Slice(indexes, func(i, j int) bool { return indexes[i].Cmp(indexes[j]) < 0 })
	list := make([]any, 0, len(indexes))
	for _, index := range indexes {
		entry := entries[index.String()]
		if series := rows[0].Series; series != nil {
			if !index.IsInt64() || index.Int64() < series.Minimum || index.Int64() > series.Maximum {
				resource.refuse(role, rows[0], fmt.Errorf("%w: %s %s", ErrBounds, series.Index, index))
				continue
			}
			entry[series.Index] = index.Int64()
		}
		list = append(list, entry)
	}
	return list
}

func (r *Resource) refuse(role string, row composition.AttributeRow, err error) {
	r.ValueRefusals = append(r.ValueRefusals, ValueRefusal{
		ResourceID: r.ID, Row: rowName(role, row), Element: row.Element, Reason: err.Error(),
	})
}

// number is an encoded or served value as an integer.
func number(v any) (int64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), rv.Uint() < 1<<63
	}
	return 0, false
}

// featuresOf returns the FeatureMap a row of OriginFeatures states.
func featuresOf(role string, row composition.AttributeRow, admitted fed, known func(Selector) (any, bool)) uint32 {
	base, _ := row.Declared.(int)
	features := uint32(base)
	for _, rule := range row.Features {
		var at Selector
		if rule.At != 0 {
			at = Selector{PartRole: role, ClusterID: row.ClusterID, AttributeID: rule.At}
		}
		published := func(element string) bool { return admitted(at, element) }
		set := slices.ContainsFunc(rule.Elements, published)
		for _, group := range rule.And {
			set = set && slices.ContainsFunc(group, published)
		}
		for _, values := range rule.Values {
			value, ok := known(Selector{PartRole: role, ClusterID: row.ClusterID, AttributeID: values.AttributeID})
			if n, isNumber := number(value); ok && isNumber && slices.Contains(values.Values, uint64(n)) {
				set = true
			}
		}
		if set {
			features |= rule.Mask
		}
	}
	return features
}

// MinSetpointDeadBand is in steps of 0.1 kelvin.
const encoderKelvinToDeciKelvin = "kelvin_to_decikelvin"

// featureAutoMode is the FeatureMap bit of a thermostat with AutoMode.
const featureAutoMode uint32 = 1 << 5

// deadBandShift is the number of setpoint steps a declared absolute limit of a
// thermostat with AutoMode moves for each step of its dead band.
var deadBandShift = map[uint32]int64{
	thermostat.AttrAbsMaxHeatSetpointLimit: -10,
	thermostat.AttrAbsMinCoolSetpointLimit: 10,
}

// deadBandOf returns MinSetpointDeadBand of a thermostat with AutoMode and 0 for
// any other part. A published dead band that the two setpoints do not keep
// counts as not published.
func deadBandOf(rows *partRows, values map[Selector]any) (int64, error) {
	if rows.Features[thermostat.ClusterID]&featureAutoMode == 0 {
		return 0, nil
	}
	setpoint := func(attribute uint32) (int64, bool) {
		return number(values[Selector{PartRole: rows.Role, ClusterID: thermostat.ClusterID, AttributeID: attribute}])
	}
	for _, row := range rows.Dynamic {
		if row.ClusterID != thermostat.ClusterID || row.AttributeID != thermostat.AttrMinSetpointDeadBand {
			continue
		}
		band, ok := number(values[row.Selector])
		heating, isHeating := setpoint(thermostat.AttrOccupiedHeatingSetpoint)
		cooling, isCooling := setpoint(thermostat.AttrOccupiedCoolingSetpoint)
		if ok && isHeating && isCooling && cooling-heating >= band*10 {
			return band, nil
		}
		declared, err := convertRow(row.Row, row.Row.Declared)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", row.Row.ReportName(), err)
		}
		values[row.Selector] = declared
		band, _ = number(declared)
		return band, nil
	}
	return 0, nil
}

// applyLimits drops each limit that would exclude the value it limits: the
// attribute then has its declared value or is not served. A declared absolute
// limit of a thermostat with AutoMode moves by the dead band. It then drops each
// user limit outside the absolute limit that is left, which takes its place.
func applyLimits(rows *partRows, values map[Selector]any) error {
	band, err := deadBandOf(rows, values)
	if err != nil {
		return err
	}
	served := rows.Dynamic[:0]
	for _, row := range rows.Dynamic {
		if row.Row.Limit != nil {
			of := row.Selector
			of.AttributeID = row.Row.Limit.Of
			limit, isLimit := number(values[row.Selector])
			value, isValue := number(values[of])
			isDeclared := row.Absent
			if isLimit && isValue && excludes(limit, value, row.Row.Limit.Upper) {
				if row.Row.Declared == nil {
					delete(values, row.Selector)
					continue
				}
				declared, err := convertRow(row.Row, row.Row.Declared)
				if err != nil {
					return fmt.Errorf("%s: %w", row.Row.ReportName(), err)
				}
				values[row.Selector], isDeclared = declared, true
			}
			if shift := deadBandShift[row.AttributeID]; isDeclared && band != 0 && shift != 0 && row.ClusterID == thermostat.ClusterID {
				declared, _ := number(values[row.Selector])
				if values[row.Selector], err = convertRow(row.Row, declared+shift*band); err != nil {
					return fmt.Errorf("%s: %w", row.Row.ReportName(), err)
				}
			}
		}
		served = append(served, row)
	}
	rows.Dynamic = slices.DeleteFunc(served, func(row dynamicRow) bool {
		if !outsideAbsolute(row, values) {
			return false
		}
		delete(values, row.Selector)
		return true
	})
	return nil
}

// outsideAbsolute reports whether a row is a user limit beyond the absolute limit
// the endpoint has on the same side. The thermostat refuses such a pair.
func outsideAbsolute(row dynamicRow, values map[Selector]any) bool {
	absolute, isUser := limitOf[row.AttributeID]
	if !isUser || row.ClusterID != thermostat.ClusterID || row.Row.Limit == nil {
		return false
	}
	of := row.Selector
	of.AttributeID = absolute
	limit, isLimit := number(values[row.Selector])
	bound, isBound := number(values[of])
	return isLimit && isBound && excludes(bound, limit, row.Row.Limit.Upper)
}

func excludes(limit, value int64, upper bool) bool {
	if upper {
		return value > limit
	}
	return value < limit
}
