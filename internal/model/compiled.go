// Package model reads robot models (URDF, SDF, MJCF) and experiment files,
// checks them and compiles an experiment into what the physics runtime needs.
// docs/LAB.md describes the formats. Nothing in this package runs anything.
//
// This file is the contract between the compiler (Go) and the runtime
// (internal/adapters/robotics, Python). Every number is in coherent SI units
// (rad, m, kg, s, N, N*m, V, A, ohm, H, K, degC for temperatures).
package model

// Reader reads a project file. It refuses paths that leave the project.
type Reader func(path string) ([]byte, error)

// Compiled is an experiment ready to simulate. The runtime receives it as JSON.
type Compiled struct {
	Title string `json:"title"`
	// MJCF is the complete MuJoCo model: options, assets, ground, world
	// objects and the robot, with a site for every sensor and rotor that needs
	// one ("sensor:<name>", "actuator:<name>"), joint armature, damping and
	// frictionloss from the actuators, and no compiler defaults that would
	// guess a physical value. Mesh and texture files are named by the
	// project-relative paths in Files.
	MJCF string `json:"mjcf"`
	// MJCFPath is the project path of the user's own MJCF model when the model
	// is MJCF: MJCF is then that file with the world and sites added, and
	// relative asset paths resolve against the file's folder.
	Files      []string        `json:"files"`
	Bodies     map[string]Info `json:"bodies"`
	Joints     []string        `json:"joints"` // movable joints of the model
	Actuators  []Actuator      `json:"actuators"`
	Sensors    []Sensor        `json:"sensors"`
	Control    map[string]any  `json:"control"` // as written, quantities converted to SI numbers
	ControlHz  float64         `json:"controlHz"`
	Air        *Air            `json:"air,omitempty"` // nil: a vacuum
	Simulation Simulation      `json:"simulation"`
	Initial    Initial         `json:"initial"`
	// Assumptions lists every value that is not from the model or a declared
	// one: ideal sensors, absent friction, assumed mass and so on.
	Assumptions []string `json:"assumptions"`
	Warnings    []string `json:"warnings"`
}

// Info says where a body's physical properties come from.
type Info struct {
	MassSource string `json:"massSource"` // "declared in models/arm.urdf", "assumed in the experiment: ..."
	Material   string `json:"material,omitempty"`
}

// Actuator is a compiled actuator. Fields that do not apply are zero.
type Actuator struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // dc-motor, torque, rotor
	Joint string `json:"joint,omitempty"`
	Body  string `json:"body,omitempty"`

	// dc-motor
	Resistance      float64  `json:"resistance,omitempty"`
	Inductance      float64  `json:"inductance,omitempty"`
	TorqueConstant  float64  `json:"torqueConstant,omitempty"`
	Gear            float64  `json:"gear,omitempty"`
	Efficiency      float64  `json:"efficiency,omitempty"` // 1 when not given
	Voltage         float64  `json:"voltage,omitempty"`
	CurrentLimit    float64  `json:"currentLimit,omitempty"` // 0: none
	RotorInertia    float64  `json:"rotorInertia,omitempty"` // already in the MJCF armature
	ViscousFriction float64  `json:"viscousFriction,omitempty"`
	CoulombFriction float64  `json:"coulombFriction,omitempty"`
	Thermal         *Thermal `json:"thermal,omitempty"`

	// torque
	Limit float64 `json:"limit,omitempty"`

	// rotor
	Pos               []float64 `json:"pos,omitempty"`  // in the body frame
	Axis              []float64 `json:"axis,omitempty"` // unit vector in the body frame
	ThrustCoefficient float64   `json:"thrustCoefficient,omitempty"`
	TorqueCoefficient float64   `json:"torqueCoefficient,omitempty"`
	Spin              float64   `json:"spin,omitempty"` // +1 or -1
	MaxSpeed          float64   `json:"maxSpeed,omitempty"`
	TimeConstant      float64   `json:"timeConstant,omitempty"`
}

// Thermal is a one-node winding heating model.
type Thermal struct {
	Resistance    float64 `json:"resistance"`    // K/W to ambient
	Capacitance   float64 `json:"capacitance"`   // J/K
	Ambient       float64 `json:"ambient"`       // degC
	CopperTempco  float64 `json:"copperTempco"`  // 1/K, 0 keeps R constant
	Max           float64 `json:"max,omitempty"` // degC, 0: none
	ReferenceTemp float64 `json:"referenceTemp"` // degC at which resistance is given (20)
}

// Sensor is a compiled sensor. Fields that do not apply are zero.
type Sensor struct {
	Name  string  `json:"name"`
	Type  string  `json:"type"`
	Joint string  `json:"joint,omitempty"`
	Body  string  `json:"body,omitempty"`
	Rate  float64 `json:"rate"` // Hz

	CountsPerRev  float64 `json:"countsPerRev,omitempty"`
	Resolution    float64 `json:"resolution,omitempty"` // rad or m
	GyroNoise     float64 `json:"gyroNoise,omitempty"`  // standard deviation per sample
	AccelNoise    float64 `json:"accelNoise,omitempty"`
	GyroBias      float64 `json:"gyroBias,omitempty"`
	AccelBias     float64 `json:"accelBias,omitempty"`
	Rays          int     `json:"rays,omitempty"`
	FOV           float64 `json:"fov,omitempty"`
	MinRange      float64 `json:"minRange,omitempty"`
	MaxRange      float64 `json:"maxRange,omitempty"`
	Noise         float64 `json:"noise,omitempty"`
	Dropout       float64 `json:"dropout,omitempty"` // probability 0..1
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	FOVY          float64 `json:"fovy,omitempty"`
	VerticalNoise float64 `json:"verticalNoise,omitempty"`
	Bias          float64 `json:"bias,omitempty"`
	NoiseForce    float64 `json:"noiseForce,omitempty"`
	NoiseTorque   float64 `json:"noiseTorque,omitempty"`
}

// Air drags on the named bodies. A body at velocity v feels the force
// 1/2 Density Coefficient Area |u| u at its centre of mass, where u is the wind
// minus v.
type Air struct {
	Density float64   `json:"density"`         // kg/m^3
	Wind    []float64 `json:"wind"`            // m/s in the world
	From    float64   `json:"from,omitempty"`  // s at which the wind starts
	Until   float64   `json:"until,omitempty"` // s at which it ends, 0: never
	Drag    []Drag    `json:"drag"`
}

// Drag is the air resistance of one body, the same from every side.
type Drag struct {
	Body        string  `json:"body"`
	Coefficient float64 `json:"coefficient"`
	Area        float64 `json:"area"` // m^2
}

// Simulation holds the run settings.
type Simulation struct {
	Duration   float64 `json:"duration"`
	Timestep   float64 `json:"timestep"`
	RecordHz   float64 `json:"recordHz"`
	Seed       int64   `json:"seed"`
	Integrator string  `json:"integrator"`
	// ContactTime is the time constant of contacts and joint limits in s
	// (MuJoCo's solref), 0 to keep what the model says.
	ContactTime float64 `json:"contactTime,omitempty"`
}

// Initial sets the starting state.
type Initial struct {
	Joints map[string]float64  `json:"joints,omitempty"`
	Bodies map[string]BodyPose `json:"bodies,omitempty"` // free bodies only
}

// BodyPose places a free body.
type BodyPose struct {
	Pos []float64 `json:"pos"`
	RPY []float64 `json:"rpy,omitempty"`
}

// Override replaces a value of the experiment, for sweeps.
type Override struct {
	Name  string `json:"name"` // dotted path; list items by name
	Value any    `json:"value"`
}
