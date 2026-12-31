package systems

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"text/template"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

//go:embed motor.mo.tmpl
var motorSource string

var motorTemplate = template.Must(template.New("motor").Funcs(template.FuncMap{"num": num}).Parse(motorSource))

func init() {
	op.Register(op.Func{S: op.Spec{
		ID: "systems.motor-thermal", Domain: domain, Title: "DC motor with winding heating", Needs: []string{"omc"},
		Summary: "Speed, current and winding temperature of a brushed DC motor whose resistance rises as it warms.",
		Params: schema.Obj(
			schema.F("voltage", schema.Qty("Supply voltage", "V").Pos().With("12 V")),
			schema.F("resistance", schema.Qty("Winding resistance at 20 degC", "ohm").Pos().With("0.5 ohm")),
			schema.F("temperature_coefficient", schema.Qty("Resistance rise", "1/K").AtLeast(0).With(0.00393).Doc("0.00393 per kelvin is copper.")),
			schema.F("torque_constant", schema.Qty("Torque constant", "N*m/A").Pos().With(0.05).Doc("Equal to the back-EMF constant in V*s/rad.")),
			schema.F("inertia", schema.Qty("Rotor and load inertia", "kg*m^2").Pos().With(1e-3)),
			schema.F("friction", schema.Qty("Viscous friction", "N*m*s/rad").AtLeast(0).With(1e-3)),
			schema.F("load", schema.Qty("Load torque", "N*m").AtLeast(0).With(0.0)),
			schema.F("thermal_resistance", schema.Qty("Winding to ambient", "K/W").Pos().With(2.0)),
			schema.F("heat_capacity", schema.Qty("Winding heat capacity", "J/K").Pos().With(60.0)),
			schema.F("ambient", schema.Qty("Ambient temperature", "degC").With(20.0)),
			schema.F("duration", schema.Qty("Duration", "s").Pos().With("600 s")),
		),
		Metrics: []op.MetricDoc{{Name: "final_speed", Unit: "rad/s", Description: "speed at the end; also final_current, final_temperature, final_loss, and max_ and min_ of each"},
			{Name: "steady_temperature", Unit: "degC", Description: "winding temperature from the steady-state balance, solved separately"}, {Name: "steady_speed", Unit: "rad/s", Description: "speed from the same balance"},
			{Name: "energy_balance_error", Description: "largest mismatch between energy supplied, stored and given off, over the energy supplied"}},
		Assumptions: []string{"Winding inductance, iron losses and brush drop are neglected; one lumped winding temperature; all copper loss heats the winding.",
			"The load torque is constant and opposes rotation."},
	}, F: motorThermal})
}

func motorThermal(ctx context.Context, env *op.Env) (*op.Result, error) {
	omc, err := env.Tool("omc")
	if err != nil {
		return nil, err
	}
	v, r0, a, k := env.Float("voltage"), env.Float("resistance"), env.Float("temperature_coefficient"), env.Float("torque_constant")
	b, load, rth, ambient := env.Float("friction"), env.Float("load"), env.Float("thermal_resistance"), env.Float("ambient")
	resistance := func(t float64) float64 { return r0 * (1 + a*(t-20)) }
	if !(resistance(ambient) > 0) {
		return nil, errors.New("the winding resistance would not be positive at this ambient temperature")
	}
	if k*v/resistance(ambient) <= load {
		return nil, errors.New("the load torque is higher than the stall torque, so the motor does not start")
	}
	// Every value put into the model is a number, so no input can add code.
	var src bytes.Buffer
	if err := motorTemplate.Execute(&src, env.Params); err != nil {
		return nil, err
	}
	if _, err := env.Write("motor_thermal.mo", src.Bytes()); err != nil {
		return nil, err
	}
	res, err := simulate(ctx, env, omc, modelSource{file: "motor_thermal.mo", model: "MotorThermal"}, run{stop: env.Float("duration"), intervals: 2000, tolerance: 1e-9, solver: "dassl",
		names: []string{"temperature", "speed", "current", "loss", "supplied", "residual"}})
	if err != nil {
		return res, err
	}
	get := func(name string) float64 { return float64(res.Metrics[name].Value) }
	worst := max(math.Abs(get("max_residual")), math.Abs(get("min_residual")))
	res.Set("energy_balance_error", op.M(worst/get("final_supplied"), "", "mismatch of the energy balance over the energy supplied"))
	for _, n := range []string{"final_residual", "min_residual", "max_residual", "min_supplied", "max_supplied"} {
		delete(res.Metrics, n)
	}

	current := func(t float64) float64 { return (b*v + k*load) / (b*resistance(t) + k*k) }
	surplus := func(t float64) float64 {
		i := current(t)
		return resistance(t)*i*i - (t-ambient)/rth
	}
	lo, hi := ambient, ambient
	for hi < ambient+20000 && surplus(hi) > 0 {
		lo, hi = hi, hi+1
	}
	if surplus(hi) > 0 {
		res.Warnings = append(res.Warnings, "The winding never reaches a steady temperature: heating grows faster than cooling.")
		return res, nil
	}
	for range 80 {
		if mid := (lo + hi) / 2; surplus(mid) > 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	res.Set("steady_temperature", op.M(hi, "degC", "winding temperature after a long time, from the steady balance"))
	res.Set("steady_speed", op.M((v-resistance(hi)*current(hi))/k, "rad/s", "speed after a long time"))
	if hi > 155 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("The steady winding temperature of %.0f degC is above 155 degC, the limit of class F insulation.", hi))
	}
	return res, nil
}
