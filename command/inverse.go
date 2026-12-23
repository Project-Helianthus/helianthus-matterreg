package command

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	semreg "github.com/Project-Helianthus/helianthus-semreg/semreg/v1"
	"thingfabric.dev/go-fabric/cluster/spec"
	"thingfabric.dev/go-fabric/cluster/spec/deviceenergymanagement"
	"thingfabric.dev/go-fabric/cluster/spec/energyevse"
	"thingfabric.dev/go-fabric/cluster/spec/thermostat"
	"thingfabric.dev/go-fabric/cluster/spec/waterheatermanagement"
	"thingfabric.dev/go-fabric/im"

	"github.com/Project-Helianthus/helianthus-matterreg/targets/composition"
)

// Inverse keys name the inverse of a projection encoder: the Matter value back
// to the SemReg SI value of the operation's argument.
const (
	InverseCentiCelsiusToKelvin = "centicelsius_to_kelvin"
	InverseMilliampereToAmpere  = "milliampere_to_ampere"
	// InverseSetpoint is a heating setpoint inside the reported limits. With
	// AutoMode it also moves the cooling setpoint it would come too close to.
	InverseSetpoint = "setpoint_within_limits"
	// InverseSetpointStep is the observed setpoint of each side the Mode of
	// SetpointRaiseLower names, moved by its Amount up to the reported limits.
	InverseSetpointStep = "setpoint_step_within_limits"
	// InverseMinimumLimit and InverseMaximumLimit are the user limits of the
	// heating setpoint, held to the absolute limits and to each other.
	InverseMinimumLimit = "minimum_setpoint_limit"
	InverseMaximumLimit = "maximum_setpoint_limit"
	// InverseSymbol is the symbol the row gives for a Matter value.
	InverseSymbol = "code_to_symbol"
	// InverseFixedSymbol is the row's own symbol.
	InverseFixedSymbol = "fixed_symbol"
	// InverseOtherSymbol is the one of the row's two symbols that is not observed.
	InverseOtherSymbol = "other_symbol"
	// InverseBoost is the row's symbol and the parameters of BoostInfo.
	InverseBoost = "boost_info"
	// InversePower is the power, duration and cause of PowerAdjustRequest.
	InversePower = "power_adjustment"
	// InversePowerEnd is the observed power with duration 0.
	InversePowerEnd = "power_adjustment_end"
	// InverseEnableCharging is the row's symbol with the end and the currents of
	// EnableCharging.
	InverseEnableCharging = "enable_charging"
	// InverseChargeCurrent is a charging current that is not negative.
	InverseChargeCurrent = "charge_current"
	// InverseCoolingSetpoint is InverseSetpoint for the cooling setpoint.
	InverseCoolingSetpoint = "cooling_setpoint_within_limits"
	// InverseMinimumCoolingLimit and InverseMaximumCoolingLimit are the user
	// limits of the cooling setpoint.
	InverseMinimumCoolingLimit = "minimum_cooling_setpoint_limit"
	InverseMaximumCoolingLimit = "maximum_cooling_setpoint_limit"
	// InverseSystemMode is the symbol each side of a zone takes for a
	// SystemMode, for the sides it turns on or off.
	InverseSystemMode = "system_mode"
	// InverseVehicleEfficiency is an efficiency in metres for each kilowatt-hour.
	// Null has no operation and is taken only where the endpoint shows null.
	InverseVehicleEfficiency = "metre_per_kilowatt_hour_to_metre_per_joule"
)

// Attributes the checks of a command read.
const (
	clusterThermostat      uint32 = thermostat.ClusterID
	attrHeatingSetpoint    uint32 = thermostat.AttrOccupiedHeatingSetpoint
	attrAbsMinHeat         uint32 = thermostat.AttrAbsMinHeatSetpointLimit
	attrAbsMaxHeat         uint32 = thermostat.AttrAbsMaxHeatSetpointLimit
	attrMinHeat            uint32 = thermostat.AttrMinHeatSetpointLimit
	attrMaxHeat            uint32 = thermostat.AttrMaxHeatSetpointLimit
	attrCoolingSetpoint    uint32 = thermostat.AttrOccupiedCoolingSetpoint
	attrAbsMinCool         uint32 = thermostat.AttrAbsMinCoolSetpointLimit
	attrAbsMaxCool         uint32 = thermostat.AttrAbsMaxCoolSetpointLimit
	attrMinCool            uint32 = thermostat.AttrMinCoolSetpointLimit
	attrMaxCool            uint32 = thermostat.AttrMaxCoolSetpointLimit
	attrDeadBand           uint32 = thermostat.AttrMinSetpointDeadBand
	attrSystemMode         uint32 = thermostat.AttrSystemMode
	featureHeating         uint32 = 1 << 0
	featureCooling         uint32 = 1 << 1
	featureAutoMode        uint32 = 1 << 5
	attrESAState           uint32 = deviceenergymanagement.AttrEsaState
	attrPowerAdjustment    uint32 = deviceenergymanagement.AttrPowerAdjustmentCapability
	attrOptOutState        uint32 = deviceenergymanagement.AttrOptOutState
	attrFeatureMap         uint32 = 0xFFFC
	fieldBoostDuration            = "thermal.dhw.boost_duration"
	fieldBoostOneShot             = "thermal.dhw.boost_one_shot"
	fieldBoostEmergency           = "thermal.dhw.boost_emergency"
	fieldBoostSetpoint            = "thermal.dhw.boost_temporary_setpoint"
	fieldRequestedDuration        = "energy.esa.requested_duration"
	fieldRequestCause             = "energy.esa.request_cause"
	fieldChargingUntil            = "evse.limit.charging_enabled_until"
	fieldMinimumCurrent           = "evse.limit.minimum_charge_current"
	fieldMaximumCurrent           = "evse.limit.allocated_current"
)

// matterEpoch is the start of the epoch-s type in seconds of the Unix epoch.
const matterEpoch int64 = 946684800

// Refusals of a value before a request. ErrRefused carries no Interaction Model
// status.
var (
	ErrRefused    = errors.New("command: the operation has no such value")
	ErrNotOffered = errors.New("command: the resource does not offer the mode")
	ErrUnobserved = errors.New("command: the cut holds no usable observed value")
)

// Observed is what the endpoint of the mounted resource shows on the captured
// cut.
type Observed interface {
	// Value returns the value the endpoint reports for an attribute of a part.
	Value(part string, cluster, attribute uint32) (any, bool)
	// Published reports whether the resource publishes the element.
	Published(element string) bool
	// Fact returns the one usable value of the element on the cut.
	Fact(element string) (semreg.Value, bool)
}

// ask is one Matter value or decoded request to turn into the arguments of an
// operation.
type ask struct {
	row      composition.CommandRow
	argument string
	value    any
	seen     Observed
}

// shown reports whether the endpoint shows the asked value for an attribute of the
// row's cluster.
func (a ask) shown(attribute uint32) bool {
	served, ok := a.seen.Value(a.row.PartKey, a.row.ClusterID, attribute)
	if !ok {
		return false
	}
	present, err := integerOf(served)
	if err != nil {
		return false
	}
	wanted, err := integerOf(a.value)
	return err == nil && wanted == present
}

// step is one operation of a write or command: the row that names it and its
// arguments.
type step struct {
	row       composition.CommandRow
	arguments []semreg.TypedField
}

// rule turns a Matter value into arguments. A rule that reads what the endpoint
// shows is observed. A rule that can reach several operations gives its steps in
// place of the arguments of its row.
type rule struct {
	observed  bool
	arguments func(ask) ([]semreg.TypedField, error)
	steps     func(ask) ([]step, error)
}

type inverse struct {
	unit     semreg.DefinitionID
	exponent int32
	offset   int64
}

var (
	centiCelsius  = inverse{unit: "unit.kelvin", exponent: -2, offset: 27315}
	milliampere   = inverse{unit: "unit.ampere", exponent: -3}
	milliwatt     = inverse{unit: "unit.watt", exponent: -3}
	seconds       = inverse{unit: "unit.second"}
	metrePerJoule = inverse{unit: "unit.metre_per_joule", exponent: -7}
)

var rules = map[string]rule{
	InverseCentiCelsiusToKelvin: {arguments: centiCelsius.alone("thermal.setpoint.temperature_setpoint")},
	InverseMilliampereToAmpere:  {arguments: milliampere.alone("evse.limit.allocated_current")},
	InverseSetpoint:             {observed: true, steps: setpoint(heatingSide, coolingSide)},
	InverseSetpointStep:         {observed: true, steps: setpointStep},
	InverseMinimumLimit:         {observed: true, arguments: userLimit(attrAbsMinHeat, attrMaxHeat, attrAbsMaxHeat)},
	InverseMaximumLimit:         {observed: true, arguments: userLimit(attrAbsMaxHeat, attrMinHeat, attrAbsMinHeat)},
	InverseSymbol:               {observed: true, arguments: symbolOfCode},
	InverseFixedSymbol:          {arguments: fixedSymbol},
	InverseOtherSymbol:          {observed: true, arguments: otherSymbol},
	InverseBoost:                {observed: true, arguments: boost},
	InversePower:                {observed: true, arguments: adjustPower},
	InversePowerEnd:             {observed: true, arguments: endPower},
	InverseEnableCharging:       {arguments: enableCharging},
	InverseChargeCurrent:        {arguments: chargeCurrent},
	InverseCoolingSetpoint:      {observed: true, steps: setpoint(coolingSide, heatingSide)},
	InverseMinimumCoolingLimit:  {observed: true, arguments: userLimit(attrAbsMinCool, attrMaxCool, attrAbsMaxCool)},
	InverseMaximumCoolingLimit:  {observed: true, arguments: userLimit(attrAbsMaxCool, attrMinCool, attrAbsMinCool)},
	InverseSystemMode:           {observed: true, steps: systemMode},
	InverseVehicleEfficiency:    {observed: true, steps: vehicleEfficiency},
}

// field is the argument of a Matter value: a decimal number without trailing
// zeros in the SI unit.
func (i inverse) field(argument string, matter int64) semreg.TypedField {
	coefficient, exponent := new(big.Int).Add(big.NewInt(matter), big.NewInt(i.offset)), i.exponent
	ten, rest := big.NewInt(10), new(big.Int)
	for coefficient.Sign() != 0 {
		shorter, _ := new(big.Int).QuoRem(coefficient, ten, rest)
		if rest.Sign() != 0 {
			break
		}
		coefficient, exponent = shorter, exponent+1
	}
	if coefficient.Sign() == 0 {
		exponent = 0
	}
	return semreg.TypedField{ID: semreg.DefinitionID(argument), Value: semreg.Value{
		Kind: semreg.ValueQuantity,
		Quantity: &semreg.Quantity{
			Number: semreg.Decimal{Coefficient: coefficient.String(), Exponent10: exponent},
			Unit:   i.unit,
		},
	}}
}

func (i inverse) alone(argument string) func(ask) ([]semreg.TypedField, error) {
	return func(a ask) ([]semreg.TypedField, error) {
		matter, err := integerOf(a.value)
		if err != nil {
			return nil, fmt.Errorf("command: %w", err)
		}
		return []semreg.TypedField{i.field(argument, matter)}, nil
	}
}

func symbolField(argument, token string) semreg.TypedField {
	id := semreg.DefinitionID(argument)
	return semreg.TypedField{ID: id, Value: semreg.Value{
		Kind: semreg.ValueSymbol, Symbol: &semreg.Symbol{Namespace: id, Token: token, Known: true},
	}}
}

func booleanField(argument string, value bool) semreg.TypedField {
	return semreg.TypedField{ID: semreg.DefinitionID(argument), Value: semreg.Value{Kind: semreg.ValueBoolean, Boolean: &value}}
}

func sorted(fields []semreg.TypedField) []semreg.TypedField {
	slices.SortFunc(fields, func(a, b semreg.TypedField) int { return cmp.Compare(a.ID, b.ID) })
	return fields
}

func constraint(format string, args ...any) error {
	return spec.Errorf(im.StatusConstraintError, "command: "+format, args...)
}

// reported returns the value of the first of the thermostat attributes that the
// endpoint has.
func (a ask) reported(attributes ...uint32) (int64, error) {
	for _, attribute := range attributes {
		if value, ok := a.seen.Value(a.row.PartKey, clusterThermostat, attribute); ok {
			return integerOf(value)
		}
	}
	return 0, ErrUnobserved
}

// side is one side of a thermostat: its feature, its setpoint and the limits of
// it. away is the direction in which the setpoint of the other side lies.
type side struct {
	feature, setpoint                        uint32
	minimum, absMinimum, maximum, absMaximum uint32
	away                                     int64
}

var (
	heatingSide = side{featureHeating, attrHeatingSetpoint, attrMinHeat, attrAbsMinHeat, attrMaxHeat, attrAbsMaxHeat, 1}
	coolingSide = side{featureCooling, attrCoolingSetpoint, attrMinCool, attrAbsMinCool, attrMaxCool, attrAbsMaxCool, -1}
)

// limits returns the reported limits of the setpoint of a side. A user limit
// counts before the absolute one.
func (a ask) limits(s side) (low, high int64, err error) {
	if low, err = a.reported(s.minimum, s.absMinimum); err != nil {
		return 0, 0, err
	}
	high, err = a.reported(s.maximum, s.absMaximum)
	return low, high, err
}

func (a ask) withinLimits(s side, value int64) error {
	low, high, err := a.limits(s)
	if err != nil {
		return err
	}
	if value < low || value > high {
		return constraint("setpoint %d is outside the limits %d to %d", value, low, high)
	}
	return nil
}

// features is the FeatureMap the endpoint reports.
func (a ask) features() (uint32, error) {
	features, err := a.reported(attrFeatureMap)
	return uint32(features), err
}

// deadBand returns the dead band in steps of the setpoints and whether the row
// keeps one: a two-sided row of an endpoint with AutoMode.
func (a ask) deadBand() (int64, bool, error) {
	if a.row.Other == nil {
		return 0, false, nil
	}
	features, err := a.features()
	if err != nil || features&featureAutoMode == 0 {
		return 0, false, err
	}
	band, err := a.reported(attrDeadBand)
	return band * 10, true, err
}

// of returns the ask for the operation of a row. Where the resource does not
// publish the fact the row sets, the row's fallback operation takes its place.
func (a ask) of(row composition.CommandRow) ask {
	a.row, a.argument = row, row.Argument
	if fallback := row.Fallback; fallback != nil && !a.seen.Published(row.Argument) {
		a.row.Operation, a.row.Capability, a.argument = fallback.Operation, fallback.Capability, fallback.Argument
	}
	return a
}

// setpointOf is the step that sets the setpoint of the ask to value.
func (a ask) setpointOf(value int64) step {
	return step{row: a.row, arguments: []semreg.TypedField{centiCelsius.field(a.argument, value)}}
}

// companion appends the request for the setpoint of the other side, set by the
// row paired, where value, set on the side own, comes closer to it than the dead
// band.
func (a ask) companion(steps []step, own, other side, paired composition.CommandRow, value, band int64) ([]step, error) {
	present, err := a.reported(other.setpoint)
	if err != nil {
		return nil, err
	}
	wanted := value + own.away*band
	if (wanted-present)*own.away <= 0 {
		return steps, nil
	}
	if err := a.withinLimits(other, wanted); err != nil {
		return nil, err
	}
	return append(steps, a.of(paired).setpointOf(wanted)), nil
}

// setpoint is the write of the setpoint of the side own.
func setpoint(own, other side) func(ask) ([]step, error) {
	return func(a ask) ([]step, error) {
		written := a.of(a.row)
		matter, err := integerOf(a.value)
		if err != nil {
			return nil, fmt.Errorf("command: %w", err)
		}
		if err := a.withinLimits(own, matter); err != nil {
			return nil, err
		}
		steps := []step{written.setpointOf(matter)}
		band, keeps, err := a.deadBand()
		if err != nil || !keeps {
			return steps, err
		}
		return a.companion(steps, own, other, *a.row.Other, matter, band)
	}
}

// named returns the sides a Mode of SetpointRaiseLower moves and the row of
// each. A row of one side has the heating side alone.
func (a ask) named(mode thermostat.SetpointRaiseLowerModeEnum) (sides []side, rows []composition.CommandRow, err error) {
	features := featureHeating
	if a.row.Other != nil {
		if features, err = a.features(); err != nil {
			return nil, nil, err
		}
	}
	both := mode == thermostat.SetpointRaiseLowerModeBoth
	if (both || mode == thermostat.SetpointRaiseLowerModeHeat) && features&featureHeating != 0 {
		sides, rows = append(sides, heatingSide), append(rows, a.row)
	}
	if (both || mode == thermostat.SetpointRaiseLowerModeCool) && features&featureCooling != 0 && a.row.Other != nil {
		sides, rows = append(sides, coolingSide), append(rows, *a.row.Other)
	}
	if len(sides) == 0 {
		return nil, nil, fmt.Errorf("%w: the mode names no setpoint that is served", ErrRefused)
	}
	return sides, rows, nil
}

// moved returns the setpoint of a side moved by amount, in setpoint steps, up to
// the reported limits and, with a dead band, up to where the other side can
// still keep it.
func (a ask) moved(s side, amount, band int64, keeps bool) (int64, error) {
	if _, ok := a.seen.Fact(a.argument); !ok {
		return 0, ErrUnobserved
	}
	observed, err := a.reported(s.setpoint)
	if err != nil {
		return 0, err
	}
	low, high, err := a.limits(s)
	if err != nil {
		return 0, err
	}
	if keeps && s.feature == featureHeating {
		_, cooling, err := a.limits(coolingSide)
		if err != nil {
			return 0, err
		}
		high = min(high, cooling-band)
	} else if keeps {
		heating, _, err := a.limits(heatingSide)
		if err != nil {
			return 0, err
		}
		low = max(low, heating+band)
	}
	value := min(max(observed+amount, low), high)
	return value, a.withinLimits(s, value)
}

func setpointStep(a ask) ([]step, error) {
	request, ok := spec.RequestOf[thermostat.SetpointRaiseLowerRequest](a.value)
	if !ok {
		return nil, fmt.Errorf("%w: %T", ErrRefused, a.value)
	}
	sides, rows, err := a.named(request.Mode)
	if err != nil {
		return nil, err
	}
	band, keeps, err := a.deadBand()
	if err != nil {
		return nil, err
	}
	var steps []step
	var value int64
	for i, s := range sides {
		own := a.of(rows[i])
		// Amount is in steps of 0.1 kelvin, the setpoint in steps of 0.01.
		if value, err = own.moved(s, int64(request.Amount)*10, band, keeps); err != nil {
			return nil, err
		}
		steps = append(steps, own.setpointOf(value))
	}
	if !keeps || len(sides) != 1 {
		return steps, nil
	}
	// The other side is then moved as a write of this one moves it.
	if sides[0].feature == featureHeating {
		return a.companion(steps, heatingSide, coolingSide, *a.row.Other, value, band)
	}
	return a.companion(steps, coolingSide, heatingSide, a.row, value, band)
}

// systemMode is the write of the SystemMode of a zone: off to each side it turns
// off and auto to each side it turns on. The reported value requests nothing.
func systemMode(a ask) ([]step, error) {
	if a.shown(attrSystemMode) {
		return nil, nil
	}
	code, err := integerOf(a.value)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	if code < 0 || a.row.Other == nil || len(a.row.Symbols[uint64(code)]) == 0 {
		return nil, fmt.Errorf("%w: %d", ErrRefused, code)
	}
	features, err := a.features()
	if err != nil {
		return nil, err
	}
	if need := a.row.Needs[uint64(code)]; features&need != need {
		return nil, fmt.Errorf("%w: %d needs a feature the endpoint does not have", ErrRefused, code)
	}
	var steps []step
	for _, s := range []struct {
		feature uint32
		row     composition.CommandRow
	}{{featureHeating, a.row}, {featureCooling, *a.row.Other}} {
		if features&s.feature == 0 {
			continue
		}
		wanted := s.row.Symbols[uint64(code)][0]
		observed, ok := a.seen.Fact(s.row.Argument)
		if ok && observed.Symbol != nil && observed.Symbol.Known && (lastPart(observed.Symbol.Token) == "off") == (wanted == "off") {
			continue
		}
		steps = append(steps, step{row: s.row, arguments: []semreg.TypedField{symbolField(s.row.Argument, wanted)}})
	}
	return steps, nil
}

// userLimit is the write of a user limit. It lies between the absolute limit of
// its own side and the reported limit of the other side.
func userLimit(own uint32, other ...uint32) func(ask) ([]semreg.TypedField, error) {
	return func(a ask) ([]semreg.TypedField, error) {
		matter, err := integerOf(a.value)
		if err != nil {
			return nil, fmt.Errorf("command: %w", err)
		}
		near, err := a.reported(own)
		if err != nil {
			return nil, err
		}
		far, err := a.reported(other...)
		if err != nil {
			return nil, err
		}
		if matter < min(near, far) || matter > max(near, far) {
			return nil, constraint("limit %d is outside %d to %d", matter, min(near, far), max(near, far))
		}
		return []semreg.TypedField{centiCelsius.field(a.argument, matter)}, nil
	}
}

func symbolOfCode(a ask) ([]semreg.TypedField, error) {
	code, err := integerOf(a.value)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	symbols := a.row.Symbols[uint64(code)]
	if code < 0 || len(symbols) == 0 {
		if a.row.Choices != "" {
			return nil, fmt.Errorf("%w: %d", ErrNotOffered, code)
		}
		return nil, fmt.Errorf("%w: %d", ErrRefused, code)
	}
	if need := a.row.Needs[uint64(code)]; need != 0 {
		value, _ := a.seen.Value(a.row.PartKey, a.row.ClusterID, attrFeatureMap)
		if features, err := integerOf(value); err != nil || uint32(features)&need == 0 {
			return nil, fmt.Errorf("%w: %d needs a feature the endpoint does not have", ErrRefused, code)
		}
	}
	if a.row.Choices == "" {
		return []semreg.TypedField{symbolField(a.argument, symbols[0])}, nil
	}
	choices, ok := a.seen.Fact(a.row.Choices)
	if !ok {
		return nil, ErrUnobserved
	}
	for _, symbol := range symbols {
		if slices.ContainsFunc(choices.Symbols, func(s semreg.Symbol) bool { return s.Known && lastPart(s.Token) == symbol }) {
			return []semreg.TypedField{symbolField(a.argument, symbol)}, nil
		}
	}
	return nil, fmt.Errorf("%w: %d", ErrNotOffered, code)
}

func lastPart(token string) string { return token[strings.LastIndex(token, ".")+1:] }

func fixedSymbol(a ask) ([]semreg.TypedField, error) {
	return []semreg.TypedField{symbolField(a.argument, a.row.Symbol)}, nil
}

func otherSymbol(a ask) ([]semreg.TypedField, error) {
	observed, ok := a.seen.Fact(a.argument)
	if !ok || observed.Symbol == nil || !observed.Symbol.Known {
		return nil, ErrUnobserved
	}
	code := uint64(0)
	if lastPart(observed.Symbol.Token) == a.row.Symbols[0][0] {
		code = 1
	}
	return []semreg.TypedField{symbolField(a.argument, a.row.Symbols[code][0])}, nil
}

func boost(a ask) ([]semreg.TypedField, error) {
	request, ok := spec.RequestOf[waterheatermanagement.BoostRequest](a.value)
	info := request.BoostInfo
	if !ok || info.Duration == 0 {
		return nil, fmt.Errorf("%w: a boost needs a duration", ErrRefused)
	}
	if info.TargetPercentage != nil || info.TargetReheat != nil {
		return nil, fmt.Errorf("%w: the endpoint reports no tank percentage", ErrRefused)
	}
	fields := []semreg.TypedField{symbolField(a.argument, a.row.Symbol), seconds.field(fieldBoostDuration, int64(info.Duration))}
	if info.OneShot != nil {
		fields = append(fields, booleanField(fieldBoostOneShot, *info.OneShot))
	}
	if info.EmergencyBoost != nil {
		fields = append(fields, booleanField(fieldBoostEmergency, *info.EmergencyBoost))
	}
	if info.TemporarySetpoint != nil {
		temporary := int64(*info.TemporarySetpoint)
		if err := a.withinLimits(heatingSide, temporary); err != nil {
			return nil, err
		}
		fields = append(fields, centiCelsius.field(fieldBoostSetpoint, temporary))
	}
	return sorted(fields), nil
}

func adjustPower(a ask) ([]semreg.TypedField, error) {
	request, ok := spec.RequestOf[deviceenergymanagement.PowerAdjustRequestRequest](a.value)
	if !ok {
		return nil, fmt.Errorf("%w: %T", ErrRefused, a.value)
	}
	served, _ := a.seen.Value(a.row.PartKey, a.row.ClusterID, attrPowerAdjustment)
	capability, ok := spec.RequestOf[deviceenergymanagement.PowerAdjustCapabilityStruct](served)
	if !ok || capability.PowerAdjustCapability.Null {
		return nil, constraint("the endpoint has no power adjustment")
	}
	if !slices.ContainsFunc(capability.PowerAdjustCapability.Value, func(entry deviceenergymanagement.PowerAdjustStruct) bool {
		return request.Power >= entry.MinPower && request.Power <= entry.MaxPower &&
			request.Duration >= entry.MinDuration && request.Duration <= entry.MaxDuration
	}) {
		return nil, constraint("no power adjustment admits the power and the duration")
	}
	cause, forbidden := "local_optimization", deviceenergymanagement.OptOutStateLocalOptOut
	if request.Cause != deviceenergymanagement.AdjustmentCauseLocalOptimization {
		cause, forbidden = "grid_optimization", deviceenergymanagement.OptOutStateGridOptOut
	}
	optOut, err := a.energy(attrOptOutState)
	if err != nil {
		return nil, err
	}
	if optOut == int64(forbidden) || optOut == int64(deviceenergymanagement.OptOutStateOptOut) {
		return nil, constraint("the opt-out state does not permit the cause")
	}
	state, err := a.energy(attrESAState)
	if err != nil {
		return nil, err
	}
	if state != int64(deviceenergymanagement.ESAStateOnline) && state != int64(deviceenergymanagement.ESAStatePowerAdjustActive) {
		return nil, spec.Errorf(im.StatusFailure, "command: the appliance is in state %d", state)
	}
	return sorted([]semreg.TypedField{
		milliwatt.field(a.argument, request.Power),
		seconds.field(fieldRequestedDuration, int64(request.Duration)),
		symbolField(fieldRequestCause, cause),
	}), nil
}

// current is the argument of a charging current, which the data model does not let
// be negative.
func current(argument string, milliamperes int64) (semreg.TypedField, error) {
	if milliamperes < 0 {
		return semreg.TypedField{}, constraint("current %d is negative", milliamperes)
	}
	return milliampere.field(argument, milliamperes), nil
}

func chargeCurrent(a ask) ([]semreg.TypedField, error) {
	matter, err := integerOf(a.value)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	limit, err := current(a.argument, matter)
	return []semreg.TypedField{limit}, err
}

func enableCharging(a ask) ([]semreg.TypedField, error) {
	request, ok := spec.RequestOf[energyevse.EnableChargingRequest](a.value)
	if !ok {
		return nil, fmt.Errorf("%w: %T", ErrRefused, a.value)
	}
	minimum, err := current(fieldMinimumCurrent, request.MinimumChargeCurrent)
	if err != nil {
		return nil, err
	}
	maximum, err := current(fieldMaximumCurrent, request.MaximumChargeCurrent)
	if err != nil {
		return nil, err
	}
	fields := []semreg.TypedField{symbolField(a.argument, a.row.Symbol), minimum, maximum}
	if until := request.ChargingEnabledUntil; !until.Null {
		at := time.Unix(int64(until.Value)+matterEpoch, 0).UnixNano()
		fields = append(fields, semreg.TypedField{ID: fieldChargingUntil, Value: semreg.Value{Kind: semreg.ValueTime, Time: &semreg.TimePoint{
			UnixNanoseconds: semreg.Int64(strconv.FormatInt(at, 10)), ClockID: "clock.utc", UncertaintyNS: "0",
		}}})
	}
	return sorted(fields), nil
}

func (a ask) energy(attribute uint32) (int64, error) {
	value, ok := a.seen.Value(a.row.PartKey, a.row.ClusterID, attribute)
	if !ok {
		return 0, ErrUnobserved
	}
	return integerOf(value)
}

func endPower(a ask) ([]semreg.TypedField, error) {
	state, err := a.energy(attrESAState)
	if err != nil {
		return nil, err
	}
	if state != int64(deviceenergymanagement.ESAStatePowerAdjustActive) {
		return nil, spec.Errorf(im.StatusInvalidInState, "command: no power adjustment is active")
	}
	power, ok := a.seen.Fact(a.argument)
	if !ok {
		return nil, ErrUnobserved
	}
	return sorted([]semreg.TypedField{
		{ID: semreg.DefinitionID(a.argument), Value: power}, seconds.field(fieldRequestedDuration, 0),
	}), nil
}

// vehicleEfficiency is the write of an efficiency, whose row names the attribute.
// A metre for each kilowatt-hour is 1/3600000 m/J, which few decimals state
// exactly. The argument has seven decimal places, the fewest with which every
// value of the attribute reads back as written.
func vehicleEfficiency(a ask) ([]step, error) {
	if a.value == nil {
		if _, shown := a.seen.Value(a.row.PartKey, a.row.ClusterID, a.row.ElementID); shown {
			return nil, fmt.Errorf("%w: no operation makes the efficiency unknown", ErrRefused)
		}
		return nil, nil
	}
	matter, err := integerOf(a.value)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	// matter * 10^7 / 3600000 is matter * 25 / 9, which is never halfway.
	argument := metrePerJoule.field(a.row.Argument, (matter*25+4)/9)
	return []step{{row: a.row, arguments: []semreg.TypedField{argument}}}, nil
}

func integerOf(v any) (int64, error) {
	rv := reflect.ValueOf(v)
	for rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) {
		if rv.IsNil() {
			return 0, fmt.Errorf("value is null")
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return 0, fmt.Errorf("value is null")
	}
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > 1<<63-1 {
			return 0, fmt.Errorf("value %d does not fit a signed 64-bit integer", u)
		}
		return int64(u), nil
	case reflect.Struct:
		return singleInteger(rv)
	}
	return 0, fmt.Errorf("value of kind %s is not an integer", rv.Kind())
}

func singleInteger(rv reflect.Value) (int64, error) {
	var found reflect.Value
	for i := 0; i < rv.NumField(); i++ {
		if !rv.Type().Field(i).IsExported() {
			continue
		}
		if found.IsValid() {
			return 0, fmt.Errorf("request carries more than one field")
		}
		found = rv.Field(i)
	}
	if !found.IsValid() {
		return 0, fmt.Errorf("request carries no field")
	}
	switch found.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return integerOf(found.Interface())
	}
	return 0, fmt.Errorf("request field of kind %s is not an integer", found.Kind())
}
