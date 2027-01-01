package model

import (
	"fmt"
	"math"
)

func (c *compiler) actuators(list []*object) {
	seen, driven := map[string]bool{}, map[string]string{}
	for _, o := range list {
		a := Actuator{Name: c.unique(o, seen), Type: o.need("type")}
		switch a.Type {
		case "dc-motor":
			c.motor(o, &a)
		case "torque":
			if j := c.jointRef(o); j != nil {
				a.Joint = j.Name
				a.Limit = o.must("limit", "", positive, jointUnits(j).force)
				if j.Effort != nil && *j.Effort > 0 && a.Limit > *j.Effort*(1+1e-9) {
					c.warn(o.at("limit"), "", "%s is above the joint's effort limit %s", num(a.Limit), num(*j.Effort))
				}
				c.assume(byCrimson, "Actuator %q is an ideal torque source with a limit.", a.Name)
			} else {
				o.has("limit")
			}
		case "rotor":
			c.rotor(o, &a)
		case "":
			continue
		default:
			c.fail(o.at("type"), "", "%q is not one of dc-motor, torque, rotor", clip(a.Type, 40))
			continue
		}
		if a.Joint != "" {
			if other := driven[a.Joint]; other != "" {
				c.fail(o.at("joint"), "", "the joint %q is already driven by %q", a.Joint, other)
			}
			driven[a.Joint] = a.Name
			if j, _ := c.robot.Joint(a.Joint); j != nil && j.Mimic != nil {
				c.fail(o.at("joint"), "drive "+j.Mimic.Joint+" instead", "the joint %q follows %q", a.Joint, j.Mimic.Joint)
			}
		}
		o.done()
		c.out.Actuators = append(c.out.Actuators, a)
	}
}

func (c *compiler) motor(o *object, a *Actuator) {
	j := c.jointRef(o)
	u := jointUnits(j)
	gearUnits, force := []string{""}, []string{u.force}
	switch {
	case j == nil: // not known: either kind of joint may be meant
		gearUnits, force = []string{"", "rad/m"}, []string{"N*m", "N"}
	case j.Type == "slide":
		gearUnits = []string{"rad/m", ""}
		fallthrough
	default:
		a.Joint = j.Name
	}
	ideal := func(field, says string) {
		if !o.has(field) {
			c.assume(byCrimson, "Motor %q: no %s given; %s.", a.Name, field, says)
		}
	}
	a.Gear = o.must("gear", "use 1 for direct drive", positive, gearUnits...)
	a.Voltage = o.must("voltage", "", positive, "V")
	a.TorqueConstant = o.must("torque_constant", "it is on the motor's data sheet; a schematic never contains it", positive, "N*m/A", "V*s/rad")
	hasR, hasL := o.has("resistance"), o.has("inductance")
	a.Resistance = o.value("resistance", positive, "ohm")
	a.Inductance = o.value("inductance", notNegative, "H")
	if k := o.sub("circuit"); k != nil {
		r, l := c.circuit(k, o, a.Name)
		merge := func(field string, given bool, own *float64, from *float64) {
			if from == nil {
				return
			}
			unit := map[string]string{"resistance": "ohm", "inductance": "H"}[field]
			c.fact(Fact{Status: Determined, What: o.at(field), Value: short(*from) + " " + unit, By: k.str("file")})
			if given && math.Abs(*own-*from) > 1e-6*math.Abs(*from) {
				c.fail(o.at(field), "remove it, or change the circuit", "%s differs from %s in the circuit", num(*own), num(*from))
			}
			*own = *from
		}
		merge("resistance", hasR, &a.Resistance, r)
		merge("inductance", hasL, &a.Inductance, l)
		hasR, hasL = hasR || r != nil || k.has("resistor"), hasL || l != nil || k.has("inductor")
		c.assume(byCrimson, "Motor %q takes only the winding resistance and inductance from its circuit; the rest of that circuit is not part of the motion simulation.", a.Name)
	}
	if !hasR {
		c.lacks(o.at("resistance"), "give it, or name the resistor of a circuit", "is required (ohm)")
	}
	if !hasL {
		c.assume(byCrimson, "Motor %q: no inductance given; the current follows the voltage at once.", a.Name)
	}
	a.Efficiency = 1
	if o.has("efficiency") {
		if a.Efficiency = o.value("efficiency", positive, ""); a.Efficiency > 1 {
			c.fail(o.at("efficiency"), "", "cannot be above 1")
		}
	}
	ideal("efficiency", "the gearbox is taken as lossless")
	a.CurrentLimit = o.value("current_limit", positive, "A")
	ideal("current_limit", "only the supply voltage and the resistance limit the current")
	a.RotorInertia = o.value("rotor_inertia", notNegative, "kg*m^2")
	ideal("rotor_inertia", "the rotor is taken as massless")
	a.ViscousFriction = o.value("viscous_friction", notNegative, u.damping...)
	ideal("viscous_friction", "0 is used")
	a.CoulombFriction = o.value("coulomb_friction", notNegative, force...)
	ideal("coulomb_friction", "0 is used")
	if t := o.sub("thermal"); t != nil {
		h := &Thermal{ReferenceTemp: 20}
		h.Resistance = t.must("resistance", "winding to ambient", positive, "K/W")
		h.Capacitance = t.must("capacitance", "", positive, "J/K")
		h.Ambient = t.must("ambient", "", anySign, "degC")
		if h.CopperTempco = t.value("copper_tempco", notNegative, "1/K"); !t.has("copper_tempco") {
			c.assume(byCrimson, "Motor %q: the winding resistance does not change with temperature (no copper_tempco).", a.Name)
		}
		if t.has("max") {
			if h.Max = t.value("max", anySign, "degC"); h.Max <= h.Ambient {
				c.fail(t.at("max"), "", "must be above the ambient temperature")
			}
		}
		if t.has("reference") {
			h.ReferenceTemp = t.value("reference", anySign, "degC")
		} else {
			c.assume(byCrimson, "Motor %q: its resistance is taken as the value at 20 degC.", a.Name)
		}
		if h.Ambient < -273.15 {
			c.fail(t.at("ambient"), "", "is below absolute zero")
		}
		if h.ReferenceTemp < -273.15 {
			c.fail(t.at("reference"), "", "is below absolute zero")
		}
		t.done()
		a.Thermal = h
	} else {
		c.assume(byCrimson, "Motor %q: heating is not modelled (no thermal data).", a.Name)
	}
	if j == nil {
		return
	}
	j.Armature += a.RotorInertia * a.Gear * a.Gear
	plus := func(dst **float64, v float64, given bool) {
		if *dst != nil {
			v += **dst
		} else if !given {
			return
		}
		*dst = &v
	}
	plus(&j.Damping, a.ViscousFriction, o.has("viscous_friction"))
	plus(&j.Friction, a.CoulombFriction, o.has("coulomb_friction"))
	if a.Resistance > 0 && a.TorqueConstant > 0 && a.Gear > 0 {
		amps := a.Voltage / a.Resistance
		if a.CurrentLimit > 0 {
			amps = min(amps, a.CurrentLimit)
		}
		if peak := amps * a.TorqueConstant * a.Gear * a.Efficiency; j.Effort != nil && *j.Effort > 0 && peak > *j.Effort*(1+1e-6) {
			c.warn(o.path, "lower current_limit, or correct the joint's effort limit", "can give %.4g %s, above the joint's effort limit %s, which is not enforced", peak, u.force, num(*j.Effort))
		}
		if top := a.Voltage / a.TorqueConstant / a.Gear; j.Velocity != nil && *j.Velocity > 0 && top > *j.Velocity*(1+1e-6) {
			c.warn(o.path, "", "can reach %.4g %s without load, above the joint's velocity limit %s, which is not enforced", top, u.speed, num(*j.Velocity))
		}
	}
}

func (c *compiler) rotor(o *object, a *Actuator) {
	b := c.bodyRef(o)
	pos, axis := o.vec("pos", 3, "m"), o.vec("axis", 3, "")
	if pos == nil && !o.has("pos") {
		c.lacks(o.at("pos"), "", "is required, in the body's frame")
	}
	if axis == nil {
		if !o.has("axis") {
			c.lacks(o.at("axis"), "[0, 0, 1] thrusts along the body's z", "is required")
		}
		axis = []float64{0, 0, 1}
	}
	dir, ok := unit(Vec{axis[0], axis[1], axis[2]})
	if !ok {
		c.fail(o.at("axis"), "", "has no direction")
	}
	a.Pos, a.Axis = pos, dir[:]
	if a.Pos == nil {
		a.Pos = []float64{0, 0, 0}
	}
	a.ThrustCoefficient = o.must("thrust_coefficient", "thrust divided by the square of the speed in rad/s", positive, "N*s^2", "N*s^2/rad^2")
	a.TorqueCoefficient = o.must("torque_coefficient", "drag torque divided by the square of the speed in rad/s; 0 for none", notNegative, "N*m*s^2", "N*m*s^2/rad^2")
	if a.Spin = o.must("spin", "1 is counter-clockwise about the axis", anySign, ""); o.has("spin") && a.Spin != 1 && a.Spin != -1 {
		c.fail(o.at("spin"), "", "must be 1 or -1")
	}
	a.MaxSpeed = o.must("max_speed", "", positive, "rad/s")
	a.TimeConstant = o.value("time_constant", notNegative, "s")
	if !o.has("time_constant") {
		c.assume(byCrimson, "Rotor %q: no time_constant given; the speed follows the command at once.", a.Name)
	}
	c.assume(byCrimson, "Rotor thrust and torque go with the square of the speed (static thrust): no effect of the flight speed, the ground or other rotors.")
	if b == nil {
		return
	}
	a.Body = b.Name
	c.sites = append(c.sites, site{"actuator:" + a.Name, b.Name, Pose{Vec{a.Pos[0], a.Pos[1], a.Pos[2]}, fromZ(dir)}})
}

func (c *compiler) sensors(list []*object) {
	seen := map[string]bool{}
	step := 1 / c.out.Simulation.Timestep
	for _, o := range list {
		s := Sensor{Name: c.unique(o, seen), Type: o.need("type"), Rate: c.out.ControlHz}
		if o.has("rate") {
			if s.Rate = o.value("rate", positive, "Hz"); s.Rate > step*(1+1e-9) {
				c.fail(o.at("rate"), "", "%s Hz is faster than the simulation's %s steps per second", num(s.Rate), num(step))
			}
		}
		// noise reads a standard deviation and remembers which were given.
		ideal := true
		noise := func(name string, accept ...string) float64 {
			v := o.value(name, notNegative, accept...)
			ideal = ideal && v == 0
			return v
		}
		bias := func(name, unit string) float64 { return o.value(name, anySign, unit) }
		pose := Pose{Quat: identity}
		mount := func(rpy bool) {
			if b := c.bodyRef(o); b != nil {
				s.Body = b.Name
			}
			if rpy {
				pose = BodyPose{o.vec("pos", 3, "m"), o.vec("rpy", 3, "rad")}.pose(pose)
			} else {
				pose = BodyPose{Pos: o.vec("pos", 3, "m")}.pose(pose)
			}
		}
		placed := true
		switch s.Type {
		case "encoder":
			placed = false
			j := c.jointRef(o)
			pos := []string{"rad", "m"}
			if j != nil {
				s.Joint, pos = j.Name, []string{jointUnits(j).pos}
			}
			s.CountsPerRev = o.value("counts_per_rev", positive, "")
			s.Resolution = o.value("resolution", positive, pos...)
			if s.CountsPerRev > 0 && s.Resolution > 0 {
				c.fail(o.at("resolution"), "", "give either counts_per_rev or a resolution")
			}
			if j != nil && j.Type == "slide" && s.CountsPerRev > 0 {
				c.fail(o.at("counts_per_rev"), "give a resolution in m", "the joint %q slides and has no revolutions", j.Name)
			}
			ideal = s.CountsPerRev == 0 && s.Resolution == 0
		case "imu":
			mount(false)
			s.GyroNoise, s.AccelNoise = noise("gyro_noise", "rad/s"), noise("accel_noise", "m/s^2")
			s.GyroBias, s.AccelBias = bias("gyro_bias", "rad/s"), bias("accel_bias", "m/s^2")
		case "lidar":
			mount(false)
			s.Rays = o.whole("rays", "", 1, 4096)
			if s.FOV = o.must("fov", "360 deg is all around", positive, "rad"); s.FOV > 2*math.Pi*(1+1e-9) {
				c.fail(o.at("fov"), "", "cannot be above 360 deg")
			}
			s.MinRange = o.value("min_range", notNegative, "m")
			if s.MaxRange = o.must("max_range", "", positive, "m"); s.MaxRange > 0 && s.MinRange >= s.MaxRange {
				c.fail(o.at("min_range"), "", "must be below max_range")
			}
			s.Noise = noise("noise", "m")
			if s.Dropout = noise("dropout", ""); s.Dropout > 1 {
				c.fail(o.at("dropout"), "", "is a probability from 0 to 1")
			}
		case "depth":
			mount(true)
			s.Width, s.Height = o.whole("width", "", 1, 640), o.whole("height", "", 1, 480)
			if s.FOVY = o.must("fovy", "", positive, "rad"); s.FOVY >= math.Pi {
				c.fail(o.at("fovy"), "", "must be below 180 deg")
			}
			s.MaxRange = o.must("max_range", "", positive, "m")
			s.Noise = noise("noise", "m")
		case "gps":
			mount(false)
			s.Noise, s.VerticalNoise = noise("noise", "m"), noise("vertical_noise", "m")
		case "barometer":
			mount(false)
			s.Noise, s.Bias = noise("noise", "m"), bias("bias", "m")
		case "force-torque":
			mount(false)
			s.NoiseForce, s.NoiseTorque = noise("noise_force", "N"), noise("noise_torque", "N*m")
		case "":
			continue
		default:
			c.fail(o.at("type"), "", "%q is not one of encoder, imu, lidar, depth, gps, barometer, force-torque", clip(s.Type, 40))
			continue
		}
		o.done()
		if ideal {
			c.assume(byCrimson, "Sensor %q is an ideal sensor: no noise or resolution is given.", s.Name)
		}
		if placed && s.Body != "" {
			c.sites = append(c.sites, site{"sensor:" + s.Name, s.Body, pose})
		}
		c.out.Sensors = append(c.out.Sensors, s)
	}
}

// circuit reads the winding values from the named parts of a netlist.
func (c *compiler) circuit(o, m *object, motor string) (r, l *float64) {
	file, rn, ln := o.need("file"), o.str("resistor"), o.str("inductor")
	o.done()
	if file == "" {
		return nil, nil
	}
	if rn == "" && ln == "" {
		c.fail(o.path, "", "name the resistor, the inductor or both")
	}
	f, data, ok := c.file(o.at("file"), file, ".cir", ".net", ".sp", ".spice")
	if !ok {
		return nil, nil
	}
	c.files = append(c.files, f)
	n, err := readNetlist(string(data))
	if err != nil {
		c.fail(o.at("file"), "", "%s: %v", f, err)
		return nil, nil
	}
	c.rep.addCircuit(f, motor, n, func(field string) bool { _, ok := m.m[field]; return ok })
	pick := func(field, ref, kind, what string) *float64 {
		if ref == "" {
			return nil
		}
		p := n.part(ref)
		if p == nil {
			c.fail(o.at(field), "", "%s has no part %q%s", f, clip(ref, 40), among(n.refs(kind)))
			return nil
		}
		if p.kind != kind {
			c.fail(o.at(field), "", "%s is not a %s", p.ref, what)
			return nil
		}
		if p.value == nil {
			c.issues.add(Issue{Severity: Error, Where: o.at(field), Message: fmt.Sprintf("%s has no value that can be read: %s", p.ref, p.problem), Fix: "write the number in the netlist", File: f, Line: p.line})
			return nil
		}
		if !(*p.value > 0) {
			c.issues.add(Issue{Severity: Error, Where: o.at(field), Message: fmt.Sprintf("the value of %s must be greater than zero", p.ref), File: f, Line: p.line})
			return nil
		}
		return p.value
	}
	return pick("resistor", rn, "R", "resistor"), pick("inductor", ln, "L", "inductor")
}
