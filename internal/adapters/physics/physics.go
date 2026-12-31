// Package physics is Crimson's mechanics and heat domain: mass-spring
// networks, projectiles, planar and spatial rigid bodies, pendulums, points
// joined by rigid rods, and heat conduction. The mass-spring solver is built
// in; everything else is integrated by SciPy in a sandboxed process.
package physics

import (
	"context"
	_ "embed"

	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

//go:embed physics.py
var script string

const domain = "physics"

var needs = []string{"python:numpy,scipy"}

// solve runs one model of physics.py.
func solve(ctx context.Context, env *op.Env, model string) (*op.Result, error) {
	py, err := env.Python("numpy", "scipy")
	if err != nil {
		return nil, err
	}
	return env.Script(ctx, py, "physics", script, nil, map[string]any{"model": model, "params": env.Params})
}

func register(model string, s op.Spec) {
	s.Domain, s.Needs = domain, needs
	op.Register(op.Func{S: s, F: func(ctx context.Context, env *op.Env) (*op.Result, error) {
		return solve(ctx, env, model)
	}})
}

// span is the pair of time settings every transient model takes.
func span(duration, step string) []schema.Field {
	return []schema.Field{
		schema.F("duration", schema.Qty("Duration", "s").Pos().With(duration)),
		schema.F("dt", schema.Qty("Output step", "s").Pos().With(step).Doc("Spacing of the recorded samples, at most 100,000; the integrator picks its own steps.")),
	}
}

func gravity() *schema.Schema {
	return schema.Qty("Gravity", "m/s^2").AtLeast(0).With("9.81 m/s^2")
}

func fields(f []schema.Field, more ...schema.Field) *schema.Schema {
	return schema.Obj(append(f, more...)...)
}

func init() {
	register("projectile", op.Spec{
		ID: "physics.projectile", Title: "Projectile", Summary: "Flight of a point mass with optional quadratic air drag.",
		Params: fields([]schema.Field{
			schema.F("speed", schema.Qty("Launch speed", "m/s").Pos().With("30 m/s")),
			schema.F("angle", schema.Qty("Launch angle", "deg").With("45 deg").Doc("Above the horizontal.")),
			schema.F("height", schema.Qty("Launch height", "m").AtLeast(0).With("0 m")),
			schema.F("gravity", schema.Qty("Gravity", "m/s^2").Pos().With("9.81 m/s^2")),
			schema.F("drag", schema.Qty("Drag per speed squared", "1/m").AtLeast(0).With(0.0).Doc("rho*Cd*A/(2m); 0 for none.")),
		}, append(span("30 s", "0.02 s"), schema.F("stop_at_ground", schema.Bool("Stop at the ground").With(true)))...),
		Metrics: []op.MetricDoc{{Name: "apogee", Unit: "m", Description: "highest point above the ground"}, {Name: "range", Unit: "m", Description: "horizontal distance at ground level"},
			{Name: "flight_time", Unit: "s", Description: "time until the ground is reached"}, {Name: "impact_speed", Unit: "m/s", Description: "speed at the ground"}},
		Assumptions: []string{"Point mass, uniform gravity, flat ground at height 0, still air of constant density."},
	})
	register("planar-bodies", op.Spec{
		ID: "physics.planar-bodies", Title: "Planar rigid bodies", Summary: "Independent free bodies in a plane under gravity, constant forces and torques.",
		Params: fields([]schema.Field{schema.R("bodies", list("Bodies", 32, schema.Obj(
			schema.R("name", schema.Str("Name")),
			schema.R("mass", schema.Qty("Mass", "kg").Pos()),
			schema.R("inertia", schema.Qty("Moment of inertia", "kg*m^2").Pos()),
			schema.F("x", schema.Qty("x", "m").With(0.0)),
			schema.F("y", schema.Qty("y", "m").With(0.0)),
			schema.F("theta", schema.Qty("Orientation", "rad").With(0.0)),
			schema.F("vx", schema.Qty("x velocity", "m/s").With(0.0)),
			schema.F("vy", schema.Qty("y velocity", "m/s").With(0.0)),
			schema.F("omega", schema.Qty("Angular velocity", "rad/s").With(0.0)),
			schema.F("gravity", gravity()),
			schema.F("torque", schema.Qty("Torque", "N*m").With(0.0)),
			schema.F("forces", list("Forces", 32, schema.Obj(
				schema.F("fx", schema.Qty("World x force", "N").With(0.0)),
				schema.F("fy", schema.Qty("World y force", "N").With(0.0)),
				schema.F("point_x", schema.Qty("Body-frame x of the point", "m").With(0.0)),
				schema.F("point_y", schema.Qty("Body-frame y of the point", "m").With(0.0)),
			)).With([]any{})),
		)))}, span("5 s", "0.02 s")...),
		Metrics: []op.MetricDoc{{Name: "final_x", Unit: "m", Description: "also final_y, final_theta, final_vx, final_vy, final_omega; prefixed with the body name when there are several"},
			{Name: "energy_balance_error", Description: "mismatch between energy and work done"}},
		Assumptions: []string{"Bodies do not touch or interact. Forces are constant in the world frame and act at points fixed in the body."},
	})
	register("pendulum", op.Spec{
		ID: "physics.pendulum", Title: "Pendulum", Summary: "Simple pendulum at any amplitude, with its exact period.",
		Params: fields([]schema.Field{
			schema.F("length", schema.Qty("Length", "m").Pos().With("1 m")),
			schema.F("gravity", schema.Qty("Gravity", "m/s^2").Pos().With("9.81 m/s^2")),
			schema.F("angle", schema.Qty("Release angle", "deg").Range(-180, 180).With("20 deg")),
			schema.F("omega", schema.Qty("Release angular velocity", "rad/s").With(0.0)),
			schema.F("damping", schema.Qty("Damping rate", "1/s").AtLeast(0).With(0.0).Doc("c in theta'' = -(g/L) sin(theta) - c theta'.")),
		}, span("20 s", "0.01 s")...),
		Metrics: []op.MetricDoc{{Name: "period", Unit: "s", Description: "measured swing period"}, {Name: "exact_period", Unit: "s", Description: "from the complete elliptic integral (undamped only)"},
			{Name: "small_angle_period", Unit: "s", Description: "2 pi sqrt(L/g)"}, {Name: "period_ratio", Description: "period over small-angle period"},
			{Name: "period_error", Description: "relative difference from exact_period"}, {Name: "max_angle", Unit: "deg", Description: "largest deflection"},
			{Name: "energy_balance_error", Description: "change of energy plus dissipated energy"}},
		Assumptions: []string{"Point mass on a rigid massless rod, fixed frictionless pivot."},
	})
	register("linkage", op.Spec{
		ID: "physics.linkage", Title: "Points and rods", Summary: "Point masses joined by rigid rods in a plane: multiple pendulums, chains, four-bar linkages.",
		Params: fields([]schema.Field{
			schema.R("points", list("Points", 40, schema.Obj(
				schema.R("name", schema.Str("Name")),
				schema.F("fixed", schema.Bool("Fixed").With(false)),
				schema.F("mass", schema.Qty("Mass", "kg").Pos().With("1 kg")),
				schema.R("x", schema.Qty("x", "m")),
				schema.R("y", schema.Qty("y", "m")),
				schema.F("vx", schema.Qty("x velocity", "m/s").With(0.0)),
				schema.F("vy", schema.Qty("y velocity", "m/s").With(0.0)),
			))),
			schema.R("rods", list("Rods", 80, schema.Obj(schema.R("a", schema.Str("From")), schema.R("b", schema.Str("To"))))),
			schema.F("gravity", gravity()),
			schema.F("stabilization", schema.Qty("Constraint stabilization", "1/s").Range(0, 100).With(0.0).Adv().Doc("Baumgarte rate that pulls rod lengths back; it costs a little energy accuracy.")),
		}, span("10 s", "0.01 s")...),
		Metrics: []op.MetricDoc{{Name: "energy_drift", Description: "change of total energy over the peak kinetic energy"}, {Name: "constraint_error", Description: "largest relative change of a rod length"},
			{Name: "degrees_of_freedom", Description: "free coordinates minus independent rods"}, {Name: "max_force_<a>_<b>", Unit: "N", Description: "largest tension in the rod from a to b"}},
		Assumptions: []string{"Frictionless joints, massless rods whose length is the start distance, no contact between parts.",
			"Motion of a double pendulum at large angles is chaotic: small differences in input grow quickly, so compare energy and short times."},
	})
	register("rotation-3d", op.Spec{
		ID: "physics.rotation-3d", Title: "Rotation in space", Summary: "Attitude of a rigid body from Euler's equations: precession, tumbling and the intermediate-axis flip.",
		Params: fields([]schema.Field{
			schema.R("ix", schema.Qty("Inertia about x", "kg*m^2").Pos()),
			schema.R("iy", schema.Qty("Inertia about y", "kg*m^2").Pos()),
			schema.R("iz", schema.Qty("Inertia about z", "kg*m^2").Pos()),
			schema.F("omega_x", schema.Qty("Angular velocity about x", "rad/s").With(0.0)),
			schema.F("omega_y", schema.Qty("Angular velocity about y", "rad/s").With(0.0)),
			schema.F("omega_z", schema.Qty("Angular velocity about z", "rad/s").With(0.0)),
			schema.F("torque_x", schema.Qty("Body-fixed torque about x", "N*m").With(0.0)),
			schema.F("torque_y", schema.Qty("Body-fixed torque about y", "N*m").With(0.0)),
			schema.F("torque_z", schema.Qty("Body-fixed torque about z", "N*m").With(0.0)),
		}, span("20 s", "0.01 s")...),
		Metrics: []op.MetricDoc{{Name: "half_period", Unit: "s", Description: "mean time between sign changes of the middle-axis rate"}, {Name: "exact_half_period", Unit: "s", Description: "from Jacobi's elliptic solution"},
			{Name: "momentum_drift", Description: "change of the space-fixed angular momentum (torque-free)"}, {Name: "energy_balance_error", Description: "mismatch between kinetic energy and work"},
			{Name: "max_tilt_z", Unit: "deg", Description: "largest tilt of the body z axis"}},
		Assumptions: []string{"x, y and z are the body's principal axes through its centre of mass; torques are constant in the body frame."},
	})

	edge := func(title string) *schema.Schema {
		return schema.Obj(
			schema.F("type", schema.Pick("Condition", "flux", "temperature", "convection")),
			schema.F("temperature", schema.Qty("Temperature", "degC").With(0.0).Doc("Of the surface, or of the fluid for convection.")),
			schema.F("flux", schema.Qty("Heat flux into the body", "W/m^2").With(0.0).Doc("0 is an insulated face.")),
			schema.F("h", schema.Qty("Convection coefficient", "W/(m^2*K)").AtLeast(0).With(0.0)),
		).Doc(title)
	}
	material := []schema.Field{
		schema.F("conductivity", schema.Qty("Conductivity", "W/(m*K)").Pos().With(50.0)),
		schema.F("density", schema.Qty("Density", "kg/m^3").Pos().With(7850.0).Doc("Used by transients only.")),
		schema.F("heat_capacity", schema.Qty("Specific heat", "J/(kg*K)").Pos().With(460.0).Doc("Used by transients only.")),
		schema.F("source", schema.Qty("Heat generated per volume", "W/m^3").With(0.0)),
		schema.F("mode", schema.Pick("Mode", "steady", "transient")),
		schema.F("initial", schema.Qty("Start temperature", "degC").With(20.0)),
	}
	with := func(a ...[]schema.Field) *schema.Schema {
		var all []schema.Field
		for _, f := range a {
			all = append(all, f...)
		}
		return schema.Obj(all...)
	}
	heat := []string{"Constant, isotropic material properties and constant boundary conditions; no radiation."}
	register("heat-1d", op.Spec{
		ID: "physics.heat-1d", Title: "Heat conduction in a slab", Summary: "Steady or transient conduction through a slab, compared with the analytical solution.",
		Params: with([]schema.Field{
			schema.F("length", schema.Qty("Thickness", "m").Pos().With("0.1 m")),
			schema.F("cells", schema.Int("Cells").Range(2, 5000).With(100.0)),
			schema.F("left", edge("Left face (x = 0)")), schema.F("right", edge("Right face")),
			schema.F("probe", schema.Qty("Probe position", "m").AtLeast(0).With(0.0)),
		}, material, span("600 s", "5 s")),
		Metrics: []op.MetricDoc{{Name: "probe_temperature", Unit: "degC", Description: "computed temperature at the probe at the end"}, {Name: "exact_probe_temperature", Unit: "degC", Description: "analytical temperature there"},
			{Name: "rms_error", Unit: "K", Description: "difference from the analytical solution"}, {Name: "relative_error", Description: "rms_error over the temperature range"},
			{Name: "heat_in_left", Unit: "W/m^2", Description: "heat entering at the end; also heat_in_right"}, {Name: "heat_balance_error", Description: "net steady heat flow over the largest"}},
		Assumptions: heat,
	})
	register("heat-2d", op.Spec{
		ID: "physics.heat-2d", Title: "Heat conduction in a plate", Summary: "Steady or transient conduction in a rectangle with a condition on each edge.",
		Params: with([]schema.Field{
			schema.F("width", schema.Qty("Width", "m").Pos().With("1 m")), schema.F("height", schema.Qty("Height", "m").Pos().With("1 m")),
			schema.F("nx", schema.Int("Cells along x").Range(2, 1000).With(40.0)), schema.F("ny", schema.Int("Cells along y").Range(2, 1000).With(40.0)),
			schema.F("left", edge("Left edge (x = 0)")), schema.F("right", edge("Right edge")),
			schema.F("bottom", edge("Bottom edge (y = 0)")), schema.F("top", edge("Top edge")),
			schema.F("probe_x", schema.Qty("Probe x", "m").AtLeast(0).With(0.0)), schema.F("probe_y", schema.Qty("Probe y", "m").AtLeast(0).With(0.0)),
		}, material, span("600 s", "10 s")),
		Metrics: []op.MetricDoc{{Name: "probe_temperature", Unit: "degC", Description: "temperature at the probe at the end"}, {Name: "max_temperature", Unit: "degC", Description: "highest cell temperature"},
			{Name: "heat_in_left", Unit: "W/m", Description: "heat entering per metre of depth; also right, bottom, top"}, {Name: "heat_balance_error", Description: "net steady heat flow over the largest"}},
		Assumptions: append([]string{"No variation through the depth of the plate."}, heat...),
	})
}

func list(title string, limit int, item *schema.Schema) *schema.Schema {
	s := schema.ArrayOf(title, item)
	s.MaxItems = limit
	return s
}
