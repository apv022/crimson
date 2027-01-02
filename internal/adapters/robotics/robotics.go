// Package robotics runs experiments (docs/LAB.md) in MuJoCo: motion, contacts,
// motors with their electrics and heat, rotors, sensors and controllers.
package robotics

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/apv022/crimson/internal/adapters/pylib"
	"github.com/apv022/crimson/internal/model"
	"github.com/apv022/crimson/internal/op"
	"github.com/apv022/crimson/internal/schema"
)

//go:embed *.py controllers/*.py
var runtime embed.FS

// compiledFile is the experiment as the runtime got it, kept with the run.
const compiledFile = "compiled.json"

// maxInput bounds one file that the compiler reads.
const maxInput = 64 << 20

// Both operations share everything but the right to run a project's Python.
func spec(id, title, summary string, risk op.Risk) op.Spec {
	overrides := schema.ArrayOf("Changed values", schema.Obj(
		schema.R("name", schema.Str("Value").Doc("Dotted path in the experiment, such as control.kp or actuators.shoulder.resistance; list items go by their name.")),
		schema.R("value", &schema.Schema{Type: schema.Any, Title: "New value", Description: `A number in SI, or text with a unit such as "24 V".`}),
	)).Doc("Replace values of the experiment without editing the file; sweeps use these.").With([]any{})
	overrides.MaxItems = 200
	return op.Spec{
		ID: id, Domain: "robotics", Title: title, Summary: summary, Risk: risk,
		Needs:   []string{"python:mujoco,numpy"},
		Timeout: 2 * time.Hour,
		Params: schema.Obj(
			schema.R("experiment", schema.FilePath("Experiment", ".json").Doc("An experiment file, such as experiments/arm.json.")),
			schema.F("duration", schema.Qty("Duration", "s").Pos().Doc("Empty keeps the experiment's own.")),
			schema.F("timestep", schema.Qty("Time step", "s").Pos().Adv().Doc("Empty keeps the experiment's own.")),
			schema.F("seed", schema.Int("Random seed").Range(0, 1<<31).Adv().Doc("For sensor noise. Empty keeps the experiment's own.")),
			schema.F("overrides", overrides),
		),
		Metrics: []op.MetricDoc{
			{Name: "final_<joint>_position, min_, max_", Unit: "rad", Description: "position of each joint (m for a slide)"},
			{Name: "peak_<joint>_speed", Unit: "rad/s", Description: "highest speed of each joint"},
			{Name: "peak_<joint>_force, peak_<joint>_moment", Unit: "N", Description: "highest force (N) and bending moment (N*m) that a joint carried; for stress studies"},
			{Name: "<joint>_period", Unit: "s", Description: "period of a free oscillation, without control"},
			{Name: "peak_<actuator>_drive_torque, rms_", Unit: "N*m", Description: "torque of each actuator at its joint"},
			{Name: "peak_<motor>_current, rms_, final_", Unit: "A", Description: "motor current"},
			{Name: "peak_<motor>_temperature, final_", Unit: "degC", Description: "winding temperature"},
			{Name: "<motor>_electrical_energy, _heat, _mechanical_energy", Unit: "J", Description: "energy drawn, lost in the winding and given to the joint"},
			{Name: "final_<rotor>_rotor_speed, peak_", Unit: "rad/s", Description: "rotor speed"},
			{Name: "final_<body>_x, _y, _z, max_<body>_height", Unit: "m", Description: "position of each free body"},
			{Name: "final_<body>_roll, _pitch, _yaw", Unit: "rad", Description: "attitude of each free body"},
			{Name: "final_<body>_vertical_acceleration, _yaw_acceleration", Unit: "m/s^2", Description: "acceleration upwards and about its own z axis (rad/s^2) at the end"},
			{Name: "peak_<body>_air_drag", Unit: "N", Description: "highest air drag, when the experiment has air"},
			{Name: "<sensor>_rms_error", Description: "RMS difference between a sensor and the true value"},
			{Name: "peak_contact_force", Unit: "N", Description: "highest force at one contact point"},
			{Name: "mechanical_energy_change", Unit: "J", Description: "drift or loss of potential plus kinetic energy"},
			{Name: "joint_friction_loss, contact_loss", Unit: "J", Description: "energy lost in joint friction and in contacts (not with RK4 or rotors)"},
			{Name: "energy_error", Unit: "J", Description: "what the energy balance misses; shows whether the time step is short enough (not with RK4 or rotors)"},
			{Name: "hold_<joint>_torque, _error, _ripple; tracking_rms, tracking_max; tool_error_rms, tool_error_max; equivalent_tip_load; grip_slip", Description: "with the controller joint-trajectory: means of the last settle time, and how far from the plan"},
			{Name: "steady_speed, steady_turn_rate, steady_radius; odometry_drift; heading_drift; waypoints_reached; final_goal_error; min_clearance", Description: "with the controller diff-drive"},
			{Name: "hover_rotor_speed, hover_power, hover_error_rms; position_error_rms, position_estimate_rms; saturated; control_lost; landing_error", Description: "with the controller quadrotor"},
			{Name: "real_time_factor", Description: "simulated time over computing time"},
		},
		Assumptions: []string{"Rigid bodies and joints without play; MuJoCo's soft contact and friction model."},
	}
}

func init() {
	link := func(read func(string) ([]byte, error), params map[string]any) ([]string, error) {
		file, _ := params["experiment"].(string)
		if file == "" {
			return nil, nil
		}
		return model.Linked(read, file)
	}
	op.Register(op.Func{
		S: spec("robot.simulate", "Simulate an experiment", "Run a robot or mechanism experiment in MuJoCo with motors, sensors and a built-in controller, and play it back in 3-D.", op.Safe),
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) { return run(ctx, env, false) },
		L: link,
	})
	op.Register(op.Func{
		S: spec("robot.simulate-code", "Simulate with your own controller", "Run an experiment whose controller is a Python file of the project.", op.Code),
		F: func(ctx context.Context, env *op.Env) (*op.Result, error) { return run(ctx, env, true) },
		L: link,
	})
}

func run(ctx context.Context, env *op.Env, code bool) (*op.Result, error) {
	var changes []model.Override
	if env.Params["overrides"] != nil {
		if err := env.Decode("overrides", &changes); err != nil {
			return nil, err
		}
	}
	for _, name := range []string{"duration", "timestep", "seed"} {
		if v, ok := env.Params[name].(float64); ok {
			changes = append(changes, model.Override{Name: "simulation." + name, Value: v})
		}
	}
	read := func(p string) ([]byte, error) { return env.Read(p, maxInput) }
	c, err := model.Compile(read, env.Str("experiment"), changes)
	if err != nil {
		return nil, err
	}
	kind, _ := c.Control["type"].(string)
	if kind == "python" && !code {
		return nil, errors.New("this experiment runs its own Python controller, which robot.simulate never does; use robot.simulate-code")
	}
	if kind != "python" && code {
		env.Logf("the experiment uses the built-in controller %q; robot.simulate would do", kind)
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	if _, err := env.Write(compiledFile, b); err != nil {
		return nil, err
	}
	main, lib, err := scripts()
	if err != nil {
		return nil, err
	}
	return pylib.Job{Name: "simulate", Source: main, Needs: []string{"mujoco", "numpy"}, Extra: map[string]any{"compiled": compiledFile, "code": code}, Lib: lib}.Run(ctx, env)
}

// scripts returns the main script and the modules that go next to it.
func scripts() (string, map[string]string, error) {
	lib := map[string]string{}
	err := fs.WalkDir(runtime, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasPrefix(path.Base(p), "test_") {
			return nil
		}
		b, err := runtime.ReadFile(p)
		lib[p] = string(b)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	source, ok := lib["simulate.py"]
	if !ok {
		return "", nil, fmt.Errorf("simulate.py is missing from the build")
	}
	delete(lib, "simulate.py")
	return source, lib, nil
}
