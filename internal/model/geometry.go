package model

import "math"

// Vec is x, y, z.
type Vec = [3]float64

// Quat is a unit quaternion w, x, y, z.
type Quat = [4]float64

// Mat is a 3 by 3 matrix, row by row.
type Mat = [3][3]float64

// Pose is a position and a rotation.
type Pose struct {
	Pos  Vec
	Quat Quat
}

var identity = Quat{1, 0, 0, 0}

func add(a, b Vec) Vec           { return Vec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func sub(a, b Vec) Vec           { return Vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func scale(a Vec, s float64) Vec { return Vec{a[0] * s, a[1] * s, a[2] * s} }
func dot(a, b Vec) float64       { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func norm(a Vec) float64         { return math.Sqrt(dot(a, a)) }
func cross(a, b Vec) Vec {
	return Vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func conj(q Quat) Quat { return Quat{q[0], -q[1], -q[2], -q[3]} }
func axisAngle(a Vec, t float64) Quat {
	s := math.Sin(t / 2)
	return Quat{math.Cos(t / 2), a[0] * s, a[1] * s, a[2] * s}
}

func unit(a Vec) (Vec, bool) {
	n := norm(a)
	if !(n > 1e-12) || math.IsInf(n, 0) {
		return a, false
	}
	return scale(a, 1/n), true
}

func qnorm(q Quat) (Quat, bool) {
	n := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3])
	if !(n > 1e-12) || math.IsInf(n, 0) {
		return identity, false
	}
	return Quat{q[0] / n, q[1] / n, q[2] / n, q[3] / n}, true
}

func qmul(a, b Quat) Quat {
	return Quat{
		a[0]*b[0] - a[1]*b[1] - a[2]*b[2] - a[3]*b[3],
		a[0]*b[1] + a[1]*b[0] + a[2]*b[3] - a[3]*b[2],
		a[0]*b[2] - a[1]*b[3] + a[2]*b[0] + a[3]*b[1],
		a[0]*b[3] + a[1]*b[2] - a[2]*b[1] + a[3]*b[0],
	}
}

func rotate(q Quat, v Vec) Vec {
	u := Vec{q[1], q[2], q[3]}
	t := scale(cross(u, v), 2)
	return add(add(v, scale(t, q[0])), cross(u, t))
}

// fromRPY is the rotation of fixed-axis roll, pitch and yaw (URDF and SDF):
// Rz(yaw) Ry(pitch) Rx(roll).
func fromRPY(r, p, y float64) Quat {
	return qmul(qmul(axisAngle(Vec{0, 0, 1}, y), axisAngle(Vec{0, 1, 0}, p)), axisAngle(Vec{1, 0, 0}, r))
}

// fromZ is the shortest rotation that turns z into the direction a.
func fromZ(a Vec) Quat {
	a, ok := unit(a)
	if !ok {
		return identity
	}
	c := cross(Vec{0, 0, 1}, a)
	s := norm(c)
	if s < 1e-10 {
		if a[2] > 0 {
			return identity
		}
		return Quat{0, 1, 0, 0}
	}
	return axisAngle(scale(c, 1/s), math.Atan2(s, a[2]))
}

// fromMat converts a rotation matrix.
func fromMat(m Mat) Quat {
	t := m[0][0] + m[1][1] + m[2][2]
	var q Quat
	switch {
	case t > 0:
		s := math.Sqrt(t+1) * 2
		q = Quat{s / 4, (m[2][1] - m[1][2]) / s, (m[0][2] - m[2][0]) / s, (m[1][0] - m[0][1]) / s}
	case m[0][0] > m[1][1] && m[0][0] > m[2][2]:
		s := math.Sqrt(1+m[0][0]-m[1][1]-m[2][2]) * 2
		q = Quat{(m[2][1] - m[1][2]) / s, s / 4, (m[0][1] + m[1][0]) / s, (m[0][2] + m[2][0]) / s}
	case m[1][1] > m[2][2]:
		s := math.Sqrt(1+m[1][1]-m[0][0]-m[2][2]) * 2
		q = Quat{(m[0][2] - m[2][0]) / s, (m[0][1] + m[1][0]) / s, s / 4, (m[1][2] + m[2][1]) / s}
	default:
		s := math.Sqrt(1+m[2][2]-m[0][0]-m[1][1]) * 2
		q = Quat{(m[1][0] - m[0][1]) / s, (m[0][2] + m[2][0]) / s, (m[1][2] + m[2][1]) / s, s / 4}
	}
	q, _ = qnorm(q)
	return q
}

func toMat(q Quat) Mat {
	var m Mat
	for c := range 3 {
		e := Vec{}
		e[c] = 1
		v := rotate(q, e)
		for r := range 3 {
			m[r][c] = v[r]
		}
	}
	return m
}

func mmul(a, b Mat) Mat {
	var m Mat
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				m[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return m
}

func transpose(a Mat) Mat {
	var m Mat
	for i := range 3 {
		for j := range 3 {
			m[i][j] = a[j][i]
		}
	}
	return m
}

func diag(v Vec) Mat { return Mat{{v[0], 0, 0}, {0, v[1], 0}, {0, 0, v[2]}} }

// turn expresses an inertia matrix given in a frame rotated by q.
func turn(q Quat, i Mat) Mat { r := toMat(q); return mmul(mmul(r, i), transpose(r)) }

// shift moves an inertia about the centre of mass to a point d away.
func shift(i Mat, m float64, d Vec) Mat {
	dd := dot(d, d)
	for a := range 3 {
		for b := range 3 {
			i[a][b] -= m * d[a] * d[b]
		}
		i[a][a] += m * dd
	}
	return i
}

// Mul places b in the frame of a.
func (a Pose) Mul(b Pose) Pose {
	return Pose{add(a.Pos, rotate(a.Quat, b.Pos)), qmul(a.Quat, b.Quat)}
}

// Apply takes a point of the pose's frame to the frame it is given in.
func (a Pose) Apply(p Vec) Vec { return add(a.Pos, rotate(a.Quat, p)) }

// Inv is the inverse pose.
func (a Pose) Inv() Pose {
	q := conj(a.Quat)
	return Pose{scale(rotate(q, a.Pos), -1), q}
}

// eigen diagonalises a symmetric matrix by Jacobi rotations. The columns of
// the matrix returned are the axes and form a right-handed frame.
func eigen(a Mat) (Vec, Mat) {
	v := Mat{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	for range 60 {
		off := a[0][1]*a[0][1] + a[0][2]*a[0][2] + a[1][2]*a[1][2]
		d := a[0][0]*a[0][0] + a[1][1]*a[1][1] + a[2][2]*a[2][2]
		if !(off > 1e-32*d) {
			break
		}
		for p := 0; p < 2; p++ {
			for q := p + 1; q < 3; q++ {
				if a[p][q] == 0 {
					continue
				}
				th := (a[q][q] - a[p][p]) / (2 * a[p][q])
				t := 1 / (math.Abs(th) + math.Sqrt(th*th+1))
				if th < 0 {
					t = -t
				}
				c := 1 / math.Sqrt(t*t+1)
				r := Mat{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
				r[p][p], r[q][q], r[p][q], r[q][p] = c, c, t*c, -t*c
				a = mmul(mmul(transpose(r), a), r)
				v = mmul(v, r)
			}
		}
	}
	det := dot(Vec{v[0][0], v[1][0], v[2][0]}, cross(Vec{v[0][1], v[1][1], v[2][1]}, Vec{v[0][2], v[1][2], v[2][2]}))
	if det < 0 {
		for i := range 3 {
			v[i][2] = -v[i][2]
		}
	}
	return Vec{a[0][0], a[1][1], a[2][2]}, v
}
