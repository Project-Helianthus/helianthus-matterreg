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
	// InverseSetpoint is a heating setpoint inside the reported limits.
	InverseSetpoint = "setpoint_within_limits"
	// InverseSetpointStep is the observed heating setpoint moved by the Amount of
	// SetpointRaiseLower, up to the reported limits.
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
)

// Attributes the checks of a command read.
const (
	clusterThermostat      uint32 = thermostat.ClusterID
	attrHeatingSetpoint    uint32 = thermostat.AttrOccupiedHeatingSetpoint
	attrAbsMinHeat         uint32 = thermostat.AttrAbsMinHeatSetpointLimit
	attrAbsMaxHeat         uint32 = thermostat.AttrAbsMaxHeatSetpointLimit
	attrMinHeat            uint32 = thermostat.AttrMinHeatSetpointLimit
	attrMaxHeat            uint32 = thermostat.AttrMaxHeatSetpointLimit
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

// rule turns a Matter value into arguments. A rule that reads what the endpoint
// shows is observed.
type rule struct {
	observed  bool
	arguments func(ask) ([]semreg.TypedField, error)
}

type inverse struct {
	unit     semreg.DefinitionID
	exponent int32
	offset   int64
}

var (
	centiCelsius = inverse{unit: "unit.kelvin", exponent: -2, offset: 27315}
	milliampere  = inverse{unit: "unit.ampere", exponent: -3}
	milliwatt    = inverse{unit: "unit.watt", exponent: -3}
	seconds      = inverse{unit: "unit.second"}
)

var rules = map[string]rule{
	InverseCentiCelsiusToKelvin: {arguments: centiCelsius.alone("thermal.setpoint.temperature_setpoint")},
	InverseMilliampereToAmpere:  {arguments: milliampere.alone("evse.limit.allocated_current")},
	InverseSetpoint:             {observed: true, arguments: setpoint},
	InverseSetpointStep:         {observed: true, arguments: setpointStep},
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

// limits returns the reported limits of the heating setpoint. A user limit
// counts before the absolute one.
func (a ask) limits() (low, high int64, err error) {
	if low, err = a.reported(attrMinHeat, attrAbsMinHeat); err != nil {
		return 0, 0, err
	}
	high, err = a.reported(attrMaxHeat, attrAbsMaxHeat)
	return low, high, err
}

func (a ask) withinLimits(value int64) error {
	low, high, err := a.limits()
	if err != nil {
		return err
	}
	if value < low || value > high {
		return constraint("setpoint %d is outside the limits %d to %d", value, low, high)
	}
	return nil
}

func setpoint(a ask) ([]semreg.TypedField, error) {
	matter, err := integerOf(a.value)
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	if err := a.withinLimits(matter); err != nil {
		return nil, err
	}
	return []semreg.TypedField{centiCelsius.field(a.argument, matter)}, nil
}

func setpointStep(a ask) ([]semreg.TypedField, error) {
	request, ok := spec.RequestOf[thermostat.SetpointRaiseLowerRequest](a.value)
	if !ok || (request.Mode != thermostat.SetpointRaiseLowerModeHeat && request.Mode != thermostat.SetpointRaiseLowerModeBoth) {
		return nil, fmt.Errorf("%w: only the heating setpoint is served", ErrRefused)
	}
	if _, ok := a.seen.Fact(a.argument); !ok {
		return nil, ErrUnobserved
	}
	observed, err := a.reported(attrHeatingSetpoint)
	if err != nil {
		return nil, err
	}
	low, high, err := a.limits()
	if err != nil {
		return nil, err
	}
	// Amount is in steps of 0.1 kelvin, the setpoint in steps of 0.01.
	moved := min(max(observed+int64(request.Amount)*10, low), high)
	return []semreg.TypedField{centiCelsius.field(a.argument, moved)}, nil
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
		if err := a.withinLimits(temporary); err != nil {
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
