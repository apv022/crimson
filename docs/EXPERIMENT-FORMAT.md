# Experiment files and robot models

What the reader in `internal/model` does with every field, and with the parts of
URDF, SDF and MJCF. [LAB.md](LAB.md) explains the design. To see what Crimson
makes of a file of yours, run `model.inspect` or `experiment.check`:

```sh
crimson do run --json '{"project": "P", "operation": "model.inspect", "params": {"file": "models/arm.urdf"}, "wait": 55}'
crimson do run --json '{"project": "P", "operation": "experiment.check", "params": {"experiment": "experiments/arm.json"}, "wait": 55}'
```

Neither runs anything a file contains. `examples/model-import` uses both.

The same fields as JSON Schema: `sol do crimson.file_format --json --args '{"format": "experiment"}'`.
It is made from the table in `internal/model/format.go`; a test asks the reader
about every field, so a field that changes here or there has to change in both.

## Rules for the whole file

- `experiments/<name>.json`, at most 4 MB, 40 levels deep and 200,000 values.
- A field that the reader does not know is an error, and so is one that is
  given twice. `control` is the exception: it belongs to its controller.
- Every problem is reported in one go, with its path, such as
  `actuators[shoulder].torque_constant`. If the model cannot be read, the rest
  of the file is still checked, except for what depends on the model.
- A **quantity** is a number in the unit named below, or text with a unit:
  `24`, `"24 V"`, `"0.4 mH"`. A wrong dimension is an error.
- An **equation** is text that starts with `=`, such as `"= 2*length + 1e-3"`. It
  may use the names under `parameters`, `pi`, `+ - * / ^`, parentheses and
  `sqrt sin cos tan asin acos atan exp ln abs`. Units are carried through and
  checked. Angles count as plain numbers in rad.
- A list of three positions is `[x, y, z]`; each entry is a quantity.
- File names are relative to the project. They cannot leave it.

**What becomes of a value that is missing.** If it decides the motion, it is an
error, marked `missing`. If the simulation has a value for it, that value is an
assumption, listed with who made it: the experiment, Crimson or MuJoCo. Nothing
is filled in without being listed.

## Top level

| Field | Needed | Meaning |
| --- | --- | --- |
| `format` | yes | `crimson-experiment/1` |
| `title` | no | Shown in lists. Without it, the file's name |
| `description` | no | Text |
| `parameters` | no | Named values for equations: numbers, quantities or equations of one another. At most 200. Names use letters, digits and `_` |
| `model` | yes | The robot or mechanism |
| `world` | no | Gravity, ground and objects |
| `materials` | no | Densities and other properties, by name |
| `assume` | no | Values that the model lacks, each with a reason |
| `actuators` | no | Motors, torque sources, rotors |
| `sensors` | no | Sensors |
| `control` | no | The controller. Without it every actuator stays off, which is an assumption |
| `initial` | no | Start positions |
| `simulation` | yes | Duration and settings |

`assume`, `actuators`, `sensors` and `world.objects` take at most 500 items.

### model

| Field | Unit | Default | Meaning |
| --- | --- | --- | --- |
| `file` | | required | `.urdf`, `.sdf`, or MJCF as `.xml` or `.mjcf` |
| `fixed_base` | | the base floats, an assumption | `true` fixes the root link to the world. Not needed if the file fixes it |
| `pos`, `rpy` | m, rad | 0 | Where the root goes. `rpy` turns about the fixed x, then y, then z axis |
| `friction` | | none | Sliding friction of every collision shape that has none of its own |
| `self_collision` | | what the file says, else `true`, an assumption | Whether links collide with each other. Links that a joint connects never do |

An MJCF file says all of this itself. Giving any of them except `file` with an
MJCF model is an error.

### world

| Field | Unit | Default | Meaning |
| --- | --- | --- | --- |
| `gravity` | m/s² | 9.80665 along -z, an assumption. With MJCF, what the file says | |
| `ground.friction` | | required with `ground` | An infinite plane at z = 0 |
| `objects` | | none | Things that are not part of the model |
| `air` | | vacuum, an assumption | Drag and wind, below |

An object:

| Field | Unit | Meaning |
| --- | --- | --- |
| `name` | | Required, unlike any other body. `world` and `ground` are taken |
| `type` | | `box`, `sphere`, `cylinder` or `capsule` |
| `size` | m | Full edge lengths of a box |
| `radius`, `length` | m | Of the others. The length of a capsule is its straight part |
| `pos`, `rpy` | m, rad | `pos` is required |
| `mass` | kg | One of `mass`, `density` and `material` is required unless `fixed`. A mass that contradicts the density by more than 1 % is an error |
| `density`, `material` | kg/m³ | |
| `inertia` | kg m² | `[ixx, iyy, izz]` about the centre. Without it the mass is spread evenly, an assumption |
| `friction` | | Without it, contacts use the other surface's, an assumption |
| `color` | | `#rrggbb` or `#rrggbbaa` |
| `fixed` | | `true` fixes it to the world |

Air, which acts only on the bodies that `drag` names, with ½ ρ C A u² against
the speed u relative to the wind:

| Field | Unit | Meaning |
| --- | --- | --- |
| `density` | kg/m³ | Required |
| `drag` | | Required: a list of `body`, `coefficient` and `area` (m²) |
| `wind` | m/s | `[x, y, z]`, none by default |
| `from`, `until` | s | When the wind blows. The whole run by default |

### materials

`{"al6061": {"density": "2700 kg/m^3", "source": "data sheet"}}`. Fields:
`density` (kg/m³), `youngs_modulus`, `yield_strength`, `ultimate_strength` (Pa),
`poisson` (from -1 to 0.5), `thermal_conductivity` (W/(m K)), `specific_heat`
(J/(kg K)), `thermal_expansion` (1/K) and `source`. A material without a source
gets a note. The motion simulation uses only the density. The other values are
checked and used by nothing yet.

### assume

Fills in what the model file lacks. Each entry names one `body` or one `joint`
and needs a `reason`. A value that the model already gives is an error: change
the model instead.

For a body:

| Field | Unit | Meaning |
| --- | --- | --- |
| `mass` | kg | With `inertia`, unless the model gives the inertia. 0 says that the mass is counted elsewhere |
| `inertia` | kg m² | `[ixx, iyy, izz]` or `[ixx, iyy, izz, ixy, ixz, iyz]`, matrix elements about the centre of mass, in the body's axes |
| `com` | m | Centre of mass in the body's frame. Without it, the body's origin, which the assumption says |
| `density` or `material` | kg/m³ | In place of a mass: the volume of the collision shapes, or of the visual ones if there are no others. Meshes must be closed |
| `friction` | | Sliding friction of the body's shapes. It decides its contacts, whatever the other surface says |

For a hinge or slide: `damping` (N m s/rad or N s/m), `friction` (N m or N),
`effort` (N m or N) and `velocity` (rad/s or m/s). MuJoCo does not enforce the
last two. They are compared with what the motors can do.

### actuators

Each has a `name`, unique among actuators, and a `type`. A joint has at most one
actuator. A mimic joint has none.

**`dc-motor`**

| Field | Unit | Without it |
| --- | --- | --- |
| `joint` | | error |
| `gear` | rad/m on a slide | error. 1 is direct drive |
| `voltage` | V | error |
| `torque_constant` | N m/A | error. The back-EMF constant is the same number |
| `resistance` | ohm | error, unless `circuit` names a resistor |
| `inductance` | H | 0: the current follows at once |
| `circuit` | | see below |
| `efficiency` | | 1, a lossless gearbox |
| `current_limit` | A | only the voltage and the resistance limit it |
| `rotor_inertia` | kg m² | 0. Counted at the joint times gear² |
| `viscous_friction` | N m s/rad or N s/m | 0. Added to the joint's damping |
| `coulomb_friction` | N m or N | 0. Added to the joint's friction |
| `thermal` | | heating is not modelled |

Everything after `resistance` that is missing is an assumption. `thermal` needs
`resistance` (K/W), `capacitance` (J/K) and `ambient` (degC). `copper_tempco`
(1/K, else 0), `reference` (degC at which the resistance holds, else 20) and
`max` (degC) are optional.

`circuit` is `{"file": "circuits/m.cir", "resistor": "Rw", "inductor": "Lw"}`, a
SPICE netlist (`.cir`, `.net`, `.sp`, `.spice`). The reader takes the values of
the named parts and nothing else from it. Control blocks and included files are
never run or read. A value that is given in both places must agree to one part
in a million.

**A schematic does not determine motion.** It has the winding's resistance and
inductance. It cannot have the torque constant, the gear, the rotor's inertia,
friction, heating or the load. `experiment.check` says for every schematic which
of these the experiment gives and which nobody gives. It also reports parts
without a value or model, nodes without a path to ground and missing includes.

**`torque`**: `joint` and `limit` (N m or N), both required.

**`rotor`**: `body`, `pos` (m), `axis`, `thrust_coefficient` (N s²),
`torque_coefficient` (N m s²), `spin` (1 or -1) and `max_speed` (rad/s), all
required. `time_constant` (s) is 0 without it, an assumption.

### sensors

Each has a `name`, a `type` and optionally a `rate` in Hz, no faster than the
time step. Without one it reads at the control rate. A sensor with no noise or
resolution is listed as an ideal sensor. `body` may also be an object of the
world. `pos` is in the body's frame and 0 without it.

| Type | Required | Optional |
| --- | --- | --- |
| `encoder` | `joint` | `counts_per_rev` (hinges only) or `resolution` (rad or m) |
| `imu` | `body` | `pos`, `gyro_noise`, `gyro_bias` (rad/s), `accel_noise`, `accel_bias` (m/s²) |
| `lidar` | `body`, `rays` (1 to 4096), `fov` (rad, up to a full turn), `max_range` (m) | `pos`, `min_range`, `noise` (m), `dropout` (0 to 1) |
| `depth` | `body`, `width` (up to 640), `height` (up to 480), `fovy` (rad), `max_range` (m) | `pos`, `rpy`, `noise` (m) |
| `gps` | `body` | `pos`, `noise`, `vertical_noise` (m) |
| `barometer` | `body` | `pos`, `noise`, `bias` (m) |
| `force-torque` | `body` | `pos`, `noise_force` (N), `noise_torque` (N m) |

Noise is a standard deviation for each reading.

### control

`type` is `none`, `hold`, `joint-trajectory`, `diff-drive`, `quadrotor` or
`python`. `rate` is in Hz; without it the controller runs at every time step, an
assumption. A rate that does not divide the steps per second is a warning.
`python` needs `file`, a `.py` file, and then only `robot.simulate-code` runs
the experiment. Other types cannot have a `file`.

All other fields go to the controller. Text with a unit becomes a number in SI,
temperatures in degC. Equations are worked out. The reader does not know which
unit a controller wants, so `"kp": "3 V"` passes here. Text that looks like a
quantity with a unit that does not exist, such as `"3 Nm"`, is an error, or a
warning for a `python` controller, which gets the text. Names under `joint`,
`joints`, `actuator` and `actuators` must exist. `"state": "truth"` lets the
controller see the true state and is listed as an assumption.

### initial

`joints` gives the start of hinges and slides in rad or m. The others start
where the file draws them. A start outside the limits is an error. Mimic joints
follow, and giving one a different value is an error. `bodies` gives `pos` and
`rpy` of bodies that float: the base and objects that are not fixed.

### simulation

| Field | Unit | Default |
| --- | --- | --- |
| `duration` | s | required, at most a day |
| `timestep` | s | 0.001, an assumption. At most 0.05, and 50 million steps in a run |
| `record_rate` | Hz | 50 |
| `seed` | | 1 |
| `contact_time` | s | 0.02, MuJoCo's. At least two time steps. Shorter makes contacts and grips stiffer |
| `integrator` | | `implicitfast`, an assumption. Or `Euler`, `RK4`, `implicit` |

### Overrides

`robot.simulate` and `experiment.check` take
`"overrides": [{"name": "actuators.shoulder.gear", "value": 50}]`. Names are
dotted paths, and list items go by their `name`, `body` or `joint`, or by
number. An override can add a field that is missing, except under `control`. It
cannot change which files are read or the type of the controller.

## Contacts

- URDF and SDF: the friction of two surfaces is the larger of the two, as in
  MuJoCo. A surface without one leaves it to the other. If neither has one the
  contact is frictionless. The cone is elliptic with `impratio` 10.
- MJCF keeps the file's settings. Shapes without friction get MuJoCo's 1, which
  is listed as an assumption.
- Friction under `assume` decides the contacts of that body.
- Contacts are soft, with MuJoCo's default stiffness unless `contact_time` is
  given. Collision meshes are
  replaced by their convex hulls. Both are listed.

## Robot models

All three formats become one tree of links. A fixed joint keeps its two links,
with their own masses, and lets nothing move between them. Meshes are STL
(binary or text) and OBJ, up to 64 MB and a million triangles; MuJoCo takes at
most 200,000 in an STL. They are read in the units of the file and scaled by
`scale`, which may mirror. COLLADA, glTF, STEP and others are refused by name. A
visual mesh of such a kind is a warning, because it is only drawn; for a
collision it is an error.

Model files are at most 32 MB, 400,000 elements, 200 levels and 2,000 links,
includes counted in. Document types and entities are refused.

### What every model is checked for

| Finding | Severity |
| --- | --- |
| A link that moves has no mass, or a mass and no inertia, or an inertia and no mass | error, missing |
| An inertia is not positive definite, or its largest principal value exceeds the sum of the others | error; a warning on a link that cannot move |
| Mass over the volume of the shapes is above 22600 kg/m³ (osmium) or below 5 | warning |
| The centre of mass is farther outside the shapes than they are wide | warning |
| The inertia is far too large or small for the shape | warning |
| A hinge or slide has no damping or friction (0 is used), no effort or speed limit | warning, missing |
| Limits above 20π rad, or poses turned by more than a full turn: degrees where rad is meant | warning |
| Limits below 6.3 degrees in MJCF without `angle="radian"`: rad where degrees are meant | warning |
| A mesh is missing, outside the project, or not readable | error |
| A mesh reaches more than 50 m: millimetres where metres are meant | warning |
| A mesh does not enclose a volume | warning in `model.inspect` |
| Two links or joints share a name, a joint names a link that does not exist, a link hangs on two joints | error; the second one is left out |
| A mimic joint follows itself or something that is not a joint | error |

### URDF

| Read | Notes |
| --- | --- |
| `link`, `inertial`, `visual`, `collision` | An inertia in a turned `origin` is turned into the link's axes. Products of inertia that are missing count as 0, with a warning |
| `box`, `sphere`, `cylinder`, `capsule`, `mesh` | `package://` and `model://` are looked up in the folders above the model |
| `joint` | `revolute`, `continuous`, `prismatic`, `fixed`, with `origin`, `axis`, `limit`, `dynamics`, `mimic`. No axis means x, with a warning. A revolute or prismatic joint needs `limit`; a missing `lower` or `upper` is 0, with a warning |
| `material` | Colours. Textures are not drawn |
| A root link called `world` | Is the world, so what hangs on it is fixed |

Not applied, each with a finding: `transmission`, `safety_controller`, the
`mujoco` extension and everything under `gazebo`, including `mu1` and `mu2`.
Plugins are code and are never run. Refused: `floating` and `planar` joints
(as errors), xacro templates and files without a root.

### SDF

Versions 1.5 to 1.12, one model in a file, directly or in a `world`.

| Read | Notes |
| --- | --- |
| Poses | `relative_to` links, joints, frames and `__model__`, also in chains; `degrees`; `quat_xyzw` |
| `frame` | With `attached_to` |
| `inertial` | Also `auto="true"`, from the densities that the file declares. SDF's own defaults (1 kg, 1 kg m², 1000 kg/m³) are never used; what is missing is an error |
| `box`, `sphere`, `cylinder`, `capsule`, `ellipsoid`, `plane`, `mesh` | |
| `joint` | `revolute`, `continuous`, `prismatic`, `ball`, `fixed`. `expressed_in` and the older `use_parent_model_frame`; limits, where 1e15 and more mean none; `damping`, `friction`, `spring_stiffness`, `spring_reference`, `mimic` |
| `surface/friction` | `mu` of `ode`, `bullet` or `dart` |
| `static`, `self_collide`, `gravity` | `self_collide` of the model; without it links do not collide with each other, SDF's default |

Not applied, each with a finding: the pose of the model in its world, `mu2` if it
differs, torsional friction, `bounce`, sensors, plugins, lights, and elements not
listed here. Refused: `include` and nested models, `revolute2`, `universal`,
`screw` and `gearbox` joints, limits on one side only, and the `frame` attribute
of SDF 1.6 and older.

### MJCF

The file goes to MuJoCo as it was written, with the world, the actuators and
sensors of the experiment added. The reader works out the same bodies so that it
can check them. Tests compare the two on random models.

| Read | Notes |
| --- | --- |
| `include` | Relative to the main file, or else to the file that includes. Once each, at most 100 |
| `compiler` | `angle`, `eulerseq`, `autolimits`, `inertiafromgeom`, `inertiagrouprange`, `meshdir`, `texturedir`, `assetdir`, `strippath` |
| `default` | Nested classes and `childclass` |
| `body`, `frame`, `inertial`, `joint`, `freejoint`, `geom` | Every way to write an orientation |
| Masses on geoms | `mass` or `density`, also from a class. A geom of a moving body with neither would get MuJoCo's 1000 kg/m³ and is an error |

`contact`, `tendon`, `equality` and `sensor` sections stay in force and are not
checked, with a note. Left out of an experiment: `actuator`, `keyframe`, and the
`timestep`, `gravity` and `integrator` options, which the experiment sets.
Refused, as errors: `plugin`, `composite`, `flexcomp`, `replicate`, `attach`,
`deformable`, `<model>` assets, shapes fitted to a mesh, `shellinertia`, and
`settotalmass`, `boundmass` and `boundinertia`, which change masses silently.

## From a CAD part to a link

The mass, centre and inertia of a link should come from CAD. Two ways are
tested (`internal/adapters/lab`, `TestCADPartToInertial`), and agree to 1e-9 kg.

**From the CAD kernel.** `cad.part`, `cad.openscad`, `cad.measure` (STEP) and
`cad.measure_mesh` (STL) report `mass`, `com_x` and so on in mm, and `ixx` to
`iyz` in kg mm² about the centre of mass, for the density you give. The products
are matrix elements, as URDF, SDF and `assume` want them. Divide lengths by 1000
and inertias by 1,000,000, and copy them into `<inertial>`:

```xml
<inertial>
  <origin xyz="0.020 0.020 0.015"/>
  <mass value="0.108"/>
  <inertia ixx="..." iyy="..." izz="..." ixy="..." ixz="..." iyz="..."/>
</inertial>
```

**From the exported mesh.** Copy the STL that the run wrote to `models/` and use
it with a scale, because STL has no units and CAD writes mm:

```xml
<visual><geometry><mesh filename="part.stl" scale="0.001 0.001 0.001"/></geometry></visual>
```

Then inspect the model with the material's density:

```sh
crimson do run --json '{"project": "P", "operation": "model.inspect",
  "params": {"file": "models/p.urdf", "density": "2700 kg/m^3", "links": ["part"]}, "wait": 55}'
```

The result lists a suggested mass, centre and inertia for every link with closed
shapes, and the text for `assume`. **They are suggestions.** They take the part
as solid and uniform, and count overlapping shapes twice. Crimson does not use
them: `total_mass` leaves such a link out, and the experiment is refused until
you declare the values, in the model or under `assume` with your reason.

An assembly of several parts is one link for each part, joined by fixed joints,
each with its own mesh and inertial.
